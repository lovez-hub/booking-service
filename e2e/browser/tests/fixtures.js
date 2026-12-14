import { randomBytes, randomUUID } from "node:crypto";
import { expect, test as base } from "@playwright/test";

const bookingURL = process.env.BOOKING_URL || "https://127.0.0.1:8080";
const webURL = process.env.WEB_URL || "http://127.0.0.1:8083";

// Setup uses the same REST endpoints as the app. Only the direct booking API can provision admins.
async function call(baseURL, route, { token, method = "GET", body, headers: extraHeaders } = {}) {
  const headers = { ...extraHeaders };
  if (token) headers.Authorization = "Bearer " + token;
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const response = await fetch(new URL(route, baseURL), { method, headers, body: JSON.stringify(body) });
  expect(response.ok, `${method} ${route} returned ${response.status}`).toBe(true);
  return response.status === 204 ? undefined : response.json();
}

async function account(role, suffix) {
  const credentials = { email: `${role}-${suffix}@example.test`, password: randomBytes(18).toString("base64url") };
  const admin = role === "admin";
  await call(admin ? bookingURL : webURL, admin ? "/register" : "/api/register", {
    method: "POST", body: { ...credentials, role },
  });
  const { token } = await call(webURL, "/api/login", { method: "POST", body: credentials });
  return { ...credentials, request: (route, options) => call(webURL, "/api" + route, { ...options, token }) };
}

export const test = base.extend({
  office: async ({}, use) => {
    const suffix = randomUUID();
    const [admin, employee] = await Promise.all([account("admin", suffix), account("user", suffix)]);
    const date = new Date(Date.now() + 2 * 86_400_000).toISOString().slice(0, 10);
    // A unique building keeps replacement suggestions independent of other runs.
    const building = "Крыло " + suffix;
    await use({ admin, employee, date, building, suffix: suffix.slice(0, 8) });
  },
});

export async function provisionRoom(office, name) {
  const { room } = await office.admin.request("/rooms/create", {
    method: "POST", body: { name, capacity: 4, building: office.building, equipment: ["экран"] },
  });
  await office.admin.request(`/rooms/${room.id}/schedule/create`, {
    method: "POST", body: { roomId: room.id, daysOfWeek: [1, 2, 3, 4, 5, 6, 7], startTime: "09:00", endTime: "11:00" },
  });
  return room;
}

export async function signIn(page, account, route = "/") {
  await page.goto(route);
  await page.getByLabel("Рабочая почта").fill(account.email);
  await page.getByLabel("Пароль", { exact: true }).fill(account.password);
  await page.getByRole("button", { name: "Войти", exact: true }).click();
}
