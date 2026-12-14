"""Measure asynchronous booking effects on a running test stack (Python 3.9+)."""

import argparse
from collections import Counter
import datetime as dt
import json
import math
import os
import ssl
import subprocess
import sys
import time
from urllib.error import HTTPError, URLError
from urllib.parse import urlencode
from urllib.request import Request, urlopen
import uuid

clock = time.monotonic
KINDS = ("create_report", "move_report", "closure_mail", "availability_mail")


def request(url, token=None, body=None, method=None):
    headers = {"Authorization": "Bearer " + token} if token else {}
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    ca_file = os.environ.get("SSL_CERT_FILE")
    context = ssl.create_default_context(cafile=ca_file) if ca_file and url.startswith("https://") else None
    with urlopen(Request(url, data=data, headers=headers, method=method), timeout=5, context=context) as response:
        return json.load(response)


class Probe:
    def __init__(self):
        self.booking = os.environ.get("BOOKING_URL", "https://127.0.0.1:8080").rstrip("/")
        self.api = os.environ.get("WEB_URL", "http://127.0.0.1:8083").rstrip("/") + "/api"
        self.analytics = os.environ.get("ANALYTICS_URL", self.api).rstrip("/")
        self.mailpit = os.environ.get("MAILPIT_URL", "http://127.0.0.1:8025").rstrip("/")
        self.tag = uuid.uuid4().hex[:16]
        self.day = dt.datetime.now(dt.timezone.utc).date() + dt.timedelta(days=3)
        self.admin, _ = self.account("admin", "admin")

    def account(self, label, role):
        email = f"{self.tag}-{label}@example.test"
        credentials = {"email": email, "password": str(uuid.uuid4())}
        # Administrator provisioning is available only on the private booking endpoint.
        register = self.booking if role == "admin" else self.api
        request(register + "/register", body={**credentials, "role": role})
        return request(self.api + "/login", body=credentials)["token"], email

    def room(self, name):
        room = request(self.api + "/rooms/create", self.admin, {"name": name, "building": name})["room"]["id"]
        path = self.api + "/rooms/" + room
        request(path + "/schedule/create", self.admin, {
            "roomId": room, "daysOfWeek": [self.day.isoweekday()], "startTime": "12:00", "endTime": "12:30",
        })
        slots = request(path + "/slots/list?date=" + self.day.isoformat(), self.reader)["slots"]
        if len(slots) != 1:
            raise RuntimeError("expected one slot in the new room")
        return room, slots[0]["id"]

    def book(self, slot):
        return request(self.api + "/bookings/create", self.reader, {"slotId": slot})["booking"]["id"]

    def prepare(self, phase, size):
        self.reader, self.owner_email = self.account(phase + "-owner", "user")
        waiter, self.waiter_email = self.account(phase + "-waiter", "user")
        cases = []
        for i in range(size):
            name = f"probe-{self.tag}-{phase}-{i}"
            source, old_slot = self.room(name)
            destination, new_slot = self.room(name + "-destination")
            closed, closure_slot = self.room(name + "-closure")
            booking = self.book(old_slot)
            sub = request(self.api + "/subscriptions", waiter, {
                "building": name, "start": self.day.isoformat() + "T12:00:00Z",
            })["subscription"]
            if sub.get("notifiedAt") is not None:
                raise RuntimeError("subscription was already fulfilled before releasing the slot")
            cases.append(dict(source=source, old_slot=old_slot, destination=destination, new_slot=new_slot,
                              closed=closed, closure_slot=closure_slot, booking=booking, subscription=sub["id"],
                              ack={}, observed={}))
        return cases

    def trigger(self, case):
        booking = self.book(case["closure_slot"])
        case["ack"]["create_report"] = clock()
        request(f"{self.api}/bookings/{case['booking']}/reschedule", self.reader,
                {"fromSlotId": case["old_slot"], "slotId": case["new_slot"]})
        case["ack"]["move_report"] = case["ack"]["availability_mail"] = clock()
        closure = request(f"{self.api}/rooms/{case['closed']}/closures", self.admin, {
            "start": self.day.isoformat() + "T12:05:00Z", "end": self.day.isoformat() + "T12:25:00Z",
            "reason": "Pipeline latency probe",
        })["closure"]["id"]
        case["ack"]["closure_mail"] = clock()
        case["closure_mail"] = f"closure.{closure}.{booking}@room-booking.invalid"
        case["availability_mail"] = f"availability.{case['subscription']}@room-booking.invalid"

    def report(self, allow_unavailable=False):
        try:
            result = request(f"{self.analytics}/analytics/rooms/daily?date={self.day}", self.admin)
        except HTTPError as error:
            if allow_unavailable and error.code in (502, 503, 504):
                return None
            raise
        except (URLError, ConnectionError, TimeoutError):
            if allow_unavailable:
                return None
            raise
        if result["date"] != self.day.isoformat():
            raise RuntimeError("unexpected report date")
        return {r["roomId"]: (r["bookings"], r["active"]) for r in result["rooms"]}

    def mail(self, recipient):
        found = Counter()
        start = 0
        while True:
            query = urlencode({"query": "to:" + recipient, "start": start, "limit": 100})
            page = request(self.mailpit + "/api/v1/search?" + query)
            messages = page["messages"]
            for msg in messages:
                if [address["Address"] for address in msg["To"]] != [recipient]:
                    raise RuntimeError("unexpected recipient in the run-specific mailbox")
                found[msg["MessageID"].strip("<>")] += 1
            if len(messages) < 100:
                return found
            start += len(messages)

    def observe(self, active, allow_unavailable=False):
        rows = self.report(allow_unavailable)
        reported = clock()
        report_matches = 0
        if rows is not None:
            for c in active:
                checks = {
                    "create_report": rows.get(c["closed"]) == (1, 1),
                    "move_report": rows.get(c["destination"]) == (1, 1) and c["source"] not in rows,
                }
                for kind, visible in checks.items():
                    if visible:
                        report_matches += 1
                        c["observed"].setdefault(kind, reported)
        unexpected = duplicates = matched_mail = 0
        for kind, recipient in (("closure_mail", self.owner_email), ("availability_mail", self.waiter_email)):
            found = self.mail(recipient)
            seen = clock()
            for c in active:
                count = found.pop(c[kind], 0)
                if count:
                    matched_mail += 1
                    c["observed"].setdefault(kind, seen)
                    duplicates += count - 1
            unexpected += sum(found.values())
        return dict(duplicate_emails=duplicates, unexpected_emails=unexpected, matched_emails=matched_mail,
                    report_available=rows is not None, current_report_matches=report_matches)


def ms(seconds):
    return round(seconds * 1000, 3)


def distribution(seconds):
    if not seconds:
        return {}
    values = sorted(seconds)
    # The empirical nearest-rank definition also applies to small batches.
    return {"min": ms(values[0]), "p50": ms(values[math.ceil(0.50 * len(values)) - 1]),
            "p95": ms(values[math.ceil(0.95 * len(values)) - 1]), "max": ms(values[-1])}


def run_phase(probe, opts, phase, controller):
    print(f"Preparing {phase} fixtures", file=sys.stderr, flush=True)
    cases = probe.prepare(phase, opts.samples)
    deadline = clock() + opts.timeout
    while True:
        rows = probe.report()
        if all(rows.get(c["source"]) == (1, 1) for c in cases):
            break
        if clock() >= deadline:
            raise RuntimeError("setup bookings did not reach the daily report")
        time.sleep(opts.poll_ms / 1000)

    beginning = clock()
    stopped = restart = None
    stopped_checks = None
    needs_start = False
    start_process = None
    control = [controller] if controller else ["docker", "compose"]

    def command(action):
        return control + [action] + ([] if controller else ["analytics", "notifications"])

    def start():
        # Poll while Compose / a native supervisor is still waiting for the services.
        return subprocess.Popen(command("start"), stdout=sys.stderr)

    try:
        if phase == "recovery":
            needs_start = True
            subprocess.run(command("stop"), check=True, stdout=sys.stderr, timeout=60)
            stopped = clock()
        print(f"Submitting {phase} workload", file=sys.stderr, flush=True)
        for i, case in enumerate(cases):
            expected_start = (stopped or beginning) + i * opts.spacing_ms / 1000
            while clock() < expected_start:
                if i and phase == "normal":
                    probe.observe(cases[:i])
                time.sleep(min(opts.poll_ms / 1000, max(0, expected_start - clock())))
            probe.trigger(case)
            if phase == "normal":
                probe.observe(cases[:i + 1])
        if phase == "recovery":
            time.sleep(max(0, stopped + opts.down_seconds - clock()))
            stopped_checks = probe.observe(cases, allow_unavailable=True)
            if (stopped_checks["matched_emails"] or stopped_checks["duplicate_emails"]
                    or stopped_checks["unexpected_emails"] or stopped_checks["current_report_matches"]):
                raise RuntimeError("a measured effect appeared while its consumer was stopped")
            restart = clock()
            start_process = start()
        deadline = clock() + opts.timeout
        while True:
            if start_process and start_process.poll() not in (0, None):
                raise RuntimeError("consumer startup failed")
            probe.observe(cases, allow_unavailable=restart is not None)
            if all(len(c["observed"]) == len(KINDS) for c in cases) or clock() >= deadline:
                break
            time.sleep(opts.poll_ms / 1000)
        if start_process:
            start_process.wait(timeout=60)
            if start_process.returncode:
                raise RuntimeError("consumer startup failed")
            needs_start = False
    finally:
        if needs_start:
            if start_process and start_process.poll() is None:
                try:
                    start_process.wait(timeout=60)
                except subprocess.TimeoutExpired:
                    start_process.kill()
                    start_process.wait(timeout=5)
            subprocess.run(command("start"), check=True, stdout=sys.stderr, timeout=60)

    # Re-read after the observation window for late duplicates and report regressions.
    time.sleep(opts.settle_seconds)
    observed_in_time = [c["observed"].copy() for c in cases]
    final = probe.observe(cases)
    ack_latencies, restart_latencies, missing = {}, {}, {}
    samples = []
    for kind in KINDS:
        acks, caught_up = [], []
        for i, c in enumerate(cases):
            reached = observed_in_time[i].get(kind)
            row = {"case": i + 1, "path": kind, "ack_at_ms": ms(c["ack"][kind] - beginning),
                   "observed_at_ms": None if reached is None else ms(reached - beginning)}
            if reached is not None:
                acks.append(reached - c["ack"][kind])
                if restart is not None:
                    caught_up.append(reached - restart)
            samples.append(row)
        ack_latencies[kind] = distribution(acks)
        missing[kind] = len(cases) - len(acks)
        if restart is not None:
            restart_latencies[kind] = distribution(caught_up)
    return {
        "phase": phase, "stop_complete_at_ms": None if stopped is None else ms(stopped - beginning),
        "restart_invoked_at_ms": None if restart is None else ms(restart - beginning),
        "stopped_ms": None if stopped is None else ms(restart - stopped), "before_restart": stopped_checks,
        "from_ack_ms": ack_latencies, "from_restart_ms": restart_latencies, "missing": missing,
        "final": final, "passed": not any(missing.values()) and not final["duplicate_emails"]
        and not final["unexpected_emails"] and final["matched_emails"] == len(cases) * 2
        and final["current_report_matches"] == len(cases) * 2,
        "samples": samples,
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--normal-only", action="store_true", help="measure without stopping services")
    mode.add_argument("--compose", action="store_true", help="stop/start analytics and notifications in this Compose project")
    mode.add_argument("--control", metavar="PROGRAM", help="executable with stop and start commands for both consumers")
    parser.add_argument("--samples", type=int, default=20, help="independent cases per phase")
    parser.add_argument("--spacing-ms", type=int, default=200, help="target interval between case starts")
    parser.add_argument("--poll-ms", type=int, default=50, help="delay between endpoint polls")
    parser.add_argument("--down-seconds", type=float, default=10, help="minimum downtime from completed stop to restart")
    parser.add_argument("--settle-seconds", type=float, default=3, help="extra window to check for repeated deliveries")
    parser.add_argument("--timeout", type=float, default=120, help="maximum wait for a batch to become visible")
    opts = parser.parse_args()
    if min(opts.samples, opts.poll_ms, opts.timeout) <= 0 or min(opts.spacing_ms, opts.down_seconds, opts.settle_seconds) < 0:
        parser.error("check sample count and timing arguments")
    probe = Probe()
    result = {"run_id": probe.tag, "utc": dt.datetime.now(dt.timezone.utc).isoformat(),
              "report_date": probe.day.isoformat(), "samples_per_phase": opts.samples,
              "poll_ms": opts.poll_ms, "target_spacing_ms": opts.spacing_ms, "minimum_down_seconds": opts.down_seconds,
              "duplicate_observation_seconds": opts.settle_seconds, "phases": []}
    phases = ["normal"] if opts.normal_only else ["normal", "recovery"]
    for phase in phases:
        result["phases"].append(run_phase(probe, opts, phase, opts.control))
    print(json.dumps(result, indent=2))
    return 0 if all(p["passed"] for p in result["phases"]) else 1


if __name__ == "__main__":
    sys.exit(main())
