import { defineConfig, devices } from "@playwright/test";

const chromium = process.env.PLAYWRIGHT_CHROME_PATH;

export default defineConfig({
  testDir: "./e2e",
  timeout: 60_000,
  expect: { timeout: 12_000 },
  workers: 1,
  use: {
    ...devices["Desktop Chrome"],
    baseURL: process.env.TABLEORDER_WEB_URL ?? "http://127.0.0.1:3000",
    launchOptions: chromium ? { executablePath: chromium } : {},
    trace: "retain-on-failure",
  },
});
