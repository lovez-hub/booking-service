import assert from "node:assert/strict";
import test from "node:test";

// Create the module's Intl formatters in a known browser time zone.
process.env.TZ = "America/New_York";
const { localDay, timeRange } = await import("../public/booking-time.js");

test("the spring transition fetches both UTC partitions for a 23-hour local day", () => {
  const { start, end, dates } = localDay("2026-03-08");
  assert.equal(start.toISOString(), "2026-03-08T05:00:00.000Z");
  assert.equal(end.toISOString(), "2026-03-09T04:00:00.000Z");
  assert.deepEqual(dates, ["2026-03-08", "2026-03-09"]);
});

test("the autumn transition covers 25 hours and distinguishes repeated local times", () => {
  const { start, end, dates } = localDay("2026-11-01");
  assert.equal(start.toISOString(), "2026-11-01T04:00:00.000Z");
  assert.equal(end.toISOString(), "2026-11-02T05:00:00.000Z");
  assert.deepEqual(dates, ["2026-11-01", "2026-11-02"]);
  const first = ["2026-11-01T05:00Z", "2026-11-01T05:30Z"];
  const second = ["2026-11-01T06:00Z", "2026-11-01T06:30Z"];
  assert.equal(timeRange(...first), timeRange(...second));
  assert.notEqual(timeRange(...first, true), timeRange(...second, true));
});

test("the move picker combines UTC partitions and drops adjacent local dates", async t => {
  t.mock.method(Date, "now", () => Date.parse("2030-01-01T00:00Z"));
  const { availableSlots } = await import("../public/booking-ui.js");
  const requests = [];
  const slot = start => ({ start, id: start });
  const result = await availableSlots(async path => {
    requests.push(path);
    return path.endsWith("2030-07-01")
      ? { slots: [slot("2030-07-01T03:30Z"), slot("2030-07-01T04:00Z")] }
      : { slots: [slot("2030-07-02T03:30Z"), slot("2030-07-02T04:00Z")] };
  }, "room-id", "2030-07-01");
  assert.deepEqual(requests, ["/rooms/room-id/slots/list?date=2030-07-01", "/rooms/room-id/slots/list?date=2030-07-02"]);
  assert.deepEqual(result.slots.map(item => item.start), ["2030-07-01T04:00Z", "2030-07-02T03:30Z"]);
});

test("conference links accept absolute web URLs without embedded credentials", async () => {
  const { conferenceURL } = await import("../public/booking-ui.js");
  assert.equal(conferenceURL("https://meet.example.test/session"), "https://meet.example.test/session");
  for (const value of ["javascript:void(0)", "/relative", "//example.test/path", "https://user:pass@example.test", null]) {
    assert.equal(conferenceURL(value), null);
  }
});

test("the day view keeps started slots read-only and the move picker offers only future starts", async t => {
  t.mock.method(Date, "now", () => Date.parse("2030-07-01T13:00Z"));
  const { availableSlots } = await import("../public/booking-ui.js");
  const response = { slots: [
    { start: "2030-07-01T12:30Z" }, { start: "2030-07-01T13:00Z" }, { start: "2030-07-01T13:30Z" },
  ] };
  const day = await availableSlots(async path => path.endsWith("07-01") ? response : { slots: [] }, "room-id", "2030-07-01");
  assert.deepEqual(day.startedSlots, response.slots.slice(0, 2));
  assert.deepEqual(day.slots, response.slots.slice(2));
});
