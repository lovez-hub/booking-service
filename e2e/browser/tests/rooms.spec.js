import { expect } from "@playwright/test";
import { provisionRoom, signIn, test } from "./fixtures.js";

test("employee moves a meeting from a closed room and cancels it", async ({ page, office }) => {
  const original = await provisionRoom(office, "Оригинал " + office.suffix);
  const replacement = await provisionRoom(office, "Замена " + office.suffix);
  await signIn(page, office.employee, "/#admin");
  await expect(page).toHaveURL(/#rooms$/);
  await expect(page.getByRole("link", { name: "Администрирование" })).toHaveCount(0);
  await page.getByRole("searchbox").fill(original.name);
  await page.getByRole("button", { name: new RegExp(original.name) }).click();
  await page.getByLabel("Дата встречи").fill(office.date);
  await page.getByRole("button", { name: "09:00–09:30", exact: true }).click();
  const created = page.waitForResponse(r => r.url().endsWith("/api/bookings/create") && r.request().method() === "POST");
  await page.getByRole("button", { name: "Забронировать", exact: true }).click();
  const response = await created;
  expect(response.status()).toBe(201);
  const { booking } = await response.json();
  await expect(page.getByRole("heading", { name: "Мои брони", exact: true })).toBeVisible();

  const reason = "Обслуживание вентиляции " + office.suffix;
  await office.admin.request(`/rooms/${original.id}/closures`, {
    method: "POST", body: { start: office.date + "T09:00:00Z", end: office.date + "T09:30:00Z", reason },
  });
  await page.getByRole("button", { name: "Выйти" }).click();
  await signIn(page, office.employee, `/#bookings/${booking.id}`);
  const affected = page.getByRole("article", { name: original.name });
  await expect(affected).toBeFocused();
  await expect(affected.getByText(reason, { exact: false })).toBeVisible();
  await affected.getByRole("button", { name: "Выбрать замену" }).click();
  await affected.getByRole("button", { name: new RegExp(replacement.name) }).click();
  const { bookings } = await office.employee.request("/bookings/my");
  expect(bookings.find(item => item.id === booking.id)).toMatchObject({
    roomId: original.id, slotId: booking.slotId, status: "active",
  });
  await affected.getByRole("button", { name: "Подтвердить перенос" }).click();
  const moved = page.getByRole("article", { name: replacement.name });
  await expect(moved).toBeVisible();
  await page.goto("/");
  await page.goto(`/#bookings/${booking.id}`);
  await expect(moved).toBeFocused();
  await expect(moved.getByText(reason, { exact: false })).toHaveCount(0);
  await expect(moved.getByRole("button", { name: "Выбрать замену" })).toHaveCount(0);
  await moved.getByRole("button", { name: "Отменить бронь" }).click();
  await moved.getByRole("button", { name: "Да, отменить" }).click();
  await expect(moved.getByText("Отменена", { exact: true })).toBeVisible();
  await page.reload();
  await expect(moved.getByText("Отменена", { exact: true })).toBeVisible();
});

test("administrator creates a room, edits the schedule and protects an existing booking", async ({ page, office }) => {
  const name = "Студия " + office.suffix;
  await signIn(page, office.admin);
  await expect(page.getByRole("heading", { name: "Управление переговорными" })).toBeVisible();
  await page.getByRole("button", { name: "Добавить комнату" }).click();
  const dialog = page.getByRole("dialog", { name: "Новая комната" });
  await dialog.getByLabel("Название").fill(name);
  await dialog.getByLabel("Вместимость").fill("4");
  await dialog.getByLabel("Корпус").fill(office.building);
  await dialog.getByLabel("Оборудование").fill("экран");
  const created = page.waitForResponse(r => r.url().endsWith("/api/rooms/create") && r.request().method() === "POST");
  await dialog.getByRole("button", { name: "Создать комнату" }).click();
  const { room } = await (await created).json();
  await expect(dialog).toBeHidden();
  for (const day of ["Понедельник", "Вторник", "Среда", "Четверг", "Пятница", "Суббота", "Воскресенье"]) {
    await page.getByRole("checkbox", { name: day, exact: true }).check();
  }
  const start = page.getByLabel("Начало, UTC");
  await start.fill("09:00");
  await page.getByLabel("Окончание, UTC").fill("11:00");
  await page.getByRole("button", { name: "Создать расписание" }).click();
  await expect(page.getByText("09:00–11:00 UTC", { exact: true })).toBeVisible();
  const edit = page.getByRole("button", { name: "Изменить расписание" });
  const save = page.getByRole("button", { name: "Сохранить изменения" });
  await edit.click();
  await start.fill("08:00");
  await save.click();
  await expect(page.getByText("08:00–11:00 UTC", { exact: true })).toBeVisible();

  const { slots } = await office.employee.request(`/rooms/${room.id}/slots/list?date=${office.date}`);
  const slot = slots.find(s => s.start === office.date + "T08:00:00Z");
  expect(slot).toBeDefined();
  const { booking } = await office.employee.request("/bookings/create", { method: "POST", body: { slotId: slot.id } });
  await edit.click();
  await start.fill("09:00");
  const conflict = page.waitForResponse(r => r.url().endsWith(`/rooms/${room.id}/schedule`) && r.request().method() === "PUT");
  await save.click();
  const rejected = await conflict;
  expect(rejected.status()).toBe(409);
  expect((await rejected.json()).error.code).toBe("SCHEDULE_CONFLICT");
  await expect(page.getByRole("alert").filter({ hasText: "действующую бронь" })).toBeVisible();
  const { schedule } = await office.admin.request(`/rooms/${room.id}/schedule`);
  expect(schedule.startTime).toBe("08:00");

  await page.getByRole("link", { name: "Закрытия", exact: true }).click();
  await page.getByRole("combobox", { name: /Переговорная/ }).selectOption(room.id);
  await page.getByText("Добавить закрытие", { exact: true }).click();
  await page.getByLabel("Начало, UTC").fill(office.date + "T08:00");
  await page.getByLabel("Окончание, UTC").fill(office.date + "T08:30");
  const reason = "Ремонт проектора " + office.suffix;
  await page.getByLabel("Причина закрытия").fill(reason);
  await page.getByRole("button", { name: "Создать закрытие" }).click();
  await expect(page.getByRole("heading", { name: reason })).toBeVisible();
  await page.getByText("Затронутые брони", { exact: true }).click();
  await expect(page.getByText(booking.id, { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Снять закрытие" }).click();
  await page.getByRole("button", { name: "Да, снять" }).click();
  await expect(page.getByRole("heading", { name: reason })).toHaveCount(0);
  await office.employee.request(`/bookings/${booking.id}/cancel`, { method: "POST" });
});
