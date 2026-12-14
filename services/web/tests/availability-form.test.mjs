import assert from "node:assert/strict";
import test from "node:test";

process.env.TZ = "America/New_York";
const { criteriaQuery, initializeCriteria, readCriteria } = await import("../public/availability-form.js");

function criteriaForm() {
  const field = () => ({
    value: "", error: "", setCustomValidity(message) { this.error = message; },
  });
  const elements = {
    start: field(), capacity: field(), building: field(), equipment: field(),
    zone: { value: "local", options: [{}], addEventListener() {} },
  };
  return {
    elements, addEventListener() {},
    reportValidity() { return Object.values(elements).every(input => !input.error); },
  };
}

test("a subscription preserves the second occurrence of a repeated local time", t => {
  t.mock.method(Date, "now", () => Date.parse("2026-01-01T00:00Z"));
  const form = criteriaForm();
  const start = "2026-11-01T06:30:00.000Z";
  initializeCriteria(form, { start });
  assert.equal(form.elements.zone.value, "utc");
  assert.deepEqual(readCriteria(form), { start });
});

test("a nonexistent wall-clock time cannot silently become a different meeting", t => {
  t.mock.method(Date, "now", () => Date.parse("2026-01-01T00:00Z"));
  const form = criteriaForm();
  form.elements.start.value = "2026-03-08T02:30";
  assert.equal(readCriteria(form), null);
  assert.ok(form.elements.start.error);
});

test("search sends one query value per equipment tag and escapes reserved characters", () => {
  const form = criteriaForm();
  form.elements.capacity.value = "6";
  form.elements.capacity.valueAsNumber = 6;
  form.elements.building.value = "  A & B  ";
  form.elements.equipment.value = " HDMI+USB \n\n Whiteboard ";
  const params = new URLSearchParams(criteriaQuery(readCriteria(form, false)));
  assert.deepEqual([...params], [
    ["minCapacity", "6"], ["building", "A & B"],
    ["equipment", "HDMI+USB"], ["equipment", "Whiteboard"],
  ]);
});
