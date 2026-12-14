# HTTPS for the web interface and trust boundaries

The sign-in form and the booking page linked from emails transmit passwords. Employee and administrator requests carry a bearer token. Anyone who obtains a token can use it until it expires. The JWT signature verifies the token’s authenticity. TLS encrypts the connection and verifies the server name. [OWASP TLS recommendations](https://cheatsheetseries.owasp.org/cheatsheets/Transport_Layer_Security_Cheat_Sheet.html).

## Access modes

| Mode | Registration over HTTP | `POST /dummyLogin` | Published ports |
| --- | --- | --- | --- |
| Demo, standard `make seed` | The direct API accepts `user` and `admin`. The web interface registers employees | Issues a test JWT through the direct API | Web, booking, analytics, notifications, and Mailpit on loopback. Grafana when monitoring is enabled |
| Restricted, with the [additional Compose file](../docker-compose.restricted.yml) | `user` only. Attempts to create an `admin` account return `403` | Route disabled, returns `404` | Only web on `127.0.0.1:8083` |

When you run the binary directly, `BOOKING_AUTH_MODE` controls the access mode. An empty value or `restricted` disables demo features. Set it to `demo` to enable them. An unknown value causes the process to exit at startup.

### Starting in restricted mode

Use a clean copy of the project and a separate terminal. Make sure port 8083 is free. If the demo stack is using it, run `make down` in the demo directory. The additional file sets the project name to `room-booking-restricted`, keeps the database and JWT key volumes separate from the demo volumes, disables the legacy `JWT_SECRET`, and [removes internal port mappings](https://docs.docker.com/reference/compose-file/merge/). Use a recent version of Compose that supports `!reset`.

```sh
unset COMPOSE_PROJECT_NAME BOOKING_URL
export COMPOSE_FILE=docker-compose.yml:docker-compose.restricted.yml
make up
make web-admin
docker compose ps
curl --fail http://127.0.0.1:8083/api/_info
```

`make web-admin` runs `room-booking create-admin` inside the API container. At the prompt, enter an unused email address and a password. The command passes the password through standard input. It cannot promote an existing employee or replace an existing password. If you lose the confirmation, try signing in with the original password and check whether you can access the “Administration” section. A message that the email address is already in use does not by itself confirm that the administrator account was created.

Keep `COMPOSE_FILE` set for subsequent commands, including `make down`. In a new session, run the first two lines again. Do not use `-p` to specify the name of an existing demo project or copy its database or keys. Changing the mode variable alone does not revoke previously issued tokens.

Employees can still sign up in this mode. Restrict access to a trusted network or require corporate authentication at the proxy. Limit Docker access to host administrators. Mailpit and the video meeting provider are still test services.

## Access from the corporate network

For a single host, you can use your existing corporate HTTPS proxy. The sample [Caddyfile](../docker/https/Caddyfile) configures a dedicated Caddy instance **on the same host** where Compose publishes the web service on loopback. Specify the DNS name, the certificate chain from a certificate authority trusted by employees, and the corresponding private key. Only the proxy service account should be able to read the key. The deployment owner provides the DNS record and certificate. In the same terminal where you configured restricted mode for Compose, run the following commands with your own values.

```sh
export BOOKING_HTTPS_HOST=rooms.office.example
export BOOKING_TLS_CERT=/etc/rooms/tls/fullchain.pem
export BOOKING_TLS_KEY=/etc/rooms/tls/key.pem
export BOOKING_PUBLIC_URL="https://$BOOKING_HTTPS_HOST"
docker compose up -d notifications
caddy validate --config docker/https/Caddyfile
caddy run --config docker/https/Caddyfile
```

Run Caddy with permission to listen on port 443. The proxy accepts only HTTPS and sends the HSTS header. Links in new emails will point to the same HTTPS address. To test from a client device, open the site and sign in with a test employee account. Check `GET /api/_info` over HTTPS and verify that the client trusts the certificate chain and that the hostname matches. Renew the certificate and restart this Caddy instance before the certificate expires. Binding published ports to 127.0.0.1 restricts access from other machines while allowing local processes to connect. [TLS in Caddy](https://caddyserver.com/docs/caddyfile/directives/tls).

The example was tested on localhost with Caddy 2.11.9 and a temporary trusted certificate authority. Registration, employee sign-in, and retrieval of the employee’s bookings all succeeded over HTTPS. The response included the HSTS header. The client rejected an unknown certificate authority, and a connection using a different hostname failed.

## TLS within Compose

| Connection | Address and verification |
| --- | --- |
| Web → booking | `https://api:8080`. Sign-in, registration, booking, and form submissions from email links use HTTPS. |
| Web → analytics | `https://analytics:8081`. When requesting a report, the web service sends the JWT over an encrypted connection. |
| Booking → video meeting provider | `grpcs://conference-mock:8085`. The client reuses the gRPC channel across calls. The same mock also accepts requests from the alternative HTTP client at `https://conference-mock:8082`. |
| Prometheus → booking and analytics | Prometheus verifies the certificates for `api` and `analytics`. The notifications service exposes metrics over HTTP on port 8084 within the stack. |

`make env` creates a local CA and a separate certificate and key for each of booking, analytics, and conference-mock. Each server receives its own key. Web and Prometheus receive only the public CA certificate. Clients verify the service name and the chain of trust. For gRPC, TLS negotiates HTTP/2. The certificates also cover `localhost` and `127.0.0.1` for the HTTPS API ports published on the host. The following commands assume demo mode with direct API access.

```sh
make up
curl --fail --cacert secrets/tls/ca.crt https://localhost:8080/_info
curl --fail --cacert secrets/tls/ca.crt https://localhost:8081/_info
```

Server certificates are valid for 365 days. The generator reuses the files in `secrets/tls` and verifies the chain at startup. It deletes the local CA’s private key after issuing the certificates. For planned rotation, stop the affected services, move the entire `secrets/tls` directory to a secure location, run `make env`, and recreate the containers with the new certificates and keys. Update the CA certificate copies used by external tools and recreate Prometheus if monitoring is enabled. For corporate deployments, use your organization’s PKI certificates and rotation procedures.

When running the server natively, set both `SERVICE_TLS_CERT_FILE` and `SERVICE_TLS_KEY_FILE`. Leaving both variables empty keeps the server in local HTTP/gRPC mode. Startup fails if the key cannot be read or either file is missing. In Linux containers, web and booking use `SSL_CERT_FILE` to trust the local CA. The client verifies the server certificate when connecting. Authenticating the calling service with a certificate requires a separate mTLS configuration. [Go root certificates](https://pkg.go.dev/crypto/x509#SystemCertPool).

## Other connections

In both modes, the web service accepts HTTP on loopback. For employee access, enable the HTTPS proxy described above. Keeping ports unpublished does not restrict communication between containers on the same network.

In Compose, PostgreSQL connections use `sslmode=disable`, Kafka uses PLAINTEXT, and Mailpit serves as a test SMTP server. If any of these connections cross the boundary of the trusted host, configure TLS and the appropriate service accounts. Grafana and Mailpit are intended for separate administrative access.
