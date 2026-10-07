import { defineConfig, devices } from "@playwright/test";

// Authenticated-screen coverage (dashboard, upstreams, ...) needs a real
// signed-in session. kurra's only human login otherwise is
// internal/githubauth's real GitHub OAuth round-trip — not something to
// fake in e2e. Instead, that coverage runs against a server built with
// `-tags devlogin` (internal/devlogin's static-credential login
// endpoint, physically absent from every other build — see that
// package's doc), opted into via KURRA_E2E_DEVLOGIN=1 (see `make
// frontend-e2e-devlogin`, which pairs it with `make devlogin-seed` +
// `make run DEVLOGIN=1`). Left unset — including plain `make frontend-e2e`
// against an ordinary `make run` server — only the unauthenticated
// sign-in spec runs, same as before this existed.
const devlogin = !!process.env.KURRA_E2E_DEVLOGIN;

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
  projects: [
    // devlogin/ holds the setup + authenticated specs — excluded here so
    // they don't also run unauthenticated (and fail) under this project.
    { name: "chromium", testIgnore: /devlogin\//, use: { ...devices["Desktop Chrome"] } },
    ...(devlogin
      ? [
          {
            name: "devlogin-setup",
            testDir: "./e2e/devlogin",
            testMatch: /\.setup\.ts$/,
            use: { ...devices["Desktop Chrome"] },
          },
          {
            name: "authenticated",
            testDir: "./e2e/devlogin",
            testIgnore: /\.setup\.ts$/,
            use: { ...devices["Desktop Chrome"], storageState: "e2e/.auth/devlogin-state.json" },
            dependencies: ["devlogin-setup"],
          },
        ]
      : []),
  ],
  // No webServer entry — `make frontend-e2e` documents what has to
  // already be running (`make run` + `make frontend-dev`) rather than
  // this config trying to orchestrate a full API+DB stack itself.
});
