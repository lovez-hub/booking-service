# API request examples

[Quick start](../README.md) · [Booking](../api.yaml) · [Analytics](analytics.openapi.yaml)

Run `make seed` from the project root in demo mode. You’ll need Bash, curl, jq, and OpenSSL.
Run the code blocks in order in the same shell. They share variables and modify data in the local environment.
These commands require direct API access and won’t work in [restricted mode](transport-security.md).

## Registration and sign-in

Each run generates a unique test email address and a random password. Later examples use the demo `/dummyLogin` endpoint to obtain administrator privileges.

```sh
export CURL_CA_BUNDLE="$PWD/secrets/tls/ca.crt"
API=https://localhost:8080
EMAIL="demo-$(openssl rand -hex 8)@example.test"
CREDENTIALS=$(openssl rand -hex 24 | jq -Rc --arg email "$EMAIL" '{email:$email, password:.}')

printf '%s' "$CREDENTIALS" | jq -c '. + {role:"user"}' |
  curl -fsS "$API/register" -H 'Content-Type: application/json' --data-binary @- | jq .user

TOKEN=$(printf '%s' "$CREDENTIALS" |
  curl -fsS "$API/login" -H 'Content-Type: application/json' --data-binary @- | jq -er .token)
unset CREDENTIALS
```

Registration returns `201` with the user’s UUID. Signing in issues a JWT valid for 24 hours. Email addresses are case-insensitive, and passwords must be 1 to 72 bytes long. Each registered employee has a distinct UUID. Employees see their own bookings in `GET /bookings/my` and receive `403` if they try to cancel someone else’s booking. The demo contract lets you specify either `user` or `admin` at registration. The required `/dummyLogin` endpoint also supports both roles and assigns a fixed test UUID to each.

## Finding a room and booking it with a video meeting link

Choose a future weekday when Atlas has no bookings. The following sections use the same date. The search returns available half-hour slots starting at the specified time. The `minCapacity=6` filter limits the results to rooms that seat at least six people. Without it, the results also include rooms of unknown capacity.

```sh
DAY=2030-07-01
SLOT=$(curl -fsSG "$API/rooms/search" -H "Authorization: Bearer $TOKEN" \
  --data-urlencode "start=${DAY}T11:00:00Z" --data-urlencode "minCapacity=6" |
  jq -er '.matches[0].slot.id')

KEY=$(openssl rand -hex 16)
BODY=$(jq -nc --arg slot "$SLOT" '{slotId:$slot, createConferenceLink:true}')
create_booking() {
  curl -fsS "$API/bookings/create" -H "Authorization: Bearer $TOKEN" \
    -H "Idempotency-Key: $KEY" -H 'Content-Type: application/json' -d "$BODY"
}
BOOKING=$(create_booking | jq -er .booking.id)
create_booking | jq -e --arg id "$BOOKING" '.booking.id == $id'
```

Both requests return `201` with the same booking details. The key is scoped to one user and one operation. Reusing the key with a different slot or a different value for `createConferenceLink` returns `409 IDEMPOTENCY_CONFLICT`. Generate a new key for each new booking.

The link appears asynchronously in `GET /bookings/my`. If the provider is unavailable, the booking is already confirmed and the service retries the request for a link. In the local environment, a URL on `meet.example.test` demonstrates the integration. The following command shows the saved link or `null` if processing is still in progress.

```sh
curl -fsS "$API/bookings/my" -H "Authorization: Bearer $TOKEN" |
  jq --arg id "$BOOKING" '.bookings[] | select(.id == $id) | .conferenceLink'
```

In Compose, the web service calls booking and analytics over HTTPS. The booking service creates video meetings over gRPC with TLS and verifies the hostname `conference-mock`. To test the HTTP API over TLS with the same provider, run `CONFERENCE_URL=https://conference-mock:8082 docker compose up -d api`. Running `docker compose up -d api` without the override switches back to gRPC over TLS. When running booking directly, use an address of the form `grpcs://host:port` to connect over TLS. [Meeting creation contract](../internal/conference/v1/conference.proto).

In a controlled comparison, the p95 time from booking confirmation to the video meeting link appearing in the web API was 4.79 ms before enabling TLS and 5.76 ms with TLS. The polling interval was 2 ms.

By default, saving a job wakes the worker as soon as the transaction commits. The worker also polls PostgreSQL every 500 ms as a fallback.

If you have “My bookings” open, the booking card updates automatically when the requested video meeting link is ready.

## Availability alerts and rescheduling

Keep the booking you just created active for this example. Subscribe to its time slot to receive a single notification when a room for six becomes available. If another suitable room is already available, the notification appears immediately.

```sh
AUTH="Authorization: Bearer $TOKEN"
JSON='Content-Type: application/json'
SUB=$(jq -nc --arg start "${DAY}T11:00:00Z" '{start:$start,minCapacity:6}' |
  curl -fsS "$API/subscriptions" -H "$AUTH" -H "$JSON" --data-binary @- |
  jq -er .subscription.id)
```

Find the next available slot after 11:00 and move the booking. The search window includes the start time and excludes the end time. You can search up to seven days ahead from the selected start time. The API returns up to three options by default, with a maximum of ten.

```sh
MATCH=$(curl -fsSG "$API/rooms/alternatives" -H "$AUTH" \
  --data-urlencode "start=${DAY}T11:30:00Z" --data-urlencode "end=${DAY}T18:00:00Z" \
  --data-urlencode minCapacity=6 --data-urlencode limit=1 | jq -ce '.matches[0] // empty')
TARGET=$(printf '%s' "$MATCH" | jq -er .slot.id)
ROOM=$(printf '%s' "$MATCH" | jq -er .room.id)
jq -nc --arg old "$SLOT" --arg new "$TARGET" '{fromSlotId:$old,slotId:$new}' |
  curl -fsS "$API/bookings/$BOOKING/reschedule" -H "$AUTH" -H "$JSON" --data-binary @- | jq .booking
```

Rescheduling preserves the booking UUID and meeting link. You can retry the request with the same body as long as the booking is in the target slot and the meeting has not started. If another employee has already taken the slot, the API returns `409 SLOT_ALREADY_BOOKED` with a link to alternatives in the `Link` header. The original booking stays in place. If you receive `409 BOOKING_CHANGED`, retrieve the current slot through `GET /bookings/my`.

Once Kafka delivers the event, check the notification history. You can use the `slotId` from the notification to make a regular booking while the slot is available. Unsubscribing stops further monitoring and keeps the existing notification in your history.

```sh
curl -fsS "$API/notifications" -H "$AUTH" | jq --arg sub "$SUB" '.notifications[] | select(.subscriptionId == $sub)'
curl -fsS "$API/subscriptions" -H "$AUTH" | jq .subscriptions
curl -fsS -X DELETE "$API/subscriptions/$SUB" -H "$AUTH"
```

When a subscription matches, the service also emails the registered employee. In the local environment, open the email in [Mailpit](http://localhost:8025). The `/slots/{slotId}/book` link opens a confirmation form. The employee enters their email address and password, and the service checks availability again when saving the booking. Simply opening the email or link leaves the slot available. To test the form manually, use a registered `user` account whose password you know. If someone has already taken the slot, confirmation returns `409 SLOT_ALREADY_BOOKED`.

To test delivery after a failure, run `docker compose stop mailpit` before the slot becomes available, then run `docker compose start mailpit`. The email will arrive on the next attempt if the meeting has not yet started. The notification appears in the `GET /notifications` history as soon as the subscription matches, even while email delivery is unavailable.

## Weekly meetings and check-in

Preview meetings at 13:00 UTC on the same day of the week in the room from the example. Each meeting lasts 30 minutes. The end date is inclusive, and a series can contain up to 26 weekly meetings. The example confirms the first two available dates in the response.

```sh
SPEC=$(jq -nc --arg room "$ROOM" --arg start "${DAY}T13:00:00Z" \
  '{roomId:$room,start:$start,until:($start|fromdateiso8601 + 14*86400 | strftime("%Y-%m-%d"))}')
PREVIEW=$(curl -fsS "$API/booking-series/preview" -H "$AUTH" -H "$JSON" -d "$SPEC")
printf '%s' "$PREVIEW" | jq .occurrences
CONFIRM=$(jq -nc --argjson spec "$SPEC" --argjson result "$PREVIEW" \
  '$spec + {selectedStarts:([$result.occurrences[] | select(.status=="available") | .start][:2])}')
SERIES_KEY=$(openssl rand -hex 16)
curl -fsS "$API/booking-series/confirm" -H "$AUTH" -H "$JSON" \
  -H "Idempotency-Key: $SERIES_KEY" -d "$CONFIRM" | jq .series
```

Select at least one date to confirm. The service rechecks availability and returns a result for each selected meeting. Each successful booking has a status of `booked` and a `bookingId`. The results distinguish between occupied slots, maintenance closures, past dates, and times outside the room’s schedule. Retrying with the same key and selection returns the saved result.

In “My bookings”, you can cancel a single upcoming meeting in a series or cancel that meeting and all subsequent ones. Before you confirm a group cancellation, the interface shows the number of affected bookings. The count includes active meetings in the same series starting at or after the selected meeting’s start time, taking any rescheduling into account. If the set of meetings changes, you’ll need to review and confirm the selection again.

The owner of an active booking can check in from the start of the meeting until the end of the slot. For the future meeting in this example, expect `409 CHECK_IN_UNAVAILABLE`. The command displays the error code or the check-in time.

```sh
curl -sS -X POST "$API/bookings/$BOOKING/check-in" -H "$AUTH" | jq -r '.error.code // .booking.checkedInAt'
```

A first check-in attempt before the slot starts or after it ends returns `409 CHECK_IN_UNAVAILABLE`. Repeating a successful check-in for an active booking returns the original timestamp. The booking remains in place if no one checks in. You can cancel it manually if you no longer need the meeting.

```sh
curl -fsS -X POST "$API/bookings/$BOOKING/cancel" -H "$AUTH" | jq .booking
```

## Building and equipment

An administrator sets room properties when creating a room. In the following example, the room has a screen and a camera and is open every day from 09:00 to 18:00 UTC.

```sh
ADMIN=$(curl -fsS "$API/dummyLogin" -H "$JSON" -d '{"role":"admin"}' | jq -er .token)
OFFICE_ROOM=$(curl -fsS "$API/rooms/create" -H "Authorization: Bearer $ADMIN" -H "$JSON" \
  -d '{"name":"Orion","capacity":8,"building":"North","equipment":["screen","camera"]}' | jq -er .room.id)
jq -nc --arg room "$OFFICE_ROOM" '{roomId:$room,daysOfWeek:[1,2,3,4,5,6,7],startTime:"09:00",endTime:"18:00"}' |
  curl -fsS "$API/rooms/$OFFICE_ROOM/schedule/create" -H "Authorization: Bearer $ADMIN" -H "$JSON" --data-binary @-

curl -fsSG "$API/rooms/search" -H "$AUTH" --data-urlencode "start=${DAY}T14:00:00Z" \
  --data-urlencode minCapacity=6 --data-urlencode 'building=North' \
  --data-urlencode 'equipment=camera' --data-urlencode 'equipment=screen' | jq .matches
```

The same parameters work for the room directory at `GET /rooms/list` and nearby time slots at `GET /rooms/alternatives`. All specified tags must match. Matching ignores case, tag order, and leading or trailing spaces. For `POST /subscriptions`, pass the building as a string and the equipment as an array, for example `{"start":"2030-07-01T14:00:00Z","building":"North","equipment":["screen","camera"]}`. To apply these filters to the alternatives link returned after a rescheduling conflict, include them in the query string of `POST /bookings/{bookingId}/reschedule`.

## Closing a room for maintenance

An administrator specifies the maintenance period and the reason for the closure. The following example closes the room identified by `ROOM` in the rescheduling example from 11:00 to 15:00 UTC on the selected day, lists the affected active bookings, and lifts the closure.

```sh
CLOSURES="$API/rooms/$ROOM/closures"
REPAIR_KEY=$(openssl rand -hex 16)
REPAIR=$(jq -nc --arg start "${DAY}T11:00:00Z" --arg end "${DAY}T15:00:00Z" \
  '{start:$start,end:$end,reason:"Projector replacement"}')
CLOSURE=$(curl -fsS "$CLOSURES" -H "Authorization: Bearer $ADMIN" -H "$JSON" -H "Idempotency-Key: $REPAIR_KEY" -d "$REPAIR" | jq -er .closure.id)
curl -fsS "$CLOSURES/$CLOSURE/bookings" -H "Authorization: Bearer $ADMIN" | jq .bookings
curl -fsS -X DELETE "$CLOSURES/$CLOSURE" -H "Authorization: Bearer $ADMIN"
```

If the response to the creation request is lost, retry with the same key. After the room reopens, a retry returns the original record and leaves the room available.

The owner of an affected active booking sees the reason and dates of the closure in “My bookings”. The registered employee receives an email with a link to the meeting. When the employee opens the link and signs in, the web client fetches the latest details. For an upcoming meeting, the “Choose a replacement” button lists rooms available at the same time that match the original room’s capacity, building, and equipment. The employee selects a room and confirms the move. If no suitable rooms are available, the employee can choose a different time. The original booking remains in place until it is moved or canceled.

If several closures overlap, the booking card shows the reason for each one. Once a closure is lifted or the meeting moves to an available room, the corresponding warning disappears the next time the list loads. Meetings already in progress also show warnings, but rescheduling is available only before the meeting starts. Existing closures appear on the cards immediately. The service sends emails only for closures created after the update.

## Personal calendar

The `room-bookings.ics` file contains meeting dates, rooms, and identifiers. Git and the Docker build context exclude this file in the project root. Treat it as personal data.

Use the employee’s token to download the iCalendar file and import it into a calendar app. The file includes the employee’s ongoing and upcoming meetings, including canceled ones marked with the corresponding status. It captures the schedule at the time of export. After rescheduling or canceling a meeting, you can download an updated file.

```sh
curl -fsS "$API/bookings/my/calendar.ics" -H "$AUTH" -o room-bookings.ics
```

## Room report

After completing the previous example, obtain an administrator token and request the report for the same UTC date on port 8081.

```sh
ADMIN=$(curl -fsS "$API/dummyLogin" -H 'Content-Type: application/json' \
  -d '{"role":"admin"}' | jq -er .token)
curl -fsS "https://localhost:8081/analytics/rooms/daily?date=$DAY" \
  -H "Authorization: Bearer $ADMIN" | jq .
```

The report shows the total number of bookings (`bookings`), active bookings (`active`), and canceled bookings (`cancelled`). The `checkedIn` count includes active bookings with a check-in. The `unconfirmed` count includes active bookings that have started without a check-in. For a rescheduled meeting, the report uses the room and UTC date of the latest slot. After a write, the report updates once the analytics service receives the event through Kafka. [Analytics API contract](analytics.openapi.yaml).

## Schedules and concurrent requests

- **When are slots created?** Creating a schedule generates complete half-hour slots for seven UTC dates, including today. A background job extends the window at midnight. When a client requests a later date, the service saves slots using the same rule. A schedule from 09:10 to 10:25 produces slots starting at 09:10 and 09:40. The service returns an empty array for a nonworking day or a room without a schedule.
- **Why seven days?** According to the requirements, 99.9% of requests fall within this period. Slots for these dates are already in the database. Redis serves repeat reads after the service checks the room’s availability version. Creating, rescheduling, or canceling a booking or changing a maintenance period updates the list for subsequent requests.
- **What happens when requests arrive concurrently?** The database assigns one UUID to each combination of room and slot start time. A unique index on the slot applies to bookings with `active` status. If two employees try to book the same slot, one request returns 201 and the other returns 409 with the code `SLOT_ALREADY_BOOKED`. If the successful response is lost, the client retries with the original `Idempotency-Key`. If the client did not send a key, the employee can find the booking through `/bookings/my`.
- **What does cancellation return?** The booking stays in the history with the status `cancelled`. Canceling it again returns 200, even if someone else has since booked the slot. Trying to cancel another employee’s booking returns 403.
- **How are past slots handled?** The slot list shows unoccupied intervals on the requested date. When creating a booking, the database checks that the slot has not yet started. A slot that has already started returns 400. By default, `/bookings/my` returns active and canceled bookings for slots starting at or after the current time. The web client requests `includeOngoing=true` to include meetings in progress and let employees check in. For administrators, `/bookings/list` includes booking history and accepts `page` and `pageSize` (defaults of 1 and 20, respectively, with a maximum of 100 records per page).
