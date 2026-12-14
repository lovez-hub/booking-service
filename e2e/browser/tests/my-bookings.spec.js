import { randomUUID } from "node:crypto";
import { expect } from "@playwright/test";
import { provisionRoom, signIn, test } from "./fixtures.js";

// Mask only the link on active bookings. All statuses, including external cancellations, come from the API.
async function holdActiveVideoLink(page, roomId) {
  const endpoint = url => url.pathname === "/api/bookings/my";
  const handler = async route => {
    const response = await route.fetch();
    const data = await response.json();
    for (const item of data.bookings) {
      if (item.roomId === roomId && item.status === "active") item.conferenceLink = null;
    }
    await route.fulfill({ response, json: data });
  };
  await page.route(endpoint, handler);
  return () => page.unroute(endpoint, handler);
}

test("a pending video link appears automatically while the employee is editing its card", async ({ page, office }) => {
  const room = await provisionRoom(office, "Видео " + office.suffix);
  await signIn(page, office.employee);
  await page.getByRole("searchbox").fill(room.name);
  await page.getByRole("button", { name: new RegExp(room.name) }).click();
  await page.getByLabel("Дата встречи").fill(office.date);
  await page.getByRole("button", { name: "09:00–09:30", exact: true }).click();
  await page.getByLabel("Добавить ссылку на видеовстречу").check();

  const releaseLink = await holdActiveVideoLink(page, room.id);
  const creation = page.waitForResponse(r => r.url().endsWith("/api/bookings/create") && r.request().method() === "POST");
  await page.getByRole("button", { name: "Забронировать", exact: true }).click();
  const response = await creation;
  expect(response.status()).toBe(201);
  const { booking } = await response.json();

  const card = page.getByRole("article", { name: room.name });
  const waiting = card.getByText("Готовится ссылка на видеовстречу.");
  await expect(waiting).toBeVisible();
  await card.getByRole("button", { name: "Отменить бронь" }).click();
  const keep = card.getByRole("button", { name: "Оставить бронь" });
  await expect(keep).toBeFocused();
  await releaseLink();
  const link = card.getByRole("link", { name: "Открыть видеовстречу" });
  await expect(link).toHaveAttribute("href", "https://meet.example.test/meetings/" + booking.id, { timeout: 15_000 });
  await expect(waiting).toHaveCount(0);
  await expect(keep).toBeFocused();
});

test("a pending video booking cancelled in another session becomes inactive on the open page", async ({ page, office }) => {
  const room = await provisionRoom(office, "Отмена видео " + office.suffix);
  const { slots } = await office.employee.request(`/rooms/${room.id}/slots/list?date=${office.date}`);
  const { booking } = await office.employee.request("/bookings/create", {
    method: "POST", body: { slotId: slots[0].id, createConferenceLink: true },
  });
  await holdActiveVideoLink(page, room.id);
  await signIn(page, office.employee, "/#bookings/" + booking.id);
  const card = page.getByRole("article", { name: room.name });
  const pending = card.getByText("Готовится ссылка на видеовстречу.");
  await expect(pending).toBeVisible();
  await expect(card.getByRole("button", { name: "Отменить бронь" })).toBeVisible();

  await office.employee.request("/bookings/" + booking.id + "/cancel", { method: "POST" });
  await expect(card.getByText("Отменена", { exact: true })).toBeVisible({ timeout: 15_000 });
  await expect(pending).toHaveCount(0);
  await expect(card.getByRole("button")).toHaveCount(0);
  await expect(card.getByRole("link", { name: "Открыть видеовстречу" })).toHaveCount(0);
});

test("employee previews and cancels this and all later meetings in a weekly series", async ({ page, office }) => {
  const room = await provisionRoom(office, "Серия " + office.suffix);
  const starts = [0, 7, 14, 21].map(days => {
    const start = new Date(office.date + "T09:00:00Z");
    start.setUTCDate(start.getUTCDate() + days);
    return start.toISOString();
  });
  const { series } = await office.employee.request("/booking-series/confirm", {
    method: "POST",
    headers: { "Idempotency-Key": randomUUID() },
    body: { roomId: room.id, start: starts[0], until: starts.at(-1).slice(0, 10), selectedStarts: starts },
  });
  expect(series.occurrences.map(item => item.status)).toEqual(["booked", "booked", "booked", "booked"]);
  const [first, middle, changed, last] = series.occurrences;
  async function available(start) {
    const { slots } = await office.employee.request(`/rooms/${room.id}/slots/list?date=${start.slice(0, 10)}`);
    return slots.map(slot => slot.id);
  }
  const [singleSlot] = await available(last.start);
  const { booking: unrelated } = await office.employee.request("/bookings/create", {
    method: "POST", body: { slotId: singleSlot },
  });
  const card = id => page.locator("#booking-" + id);
  const middleCard = card(middle.bookingId);
  async function preview() {
    await middleCard.getByRole("button", { name: "Отменить бронь" }).click();
    await middleCard.getByRole("button", { name: "Эту и все следующие", exact: true }).click();
    await expect(middleCard.getByText(/3 встречи/)).toBeVisible();
  }

  await signIn(page, office.employee, "/#bookings/" + middle.bookingId);
  await preview();
  await middleCard.getByRole("button", { name: "Оставить брони" }).click();
  await expect(middleCard.getByRole("button", { name: "Отменить бронь" })).toBeVisible();
  expect(await available(middle.start)).not.toContain(middle.slotId);
  expect(await available(last.start)).not.toContain(last.slotId);
  await preview();
  // Another session changes the series after the preview. The reduced set needs a fresh confirmation.
  await office.employee.request("/bookings/" + changed.bookingId + "/cancel", { method: "POST" });
  const confirm = middleCard.getByRole("button", { name: "Подтвердить отмену" });
  const conflict = page.waitForResponse(r => r.url().endsWith("/cancel-following") && r.request().method() === "POST");
  await confirm.click();
  expect((await conflict).status()).toBe(409);
  await expect(middleCard.getByText(/2 встречи/)).toBeVisible();
  expect(await available(middle.start)).not.toContain(middle.slotId);
  expect(await available(last.start)).not.toContain(last.slotId);
  await confirm.click();
  await expect(middleCard.getByText("Отменена", { exact: true })).toBeVisible();

  await page.reload();
  for (const occurrence of [middle, changed, last]) {
    await expect(card(occurrence.bookingId).getByText("Отменена", { exact: true })).toBeVisible();
    expect(await available(occurrence.start)).toContain(occurrence.slotId);
  }
  for (const id of [first.bookingId, unrelated.id]) {
    await expect(card(id).getByText("Подтверждена", { exact: true })).toBeVisible();
  }
  expect(await available(first.start)).not.toContain(first.slotId);
  expect(await available(last.start)).not.toContain(singleSlot);
});
