import { defineConfig, devices } from "@playwright/test";

// Real e2e config, but deliberately narrow scope for now: everything
// past sign-in needs a live session cookie, which needs either a real
// GitHub OAuth round-trip (a test IdP app, not set up in this repo yet)
// or a backdoor login endpoint this codebase intentionally doesn't ship
// — see e2e/sign-in.spec.ts's doc comment. Authenticated-screen e2e
// coverage is a follow-up once a test OAuth app exists (CI secrets), not
// something to fake around.
export default defineConfig({
  testDir: "./e2e",
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 2 : 0,
  reporter: "list",
  use: {
    baseURL: process.env.KURRA_WEB_BASE_URL ?? "http://localhost:5173",
    trace: "on-first-retry",
    // Both targets this points at are dev-only, self-signed TLS: `make
    // run`/`make frontend-dev`'s dev-tls cert, or `make dev-up`'s same
    // cert served by kurra itself. `playwright test` (unlike the
    // codegen/open CLI) has no --ignore-https-errors flag — this is the
    // actual place to turn that off.
    ignoreHTTPSErrors: true,
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
  // No webServer entry — `make frontend-e2e` documents what has to
  // already be running (`make run` + `make frontend-dev`) rather than
  // this config trying to orchestrate a full API+DB stack itself.
});
