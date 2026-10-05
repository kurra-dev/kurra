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

/**
 * Signs in as a seeded persona (`make dev-personas-seed`), by role name and tenant slug, e.g.
 * `signInAs(request, { role: "read_only" })`. Tenant defaults to `default`; a user's email local part
 * (`email: "multi"`) picks between several personas on one role. Needs a -tags devlogin server.
 */
export async function signInAs(
  request: APIRequestContext,
  {
    role,
    tenant = "default",
    email,
  }: { role: string; tenant?: string; email?: string },
): Promise<void> {
  const list = await request.get("/oauth/devlogin/personas");
  if (!list.ok()) {
    throw new Error(
      `persona list failed (${list.status()}): start the stack with make dev-up-personas`,
    );
  }
  const { data } = (await list.json()) as {
    data: {
      user_id: string;
      tenant_id: string;
      tenant_slug: string;
      role_name: string;
      email: string;
    }[];
  };
  const match = data.find(
    (p) =>
      p.role_name === role &&
      p.tenant_slug === tenant &&
      (email === undefined || p.email.split("@")[0] === email),
  );
  if (!match) {
    throw new Error(`no persona with role ${role} in tenant ${tenant}`);
  }
  const res = await request.post("/oauth/devlogin/switch", {
    data: { user_id: match.user_id, tenant_id: match.tenant_id },
  });
  if (!res.ok()) throw new Error(`persona switch failed (${res.status()})`);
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
