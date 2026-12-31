import { defineConfig, devices } from "@playwright/test";

export default defineConfig({
  testDir: "tests/e2e",
  retries: 0,
  // Limits for a hung test, not for a slow one: a busy runner takes several
  // times as long, and a new message may take 60 seconds to become searchable.
  timeout: 90_000,
  expect: { timeout: 10_000 },
  // A failure's page, network, and console, which CI keeps.
  use: { trace: "retain-on-failure" },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
