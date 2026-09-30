import fs from "node:fs";
import path from "node:path";

import { test } from "@playwright/test";

import { devLogin, record, settle } from "./support";

// Screenshots of the old (/dashboard/) and new (/dashboard-new/) apps side by side against real data.
// Output: live-check/shots/<app>/<viewport>-<scheme>/<page>.png and live-check/report.json.
const OUT = path.resolve("live-check");

const apps = {
  old: { base: "/dashboard" },
  new: { base: "/dashboard-new" },
} as const;

const viewports = {
  desktop: { width: 1440, height: 900 },
  mobile: { width: 390, height: 844 },
} as const;

const schemes = ["light", "dark"] as const;

// One package per ecosystem the seed produced (web-new/e2e/live/seed.sh).
const details = [
  { id: "npm-lodash", ecosystem: "npm", name: "lodash" },
  { id: "npm-scoped", ecosystem: "npm", name: "@types/node" },
  { id: "pypi-requests", ecosystem: "pypi", name: "requests" },
  { id: "docker-alpine", ecosystem: "docker", name: "library/alpine" },
  {
    id: "helm-loki",
    ecosystem: "helm",
    name: "therealgambo/k8s-charts/loki",
  },
  {
    id: "terraform-random",
    ecosystem: "terraform",
    name: "providers/hashicorp/random",
  },
  { id: "go-uuid", ecosystem: "go", name: "github.com/google/uuid" },
];

const report: Record<string, unknown> = {};

for (const [appName, app] of Object.entries(apps)) {
  for (const [vpName, vp] of Object.entries(viewports)) {
    for (const scheme of schemes) {
      test(`${appName} ${vpName} ${scheme}`, async ({ browser, baseURL }) => {
        const ctx = await browser.newContext({
          baseURL,
          ignoreHTTPSErrors: true,
          viewport: vp,
          colorScheme: scheme,
        });
        await devLogin(ctx.request);
        const page = await ctx.newPage();
        const rec = record(page);
        const dir = path.join(OUT, "shots", appName, `${vpName}-${scheme}`);
        fs.mkdirSync(dir, { recursive: true });
        const key = `${appName}/${vpName}-${scheme}`;
        const pages: Record<string, unknown> = {};
        report[key] = pages;

        async function shot(id: string, url?: string, action?: () => Promise<void>) {
          rec.reset();
          if (url) await page.goto(app.base + url);
          await settle(page);
          if (action) {
            await action();
            await settle(page);
          }
          await page.screenshot({
            path: path.join(dir, `${id}.png`),
            fullPage: true,
          });
          pages[id] = {
            url: page.url().replace(/^https?:\/\/[^/]+/, ""),
            api: rec.data.api.slice(),
            consoleErrors: rec.data.consoleErrors.slice(),
            pageErrors: rec.data.pageErrors.slice(),
            overflowX:
              (await page.evaluate(
                () =>
                  document.documentElement.scrollWidth -
                  document.documentElement.clientWidth,
              )) > 0,
          };
        }

        // (a) landing after sign-in: the bare app root must redirect to Search.
        await shot("a-landing", "/");
        // (b) Search, no query.
        await shot("b-search-empty", "/packages");
        // (c) results, then an ecosystem toggle.
        await shot("c-search-lodash", "/packages?q=lodash");
        await shot("c-search-all", "/packages?q=a");
        await shot("c-search-eco-toggle", "/packages", async () => {
          await page
            .getByRole("button", { name: /^(npm)$/i })
            .first()
            .click();
        });
        // (d) package detail, one per ecosystem.
        for (const d of details) {
          const qs = new URLSearchParams({
            ecosystem: d.ecosystem,
            name: d.name,
          });
          await shot(`d-detail-${d.id}`, `/packages?${qs}`);
        }
        // (e) account menu and scope switcher.
        await shot("e-account-menu", "/packages", async () => {
          await page
            .getByRole("button", { name: /^(Account menu|Account)/ })
            .click();
        });
        await shot("e-scope-switcher", "/packages", async () => {
          await page
            .getByRole("button", { name: /(Default Default|Organization .*Tenant)/ })
            .first()
            .click();
        });

        await ctx.close();
        fs.mkdirSync(OUT, { recursive: true });
        fs.writeFileSync(
          path.join(OUT, `report-${appName}-${vpName}-${scheme}.json`),
          JSON.stringify(report[key], null, 2),
        );
      });
    }
  }
}
