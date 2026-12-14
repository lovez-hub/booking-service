# Development and testing

[Quick start](README.md) · [Service boundaries](docs/architecture.md) · [API examples](docs/api-examples.md)

Run all commands from the project root. The local environment requires Docker with Compose, Make, Python 3, and OpenSSL with support for `-addext`. Development tools include Go 1.27.5, golangci-lint 2.16.0, and Node.js 24 with npm. The minimum Go version in [go.mod](go.mod) remains 1.26.0. The `toolchain` directive specifies the recommended Go version for builds. Run `go version` in the project directory to check which version you’re using.

## Before submitting changes

```sh
go mod verify
go mod tidy -diff
go vet -tags=integration,stream ./...
make lint
make test
node --test services/web/tests/*.test.mjs
```

`make test` runs the tests with the race detector and collects coverage data. It requires a working cgo setup with a C compiler. Check the formatting of changed files with `gofmt`. If you change dependencies, run `govulncheck ./...`. CI uses govulncheck 1.11.0.

## Testing locally

Use demo mode in a separate copy of the project. End-to-end and browser tests create rooms, meetings, users, and emails.

| Command | What to check |
| --- | --- |
| `make seed` | Starting from scratch and running the command again to add the Atlas room |
| `make integration` | PostgreSQL, Redis, and ClickHouse integration, including registration, administrator account creation, concurrent requests for the same slot, recurring meetings, rescheduling, room closures, calendar export, and event reprocessing |
| `make stream-test` | Leaving a Kafka consumer group, the daily report, video meeting links, email delivery to Mailpit, and finding a replacement when a room closes |
| `make browser-test` | Employee bookings and room management in Chromium. The command installs Playwright from the lock file and downloads the browser |
| `make down` | Stopping the stack while preserving the volumes |

When running outside Docker, set `TEST_DATABASE_URL` to a PostgreSQL URL for a user with permission to create schemas. Set `TEST_REDIS_ADDR`, `TEST_CLICKHOUSE_ADDR`, and `TEST_CLICKHOUSE_DATABASE` as well. Use a separate ClickHouse database for testing. If necessary, also set `TEST_CLICKHOUSE_USER` and `TEST_CLICKHOUSE_PASSWORD`.

```sh
go test -race -count=1 -tags=integration -coverpkg=./... -coverprofile=coverage.out ./...
go tool cover -func=coverage.out
```

## API and event changes

- Maintain compatibility with the [booking contract](api.yaml) and `GET /_info`. Check Protobuf and both OpenAPI schemas [with Buf and oasdiff](docs/contracts-ci.md).
- When changing how the application writes to the database, test concurrent requests and retries after a successful response is lost. You can test domain rules without HTTP or a database.
- Test changes to events exchanged between services in [internal/events](internal/events) and with `make stream-test`. For event delivery, test duplicate events, lost acknowledgments, and an older revision arriving after a newer one.
- For UI changes, use the [web client tests](services/web/tests) and [Playwright scenarios](e2e/browser). Use only demo data in README screenshots.

## GitHub Actions

[CI](.github/workflows/ci.yml) runs three jobs on pushes and pull requests.

| Job | What it does |
| --- | --- |
| `contracts` | Compares contracts against the base commit. On the first commit, it validates the schemas |
| `verify` | Runs Gitleaks 8.30.1, module checks, vet, lint, govulncheck, and tests with the race detector |
| `integration` | Runs web client tests, `npm ci --ignore-scripts`, and `npm audit --audit-level=high`. Builds the stack, checks ports and authorization in restricted Compose mode, and runs storage, event, and Chromium tests |

[Dependabot](.github/dependabot.yml) checks Go, npm, GitHub Actions, Dockerfiles, and Compose weekly. When you change the version of a downloaded tool, update its SHA-256 checksum in the workflow. The installation steps list the download URLs and checksums together.

## Local data

`make env` generates development passwords and certificates. Git and the Docker build context exclude `.env*` files, the `secrets/` directory, the `room-bookings.ics` export in the project root, and Playwright reports. Before committing, check `git status --short` and `git diff --cached --check`. Do not commit tokens, keys, emails, or real calendars.

To create a local administrator account, run `make web-admin` in a terminal while the `api` container is running. If you explicitly set `BOOKING_URL`, the command uses the HTTP API of the specified demo instance. For a private CA, set `SSL_CERT_FILE`. The [access guide](docs/transport-security.md) explains how to start the services with demo endpoints disabled.
