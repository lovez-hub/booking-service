import { fileURLToPath } from "node:url";
import { defineConfig } from "@playwright/test";

// Playwright workers provision admins over the private booking API.
process.env.NODE_EXTRA_CA_CERTS ||= fileURLToPath(new URL("../../secrets/tls/ca.crt", import.meta.url));

export default defineConfig({
  testDir: "./tests",
  fullyParallel: true,
  workers: 2,
  forbidOnly: Boolean(process.env.CI),
  reporter: "list",
  use: {
    baseURL: process.env.WEB_URL || "http://127.0.0.1:8083",
    locale: "ru-RU",
    timezoneId: "UTC",
    launchOptions: { executablePath: process.env.CHROMIUM_EXECUTABLE_PATH },
    screenshot: "only-on-failure",
  },
});
