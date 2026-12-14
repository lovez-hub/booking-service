"""Measure the production queue on a disposable, empty PostgreSQL database and native loopback services."""

import argparse
from contextlib import ExitStack
import json
import os
from pathlib import Path
import signal
import subprocess
import time
from urllib.error import URLError
from urllib.request import urlopen
import uuid

import psycopg
from conference_link_latency import account, measure, prepare
from pipeline_latency import request

API = "http://127.0.0.1:19880"
WEB = "http://127.0.0.1:19883/api"
GRPC = "grpc://127.0.0.1:19885"
MODES = {"poll500": ("poll", "500ms"), "poll100": ("poll", "100ms"), "signal": ("signal", "500ms")}


def start(binary, **settings):
    return subprocess.Popen([binary], env={**os.environ, **settings}, stdout=subprocess.DEVNULL)


def stop(process, force=False):
    if process.poll() is None:
        if force:
            process.kill()
        else:
            process.terminate()
        try:
            process.wait(timeout=12)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()
            raise


def ready(url, proc):
    end = time.monotonic() + 30
    while time.monotonic() < end and proc.poll() is None:
        try:
            with urlopen(url, timeout=.5):
                return
        except (URLError, TimeoutError):
            time.sleep(.01)
    raise RuntimeError(f"service did not start at {url}")


def counter():
    with urlopen(API + "/metrics", timeout=2) as response:
        for line in response.read().decode().splitlines():
            if line.startswith("conference_job_claim_attempts_total "):
                return int(float(line.split()[1]))
    raise RuntimeError("claim counter missing")


def recovery(sql, provider, api, restart, user, slots):
    def book(slot):
        booking = request(WEB + "/bookings/create", user, {"slotId": slot, "createConferenceLink": True})["booking"]
        return booking["id"]

    # Freeze this probe's mock so the first booking is inside an actual provider call.
    provider.send_signal(signal.SIGSTOP)
    try:
        leased = book(slots[0])
        pending = book(slots[1])
        until = time.monotonic() + 2.5
        while True:
            states = dict(sql.execute(
                "SELECT booking_id::text, lease_token IS NOT NULL FROM conference_jobs WHERE booking_id IN (%s,%s)",
                (leased, pending)).fetchall())
            if states in ({leased: True, pending: False}, {leased: False, pending: True}):
                if states[pending]:
                    leased, pending = pending, leased
                break
            if time.monotonic() > until:
                raise RuntimeError(f"could not establish one leased and one ready job: {states}")
            time.sleep(.01)
        stop(api, force=True)
    finally:
        provider.send_signal(signal.SIGCONT)

    start_time = time.monotonic()
    proc = restart()
    ready(API + "/_info", proc)
    healthy_ms = round((time.monotonic() - start_time) * 1000, 3)
    seen = {}
    while len(seen) < 2:
        for item in request(WEB + "/bookings/my", user)["bookings"]:
            key = item["id"]
            if key in (pending, leased) and item.get("conferenceLink"):
                if item["conferenceLink"] != "https://meet.example.test/meetings/" + key:
                    raise RuntimeError("wrong conference link after restart")
                seen.setdefault(key, round((time.monotonic() - start_time) * 1000, 3))
        if time.monotonic() - start_time > 40:
            raise RuntimeError("jobs did not recover")
        time.sleep(.01)
    remaining = sql.execute("SELECT count(*) FROM conference_jobs WHERE booking_id IN (%s,%s)",
                            (leased, pending)).fetchone()[0]
    if remaining:
        raise RuntimeError("finished jobs remain queued")
    return {"api_ready_ms": healthy_ms, "ready_job_ms": seen[pending], "leased_job_ms": seen[leased],
            "remaining_jobs": remaining}


def run_mode(args, sql, provider, name, test_restart):
    mode, interval = MODES[name]
    with ExitStack() as stack:
        def restart():
            proc = start(args.bin_dir / "api", HTTP_ADDR="127.0.0.1:19880", CONFERENCE_URL=GRPC,
                         CONFERENCE_WAIT_MODE=mode, CONFERENCE_POLL_INTERVAL=interval, REDIS_ADDR="")
            stack.callback(stop, proc)
            return proc

        api = restart()
        ready(API + "/_info", api)
        tag = uuid.uuid4().hex[:16]
        admin = account(API, WEB, "admin", tag)
        user = account(API, WEB, "user", tag)
        warm, *slots = prepare(WEB, admin, user, tag, args.samples + 3)
        measure(WEB, user, [warm], .137, .01)
        before, started = counter(), time.monotonic()
        time.sleep(5)
        idle_queries, idle_seconds = counter() - before, time.monotonic() - started
        samples = measure(WEB, user, slots[:args.samples], .137, .01)
        result = {"mode": name, "idle_claims": idle_queries, "idle_seconds": round(idle_seconds, 4),
                  "samples_ms": samples}
        if test_restart:
            result["restart"] = recovery(sql, provider, api, restart, user, slots[-2:])
        return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--bin-dir", required=True, type=Path)
    parser.add_argument("--samples", type=int, default=32)
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    if args.samples < 1:
        parser.error("--samples must be positive")
    with ExitStack() as stack:
        sql = stack.enter_context(psycopg.connect(os.environ["DATABASE_URL"], autocommit=True))
        if sql.execute("SELECT to_regclass('bookings')").fetchone()[0] is not None:
            raise RuntimeError("use a dedicated empty benchmark database")
        provider = start(args.bin_dir / "conference-mock", HTTP_ADDR="127.0.0.1:19882", GRPC_ADDR="127.0.0.1:19885")
        stack.callback(stop, provider)
        ready("http://127.0.0.1:19882/_info", provider)
        web = start(args.bin_dir / "web", HTTP_ADDR="127.0.0.1:19883", BOOKING_URL=API)
        stack.callback(stop, web)
        ready("http://127.0.0.1:19883/_info", web)
        runs = []
        # Rotate positions across three rounds. Each mode gets one crash after steady-state measurement.
        for index, name in enumerate(("poll500", "poll100", "signal", "poll100", "signal", "poll500",
                                      "signal", "poll500", "poll100")):
            runs.append(run_mode(args, sql, provider, name, index >= 6))
            args.output.write_text(json.dumps({"spacing_ms": 137, "read_interval_ms": 10, "runs": runs}, indent=2) + "\n")


if __name__ == "__main__":
    main()
