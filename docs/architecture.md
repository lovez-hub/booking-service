# Service architecture

The system consists of four Go services that can run independently. The web service serves the employee and administrator interfaces. The booking service owns the rooms, slots, bookings, and subscriptions stored in PostgreSQL. The analytics service builds a daily report in ClickHouse. The `notifications` service receives events when subscriptions match or rooms close, stores an email queue in its own PostgreSQL database, and handles SMTP delivery. The services share a Go module and have separate entry points. The booking service follows the original example’s separation into transport, usecase, domain, and repository layers. [Architecture of the original example](https://github.com/SIniutin/room-booking-service/blob/main/docs/architecture.md).

```mermaid
flowchart LR
    C[Client] --> H[HTTP · middleware · DTO]
    UI[Browser] --> WEB[web]
    WEB -->|/api/| H
    H --> U[usecase]
    U --> D[domain]
    U --> P[Repository interfaces]
    P --> DB[pg adapter]
    P --> K[cache adapter]
    K --> R[(Redis)]
    K --> DB
    DB --> PG[(PostgreSQL)]
    PG -->|Meeting jobs| CW[Booking background worker]
    CW -->|gRPC EnsureMeeting by booking UUID| CM[Video meeting provider]
    PG -->|outbox| W[Delivery process]
    W -->|v2 snapshot| B[(Kafka)]
    B -->|Released slots| WL[Subscriptions in outbox-relay]
    WL --> PG
    W -->|Subscription match or room closure| B
    B -->|availability-matched.v1| N[notifications]
    B -->|booking-affected-by-closure.v1| N
    N --> MQ[(Email queue in PostgreSQL)]
    N -->|SMTP| M[Mail server]
    B --> A[Analytics service]
    WEB -->|Daily report| A
    A --> CH[(ClickHouse)]
    C -->|Report, admin role| A
```

Go restricts imports from a service’s `internal` directory to code within that service’s directory tree. Shared packages live in the top-level `internal` directory.

| Path from the repository root | Responsibility |
| --- | --- |
| `services/web` | Serves embedded HTML, CSS, JavaScript, and images. Forwards browser requests for `/api/analytics/rooms/daily` to `ANALYTICS_URL` and other permitted `/api/` operations and the booking form linked from emails at `/slots/{slotId}/book` to `BOOKING_URL`. Both internal HTTP servers in Compose accept HTTPS. The services verify the JWT and the user’s role |
| `services/booking/cmd/api` | Starts the booking HTTP API |
| `services/booking/internal` | `config` reads the environment and `app` wires dependencies. `transport/http` and `dto` contain the handlers and JSON models. `usecase` and `domain` contain the booking workflows and rules. `repository/pg` implements the storage interfaces and `cache` handles reads through Redis |
| `services/booking/cmd/outbox-relay`, `services/booking/internal/outbox` | A separate process publishes committed changes to Kafka and consumes slot release events for subscriptions |
| `services/booking/internal/conference`, `services/conference-mock` | The booking service’s background worker and a local video meeting provider supporting gRPC and HTTP |
| `services/booking/migrations`, `services/booking/e2e` | PostgreSQL migrations and tests of the booking HTTP API against a database |
| `services/analytics/cmd/analytics`, `services/analytics/internal/analytics` | Kafka event consumption, batch writes to ClickHouse, the table schema, and the HTTP API for reports |
| `services/notifications/cmd/notifications`, `services/notifications/internal/notifications` | The subscription match consumer, email queue, and SMTP retries |
| `internal/events`, `internal/bookingstream`, `internal/identity`, `internal/metrics` | Event contracts, the shared Kafka consumer loop, roles and JWT verification, and shared HTTP metrics |
| `e2e/stream`, `load` | An end-to-end test from booking creation to reporting and a load test for the slot list |

## Service boundaries

The slot and its active booking must be handled in a single transaction to keep them consistent. Storing them in separate databases would make it harder to prevent double bookings. The report can tolerate eventual consistency. It can be rebuilt from the event history and scaled independently of booking requests. At the scale of this assignment, PostgreSQL could also handle the aggregation. In this personal project, ClickHouse provides a separate analytics workload and an opportunity to practice replaying a real event stream.

Email delivery has its own lifecycle. The mail server may respond more slowly than the API or be unavailable when someone reschedules a meeting. The delivery service can recover independently using its local record of delivery attempts and its own Kafka consumer group. Rooms and maintenance periods stay in the booking service so it can check both in the same transaction that saves the booking. The service also generates personal calendar exports from the owner’s data.

## Event delivery and reprocessing

1. PostgreSQL saves a state snapshot in `booking_outbox` in the same transaction as the booking. Migration 005 created the queue and added a snapshot for each existing booking. In database schema version 010, the initial state of an active booking has revision 1. Rescheduling, the first check-in, and cancellation each increment the revision by one. Repeating an operation without changing the state leaves the revision unchanged.
2. The worker atomically claims up to 64 events using `SKIP LOCKED` with a 30-second lease. The transaction holding the locks ends before any network calls. Once Kafka acknowledges publication, the worker deletes the record by ID and lease token. If the outcome of publication is uncertain, the event may arrive again with the same `eventId`.
3. The default topic is `room-booking.booking-state.v1`, keyed by `bookingId`. New snapshots contain `schemaVersion=2`, the UUIDs of the event, booking, room, and slot, the UTC start time, the status, and the revision. Rescheduling adds `previousSlotId` and checking in adds `checkedInAt`. Both consumers read v1 and v2. Version 1 retains the original revision numbers, 1 for an active booking and 2 for a cancellation. [Event contract](../internal/events/booking.go).
4. The `room-booking-analytics-v1` group writes a batch of snapshots to ClickHouse, then commits the Kafka offsets. The `room-booking-waitlist-v1` group processes the same stream independently and commits its offsets after saving notifications to PostgreSQL. If a write or offset commit fails, the consumer rereads the uncommitted records. An unsupported version or a corrupt message stops the affected group from advancing.
5. The `booking_states` table uses `ReplacingMergeTree(revision)` with a key consisting of the UTC date, room, and booking. Rescheduling can change the first two components. The daily report therefore first uses `argMax` on the revision to select the latest state of each `booking_id` across all dates and rooms. It then filters by date and groups by room. An old snapshot arriving after a move cannot return the booking to the previous room. For legacy rows that contain only a date, the report counts a booking as started but unconfirmed only after the UTC day ends. [Report query](../services/analytics/internal/analytics/store.go).

The local Compose stack has one KRaft node and three partitions for the booking state topic. To demonstrate recovery, the topic has no time or size limits on retention. Disk usage grows with the number of events. If the reporting data is lost, you can rebuild it by starting analytics with a new consumer group, for example `KAFKA_GROUP=room-booking-rebuild-v2 docker compose up -d --force-recreate analytics`. The new consumer reads retained events from the beginning. The report may be incomplete until replay finishes. For older bookings, the available history starts with the snapshot taken during migration.

To inspect the queue, run `SELECT count(*), min(queued_at) FROM booking_outbox` in PostgreSQL. The command `docker compose exec kafka /opt/kafka/bin/kafka-consumer-groups.sh --bootstrap-server kafka:9092 --describe --group room-booking-analytics-v1` shows consumer lag. If Kafka is unavailable, the main API continues to accept bookings and the queue grows in PostgreSQL.

During a graceful shutdown, the consumer finishes reading and then sends `LeaveGroup` with a separate three-second timeout. The coordinator can immediately assign the partitions to the next instance. After a crash, the groups recover once the session timeout expires.

## Go library choices

Library versions are pinned in [go.mod](../go.mod). The `franz-go v1.22.4` Kafka client builds with `CGO_ENABLED=0` and supports idempotent publishing and manual offset commits. [franz-go documentation](https://pkg.go.dev/github.com/twmb/franz-go@v1.22.4/pkg/kgo) · [Discussion of Go clients](https://www.reddit.com/r/golang/comments/1hvou9m/)

The analytics service uses the official `clickhouse-go/v2 v2.52.0` client for batch writes over the native protocol. Report queries guarantee deduplication at read time. [ClickHouse Go client](https://clickhouse.com/docs/integrations/language-clients/go/index)

Video meetings use `grpc-go v1.86.0`. After a schema change, regenerate the Go files from the project root using `protoc 37.0`, `protoc-gen-go v1.36.12`, and `protoc-gen-go-grpc v1.6.2`.

```sh
protoc --go_out=. --go_opt=paths=source_relative \
  --go-grpc_out=. --go-grpc_opt=paths=source_relative internal/conference/v1/conference.proto
```

## User accounts

`POST /register` generates a UUID for the employee, converts the email address to lowercase, and stores a bcrypt hash with a unique salt in PostgreSQL. The database enforces email uniqueness even during concurrent registrations. Migration 006 preserves existing UUIDs and bookings. Legacy test accounts have no password hashes, and their email addresses are reserved. They can use `/dummyLogin` in demo mode.

`POST /login` verifies the password and issues a JWT containing the registered user’s role and UUID. An unknown email address and an incorrect password produce the same sign-in error. The web interface registers employees. With `BOOKING_AUTH_MODE=demo`, the direct API implements the demo contract, supporting both roles and issuing test tokens.

If no mode is set, the process defaults to `restricted`. Administrator registration over HTTP is disabled. The `room-booking create-admin` command reads credentials from standard input, calls the same registration logic directly, and saves a new record in PostgreSQL. Retrying with an email address already in use leaves both the role and password unchanged. [Access modes and TLS](transport-security.md).

## How booking works

1. Middleware verifies the token’s signature, expiration, and role. The booking use case receives the employee’s UUID from the JWT, the `slotId`, the `createConferenceLink` flag, and the optional `Idempotency-Key` header.
2. If a key is present, PostgreSQL serializes requests for the same user and key using a transaction-level advisory lock. Retrying with the original parameters returns the original `201` response, even after rescheduling or cancellation. To support this, the service saves the original slot the first time the booking moves. If the slot or the video meeting flag changes, the API returns `409 IDEMPOTENCY_CONFLICT`. The key is stored with the booking. If the transaction rolls back, the key becomes available again.
3. For a new booking, PostgreSQL locks the slot row and checks its start time. A partial unique index allows only one active booking per slot. If another employee tries to book an occupied slot, the API returns `409 SLOT_ALREADY_BOOKED`.
4. The same transaction saves the booking, an event for analytics, and, if a link was requested, a job for the video meeting provider. The room’s availability version increments. The next read uses a new Redis key. The old key expires after its two-minute TTL.
5. Cancellation verifies ownership, changes the booking status, and removes the published link. Canceling again returns the current state of that booking. Any new booking for the same slot remains intact.

## Rescheduling and nearby time slots

The owner supplies the current `fromSlotId` and the new `slotId`. The transaction locks both slots in UUID order, then locks the booking row and checks the owner, status, and current slot. Both slots must start in the future according to the PostgreSQL clock. Updating only `slot_id` preserves the booking UUID, video meeting job, link, and series membership. A trigger increments the availability version of each affected room once. After the commit, the original slot appears available and the target slot appears occupied.

If a retry finds the booking already in the target slot, the service returns the booking. If the current slot differs from the expected one, it returns `409 BOOKING_CHANGED`. If someone else has taken the target slot, the unique index rejects the move, the transaction rolls back, and the `409 SLOT_ALREADY_BOOKED` response includes a link to search for alternatives in the two hours starting at the requested time.

`GET /rooms/alternatives` finds half-hour slots starting within a future interval `[start,end)` of up to seven days. Exact searches and alternative suggestions use the same availability check. For dates without precomputed slots, the check generates the missing slots in PostgreSQL from the schedules. Alternatives are sorted by start time, capacity, room name, and room UUID. A room is reserved only when the booking is saved.

## Availability subscriptions

The booking service stores a subscription for a combination of user, exact start time, minimum capacity, building, and equipment set. When the subscription is created, the service immediately checks for matches. After a cancellation or move, a consumer in the `outbox-relay` process reads the previous slot from the event and rechecks current availability in PostgreSQL. Subscription creation and event processing use a transaction-level advisory lock keyed by start time. This ensures that a slot released between the initial check and subscription registration is accounted for.

The service records the first matching room in the subscription row. Duplicate deliveries and multiple available rooms still produce only one notification. The owner reads the history through `GET /notifications` and books the selected slot separately. Several subscribers may receive the same suggestion. With `make core`, the initial check runs synchronously. Processing of subsequent slot releases resumes once Kafka and `outbox-relay` start.

## Email delivery

When the booking service first sets `matched_slot_id`, it adds a record to `availability_outbox` in the same transaction. This covers both an immediate match at subscription time and a slot becoming available later. The relay publishes the event to a separate topic, `room-booking.availability-matched.v1`, with the recipient, room, and time as they were when the subscription matched. Analytics continues to read only the booking state topic. Compose retains the email topic’s history for seven days. If the consumer is unavailable for longer, older events may expire in Kafka before they enter the delivery queue. [Subscription match contract](../internal/events/availability.go).

The `room-booking-mail-v1` group first writes a job to its own `mail_deliveries` table, then commits the Kafka offset. A unique constraint on `subscription_id` prevents duplicate events from creating additional jobs. A worker claims the message for a limited time and records the outcome using the lease token. An SMTP error delays the next attempt. When the slot starts, the job moves to `expired`. If the SMTP server accepts a message but the acknowledgment is lost, the recipient may receive a duplicate on retry. All attempts for the same subscription use one `Message-ID`.

In Compose, the local Mailpit instance receives emails. To use a different SMTP relay, set `SMTP_ADDR`, `SMTP_FROM`, and, if needed, `SMTP_REQUIRE_TLS`, `SMTP_USERNAME`, and `SMTP_PASSWORD`. Employees must be able to reach `BOOKING_PUBLIC_URL` in their browsers. A subscription email links to the slot confirmation form. A closure email opens “My bookings”. The booking service verifies the user and checks availability when creating or rescheduling a booking.

## Building and equipment

Each room retains the original capitalization of the building name for display. The booking service also stores a lowercase version for comparisons. It trims leading and trailing spaces from equipment tags, converts them to lowercase, sorts them, and removes duplicates before saving. For searches and subscriptions, PostgreSQL uses `@>` to check that all required tags are present. The building column has a B-tree index and the equipment array has a GIN index. The unfiltered directory uses the existing cache. Filtered requests query PostgreSQL.

## Room closures and calendar export

An administrator specifies the maintenance period as an interval `[start, end)`. The overlap check also covers slots outside the seven-day window. The closure transaction takes an exclusive lock on the room. Creating or rescheduling a booking takes a shared lock. Closing or reopening the room changes its cache version. When the administrator supplies a request key, the booking service saves the original response in the same transaction that creates the closure. The response remains available even if the room reopens early. When a closure ends early, the booking service rechecks pending subscriptions. [Closure transactions](../services/booking/internal/repository/pg/closures.go).

Administrators can view affected bookings through `GET /rooms/{roomId}/closures/{closureId}/bookings`. For each active meeting, `GET /bookings/my` shows the owner any current room closures that overlap the meeting. For an upcoming meeting, the response includes an `alternativesUrl` to search for the same time using the original room’s requirements. The client checks whether the selected slot is available. Once the owner confirms the move, `reschedule` checks the original and target slots in a single transaction.

Creating a closure also writes a message to `closure_outbox` for each affected active booking that belongs to a registered employee and is ongoing or upcoming. The relay publishes these messages to the Kafka topic `room-booking.booking-affected-by-closure.v1`. The consumer records a job in `closure_mail_deliveries` keyed by the closure ID and booking ID. Duplicate events do not create a second job. The email reflects the state at the time the closure was created. The `/#bookings/<id>` link opens the owner’s current booking card. Delivery is no longer relevant once either the meeting or the closure ends.

`GET /bookings/my/calendar.ics` returns the personal calendar after checking the user’s role. The export includes ongoing and upcoming meetings with the room name and slot start and end times in UTC. Canceled meetings are marked with `STATUS:CANCELLED`. The booking UUID provides a stable `UID`, and the revision sets `SEQUENCE` for updates. Each occurrence of a weekly series is exported separately. The resulting file can be imported into a calendar app as a one-time snapshot.

## Recurring meetings and check-in

A series specifies the room, the date and time of the first half-hour slot, and an inclusive end date. Meetings recur every seven days in UTC, with up to 26 occurrences. The preview shows the status of each date. To confirm, the client sends `selectedStarts` and the required `Idempotency-Key`. The booking service locks the selected slots in UUID order, rechecks their status, and creates a separate booking with a `seriesId` for each available date. A single transaction saves the new bookings and the results for all selected dates. A retry with the original key returns the same snapshot even if availability has since changed.

The owner of an active booking can first check in during the interval `[starts_at,ends_at)`. PostgreSQL locks the booking when recording the time, so retries return the original `checkedInAt` value. The booking stays active if no one checks in. Once the slot starts, the booking counts toward `unconfirmed` until check-in moves it to `checkedIn`. Canceled bookings count only toward the total number of bookings and `cancelled`.

## When the video meeting provider is unavailable

With `createConferenceLink: true`, a `201` response confirms the booking. After the commit, the booking service’s background worker reads `conference_jobs` and sends the booking UUID to the provider specified by `CONFERENCE_URL`. In Compose, it calls the `conference.v1.ConferenceService/EnsureMeeting` gRPC method at `grpcs://conference-mock:8085` and verifies the hostname and server certificate chain. The worker reuses the channel and limits each call to four seconds. For HTTP(S) providers, it uses `PUT /meetings/{bookingId}`. The local provider returns the same link for a given UUID over both protocols, even after a restart. [gRPC contract](../internal/conference/v1/conference.proto).

If the provider times out or returns an error, the job stays in PostgreSQL. The next attempt targets the same resource, even if the first attempt created the meeting and the response was lost. Before saving the link, the worker verifies the lease token and checks that the booking is still active. It discards late responses after cancellation. Canceling a booking hides the link in the booking service. Deleting the room at the external provider is outside the scope of this contract. [Job worker implementation](../services/booking/internal/conference/worker.go)

## How reads work

The service creates the schedule and generates slots for seven calendar dates starting today in UTC, all in one transaction. At startup and at midnight UTC, the service fills the window for every schedule. If the background job fails, it retries after one minute. For a requested date outside the window, the same SQL saves complete 30-minute intervals. A unique constraint on the room and start time preserves each slot’s UUID during concurrent generation.

Room calendars, exact searches, and alternatives read the schedule, fill any missing slots, and check availability in one PostgreSQL `REPEATABLE READ` transaction. If an administrator edits the schedule during a search, the response uses a single version of the schedule. When concurrent slot generation causes a serialization failure (`40001`), the service retries the entire transaction up to twice while the request is still active.

Administrators can read or replace a weekly schedule using `GET` and `PUT /rooms/{roomId}/schedule`. During replacement, the booking service blocks booking operations for that room and checks all ongoing and upcoming active meetings against the new time slots. A conflict returns `409 SCHEDULE_CONFLICT`. The schedule change and cache revision are committed in one transaction. Existing slot rows remain available for booking history, and new bookings use the current schedule.

`GET /rooms/search` accepts a future start time in RFC 3339 format and optional `minCapacity`, `building`, and `equipment` filters. Once converted to UTC, the time must exactly match the start of an available half-hour slot. If the date has no slots yet, the service first generates them from the schedules, then queries PostgreSQL for rooms and slots. A capacity filter excludes rooms of unknown capacity. Results are sorted by capacity, name, and UUID. A slot is reserved only when a booking is created.

The service reads the slot cache version from the room row. The version of the room list equals the room count because the API supports adding rooms and their details remain fixed after creation. A cache hit still requires one short PostgreSQL query. If Redis is unavailable, the service reads from PostgreSQL. The application has a dedicated Redis instance in Compose. Separate databases must use distinct key namespaces or separate instances.

## Upgrading an existing installation

Migrations are embedded in the binary, run under a transaction-level lock, and recognize the legacy version 1 record. The service continues to use the `pgdata` volume. Bookings, statuses, and UUIDs are preserved.

When upgrading from a version that predates migration 014, stop the old API and relay instances. In the new version, the unique subscription key includes the building and equipment. The old worker uses the previous key and checks only capacity. Existing subscriptions continue to work after migration with empty values for the new criteria. The upgrade does not trigger a bulk email delivery for matches that occurred before the email outbox was added.

For an existing installation with a history of v1 events, upgrade analytics first so that the consumer and ClickHouse accept both v1 and v2 snapshots. Then start the full stack. Data in the volumes and pending events are preserved.

```sh
make env
docker compose stop outbox-relay api
docker compose up --build --wait analytics
make up
```

Migration 010 preserves the revisions, event IDs, and leases of v1 snapshots awaiting publication. Existing active bookings continue from revision 1 and canceled bookings from revision 2. You can keep the existing analytics consumer group and Kafka history. To test a fresh import, start a separate group as described in the section on event delivery.

New tokens use RS256. In Compose, the `keys` container generates an RSA key pair once and stores it in the `jwt_keys` volume. The booking application mounts the volume read-only. The analytics service receives only the public key through a separate `jwt_public` volume. On an existing installation, the `JWT_SECRET` value in the existing `.env` file allows the main API to verify legacy HS256 tokens until their 24-hour lifetime expires. The new report requires an RS256 token. When running locally outside Compose, use `make keys` to create the files in `secrets/`.
