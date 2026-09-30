import { defineConfig, devices } from "@playwright/test";

import { CHROMIUM_ARGS, CONTEXT_OPTIONS } from "./e2e/support/chromium";

// Each agent picks its own port (KURRA_WEBNEW_PORT, default 5180): Vite runs with strictPort, so a
// busy port fails loudly instead of silently testing another worktree's server.
const port = Number(process.env.KURRA_WEBNEW_PORT ?? 5180);
const baseURL = `http://127.0.0.1:${port}`;

export default defineConfig({
  testDir: "./e2e",
  testIgnore: "app/**", // the application specs run under playwright.app.config.ts
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  // Several agents run browsers at once; a Chromium worker occasionally dies (SIGSEGV), so keep the
  // pool small and retry once. A real mismatch fails both attempts.
  workers: process.env.CI ? undefined : 3,
  retries: process.env.CI ? 2 : 1,
  reporter: "list",
  // Screenshots and diffs are written to .visual/out by e2e/support/visual.ts, not test-results.
  use: {
    baseURL,
    trace: "on-first-retry",
    ...CONTEXT_OPTIONS,
    launchOptions: { args: CHROMIUM_ARGS },
  },
  projects: [
    {
      name: "chromium",
      use: { ...devices["Desktop Chrome"], deviceScaleFactor: 1 },
    },
  ],
  webServer: {
    command: "npm run dev",
    url: baseURL,
    // Set KURRA_WEBNEW_REUSE=1 to attach to a dev server you started yourself on this port.
    reuseExistingServer: !!process.env.KURRA_WEBNEW_REUSE,
    env: { KURRA_WEBNEW_PORT: String(port) },
    timeout: 60_000,
  },
});
