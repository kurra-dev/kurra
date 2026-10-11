import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { defineConfig, devices } from "@playwright/test";

import { APP_BASE } from "./src/app/lib/app-base";

// The application (src/app), served by `npm run dev:app`. Separate from playwright.config.ts (the gallery
// and pixel harness). The dev server uses HTTPS when deploy/dev-tls exists (see vite.app.config.ts).
const root = path.dirname(fileURLToPath(import.meta.url));
const tls = ["cert.pem", "key.pem"].every((f) =>
  fs.existsSync(path.join(root, "../deploy/dev-tls", f)),
);
const port = Number(process.env.KURRA_WEBNEW_APP_PORT ?? 5174);
const baseURL = `${tls ? "https" : "http"}://localhost:${port}`;

export default defineConfig({
  testDir: "./e2e/app",
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  workers: process.env.CI ? undefined : 2,
  retries: process.env.CI ? 2 : 0,
  reporter: "list",
  use: { baseURL, ignoreHTTPSErrors: true, trace: "on-first-retry" },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
  webServer: {
    command: "npm run dev:app",
    url: `${baseURL}${APP_BASE}/`,
    ignoreHTTPSErrors: true,
    reuseExistingServer: !!process.env.KURRA_WEBNEW_REUSE,
    env: { KURRA_WEBNEW_APP_PORT: String(port) },
    timeout: 60_000,
  },
});
