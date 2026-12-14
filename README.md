# Prosvet — Meeting Room Booking

Employees can find an available room, book a single meeting or a recurring series, and get an email when a time slot opens up. Administrators manage schedules, close rooms for maintenance, and track daily room usage.

[API examples](docs/api-examples.md) · [Architecture](docs/architecture.md) · [Tests](CONTRIBUTING.md) · [Monitoring](docs/monitoring.md)

## Quick start

You’ll need Docker with Compose v2 or later, Make, Python 3, and OpenSSL with support for `-addext`. Run the following command from the repository root to start the demo environment.

```sh
make seed
```

1. Open [localhost:8083](http://localhost:8083), click **Sign up**, and create an employee account.
2. Select **Atlas** and choose a future weekday. The room is available from 09:00 to 18:00 UTC. The interface displays times in your browser’s time zone.
3. Choose a 30-minute slot and click **Book**. Under **My bookings**, you can reschedule or cancel the meeting, or download your calendar as an ICS file.

`make seed` generates local passwords and certificates, builds the services, and adds the room and its schedule. You can run it again without creating duplicates. To stop the services, run `make down`. Docker volumes retain your data.

![Selecting a 30-minute slot in Atlas, a meeting room for six](docs/screenshots/booking.png)

<details>
<summary>Sign-in screen</summary>

<a href="docs/screenshots/sign-in.png"><img src="docs/screenshots/sign-in.png" width="79%" alt="Sign-in screen with a link to create an account"></a>

</details>

### More things to try

- Run `make web-admin` and enter an email address that isn’t already in use. Sign in with the new account, open **Administration**, and create a second room. If a proposed schedule conflicts with an active booking, the service keeps the current schedule.
- From a second employee account, sign up for an alert when the booked slot becomes available. Then cancel the original booking. An email with a confirmation link will appear in [Mailpit](http://localhost:8025).
- Request a video meeting link when booking a room. The local gRPC service generates a test link on `meet.example.test`. Mailpit captures outgoing email.

> [!IMPORTANT]
> The demo API lets you obtain a test JWT through `/dummyLogin` and choose a role when signing up. Ports are bound to `127.0.0.1`. For network access, use [restricted mode and an HTTPS proxy](docs/transport-security.md). In restricted mode, you can create administrator accounts only locally.

## How booking works

The services are written in Go. The Booking API manages schedules and bookings. The analytics and notification services process events in the background.

```mermaid
flowchart LR
    Web[Web client] --> API[Booking API]
    API --> DB[(PostgreSQL)]
    API --> Redis[(Redis)]
    API -->|gRPC| Video[Video meetings]
    DB -->|outbox| Relay[Relay]
    Relay --> Kafka
    Kafka --> Reports[Analytics]
    Reports --> CH[(ClickHouse)]
    Kafka --> Mail[Notifications]
    Mail --> Mailpit
    Mail --> Jobs[(PostgreSQL)]
```

- **Two people choose the same slot.** A partial unique index in PostgreSQL allows only one active booking per slot. One request returns `201` and the other returns `409 SLOT_ALREADY_BOOKED`.
- **The response is lost.** Retrying the request with the same parameters and `Idempotency-Key` returns the original booking. If you change the slot but reuse the key, the API returns `409 IDEMPOTENCY_CONFLICT`.
- **Kafka is unavailable.** The service saves the booking and its event in a single transaction. Once connectivity is restored, a separate process publishes the queued events. The report uses the latest revision of each booking, even if events arrive more than once or out of order.

Learn more about [transactions, Redis caching, and email delivery](docs/architecture.md).

## Running and testing the project

| Command | What it does |
| --- | --- |
| `make core` | Starts the Booking API with PostgreSQL, Redis, and a test video conferencing provider. Events remain in PostgreSQL until you start the full stack |
| `make up` | Starts the full stack without adding the demo room. `make web` does the same |
| `make test` and `make lint` | Run Go tests with the race detector and perform static analysis |
| `make integration` | Runs integration tests against PostgreSQL, Redis, and ClickHouse |
| `make stream-test` | Tests event delivery through Kafka, report updates, video meeting links, and email delivery |
| `make browser-test` | Tests employee and administrator workflows in Chromium using Playwright |

After running `make core` or `make seed`, check that the API is reachable over HTTPS.

```sh
curl --fail --cacert secrets/tls/ca.crt https://localhost:8080/_info
```

Dependency versions are pinned in [go.mod](go.mod), [Compose](docker-compose.yml), and [package-lock.json](e2e/browser/package-lock.json). The [developer guide](CONTRIBUTING.md) covers the tools, contract checks, and GitHub Actions.

## Contracts and license

[Booking OpenAPI](api.yaml) · [Analytics OpenAPI](docs/analytics.openapi.yaml) · [Conference Protobuf](internal/conference/v1/conference.proto)

The service is based on the [public Rooms assignment](https://github.com/kanafka/Rooms/blob/7f1688dcb354c0f9d73820891e6f7f02f2d9f210/api.yaml). In addition to the required operations and `GET /_info`, the project supports recurring meetings, subscriptions, rescheduling, check-ins, and reports.

The project’s original code is available under the [MIT License](LICENSE). The meeting room image was created for this project. The screenshots were taken in the local demo environment. Third-party materials and dependencies are subject to their own terms of use.
