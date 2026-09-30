import { defineConfig, devices } from "@playwright/test";

// Opt-in live check against a REAL kurra server (see the live check notes). Not part of `npm run e2e` or CI.
// Run: KURRA_LIVE_BASE_URL=https://localhost:8080 npm run e2e:live
export default defineConfig({
  testDir: "./e2e/live",
  testMatch: /.*\.spec\.ts/,
  fullyParallel: false,
  workers: 1,
  retries: 0,
  timeout: 180_000,
  reporter: "list",
  outputDir: "./live-check/test-results",
  use: {
    baseURL: process.env.KURRA_LIVE_BASE_URL ?? "https://localhost:8080",
    ignoreHTTPSErrors: true,
    ...devices["Desktop Chrome"],
  },
});
