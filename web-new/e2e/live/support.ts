import type { APIRequestContext, BrowserContext, Page } from "@playwright/test";

// Mirrors internal/devlogin's fixed public credentials (see web/e2e/devlogin/devlogin.setup.ts).
export async function devLogin(request: APIRequestContext): Promise<void> {
  const res = await request.post("/oauth/devlogin/login", {
    data: {
      username: "dev@kurra.local",
      password: "kurra-dev-local-only-never-use-in-prod",
    },
  });
  if (!res.ok()) {
    throw new Error(
      `dev login failed (${res.status()}): start the server with -tags devlogin after devseed`,
    );
  }
}

export interface Recorded {
  api: { method: string; url: string; status: number }[];
  consoleErrors: string[];
  pageErrors: string[];
}

/** Records /api calls and console/page errors until `stop`. */
export function record(page: Page): {
  data: Recorded;
  reset: () => void;
} {
  const data: Recorded = { api: [], consoleErrors: [], pageErrors: [] };
  page.on("response", (r) => {
    const u = new URL(r.url());
    if (u.pathname.startsWith("/api/") || u.pathname.startsWith("/oauth/")) {
      data.api.push({
        method: r.request().method(),
        url: u.pathname + u.search,
        status: r.status(),
      });
    }
  });
  page.on("console", (m) => {
    if (m.type() === "error") data.consoleErrors.push(m.text().slice(0, 300));
  });
  page.on("pageerror", (e) => data.pageErrors.push(String(e).slice(0, 300)));
  return {
    data,
    reset: () => {
      data.api.length = 0;
      data.consoleErrors.length = 0;
      data.pageErrors.length = 0;
    },
  };
}

export async function settle(page: Page): Promise<void> {
  await page.waitForLoadState("networkidle").catch(() => {});
  await page.waitForTimeout(400);
}

export type Ctx = BrowserContext;
