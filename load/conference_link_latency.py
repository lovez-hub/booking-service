"""Time booking acknowledgement to a usable mock conference link through the web API."""

import argparse
import datetime as dt
import json
import os
import statistics
import time
import uuid

from pipeline_latency import request


def account(booking, web, role, run_id):
    credentials = {"email": f"conference-{role}-{run_id}@example.test", "password": str(uuid.uuid4())}
    signup = booking if role == "admin" else web
    request(signup + "/register", body={**credentials, "role": role})
    return request(web + "/login", body=credentials)["token"]


def prepare(web, admin, user, run_id, count):
    day = dt.datetime.now(dt.timezone.utc).date() + dt.timedelta(days=3)
    slots = []
    while len(slots) < count:
        room = request(web + "/rooms/create", admin, {"name": f"conference-{run_id}-{len(slots)}"})["room"]["id"]
        path = f"{web}/rooms/{room}"
        request(path + "/schedule/create", admin, {
            "roomId": room, "daysOfWeek": [day.isoweekday()], "startTime": "08:00", "endTime": "20:00",
        })
        available = request(f"{path}/slots/list?date={day}", user)["slots"]
        if not available:
            raise RuntimeError("no slots in benchmark room")
        slots.extend(item["id"] for item in available)
    return slots[:count]


def measure(web, user, slots, spacing, poll, create_times=None):
    start = time.monotonic()
    deadline = start + len(slots) * spacing + 30
    next_poll = start
    accepted = {}
    seen = {}
    while len(seen) < len(slots):
        now = time.monotonic()
        if now >= deadline:
            raise RuntimeError(f"only {len(seen)} of {len(slots)} links observed")
        if len(accepted) < len(slots) and now >= start + len(accepted) * spacing:
            slot_id = slots[len(accepted)]
            sent = time.monotonic()
            item = request(web + "/bookings/create", user, {"slotId": slot_id, "createConferenceLink": True})["booking"]
            if item["id"] in accepted or item["slotId"] != slot_id:
                raise RuntimeError("unexpected booking in create response")
            accepted[item["id"]] = time.monotonic()
            if create_times is not None:
                create_times.append(round((accepted[item["id"]] - sent) * 1000, 3))
        if time.monotonic() >= next_poll and len(seen) < len(accepted):
            mine = request(web + "/bookings/my", user)["bookings"]
            observed = time.monotonic()
            for item in mine:
                key, link = item["id"], item.get("conferenceLink")
                if key in accepted and link:
                    if link != "https://meet.example.test/meetings/" + key:
                        raise RuntimeError("conference link does not match the booking ID")
                    seen.setdefault(key, observed)
            next_poll = observed + poll
        if len(seen) < len(slots):
            wake = next_poll if len(seen) < len(accepted) else deadline
            if len(accepted) < len(slots):
                wake = min(wake, start + len(accepted) * spacing)
            time.sleep(max(wake - time.monotonic(), 0))
    return [round((seen[key] - ack) * 1000, 3) for key, ack in accepted.items()]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--mode", choices=["http", "grpc", "grpcs"], required=True,
                        help="label for the booking worker's already configured transport")
    parser.add_argument("--samples", type=int, default=32)
    parser.add_argument("--spacing-ms", type=int, default=137)
    parser.add_argument("--poll-ms", type=int, default=10)
    args = parser.parse_args()
    if min(args.samples, args.spacing_ms, args.poll_ms) <= 0:
        parser.error("samples, spacing and polling interval must be positive")
    run_id = uuid.uuid4().hex[:16]
    booking = os.getenv("BOOKING_URL", "https://127.0.0.1:8080").rstrip("/")
    web = os.getenv("WEB_URL", "http://127.0.0.1:8083").rstrip("/") + "/api"
    admin = account(booking, web, "admin", run_id)
    user = account(booking, web, "user", run_id)
    warm, *slots = prepare(web, admin, user, run_id, args.samples + 1)
    spacing, poll = args.spacing_ms / 1000, args.poll_ms / 1000
    measure(web, user, [warm], spacing, poll)
    create_times = []
    latencies = measure(web, user, slots, spacing, poll, create_times)
    print(json.dumps({"run_id": run_id, "mode": args.mode, "spacing_ms": args.spacing_ms,
                      "poll_ms": args.poll_ms, "samples_ms": latencies, "create_ms": create_times,
                      "median_ms": statistics.median(latencies)}))


if __name__ == "__main__":
    main()
