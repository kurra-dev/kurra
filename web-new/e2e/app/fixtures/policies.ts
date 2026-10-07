// Fixtures for the Policies page: the tenant's own settings, the organization's, and the tenant list that carries
// each tenant's raw map (GET /organizations/{org}/tenants). Layered on the shell fixture.
import type { Page } from "@playwright/test";

import { adminPermissions, mockApi as mockShell, me } from "./shell";

export type Settings = Record<string, unknown>;

export const policyMe = {
  ...me,
  permissions: [
    ...adminPermissions,
    "settings:read",
    "settings:write",
    "org_settings:read",
    "org_settings:write",
  ],
};

export interface PolicyWorld {
  tenant: Settings;
  org: Settings;
  other: Settings;
  puts: { path: string; body: { settings: Settings } }[];
}

export const newWorld = (init: Partial<PolicyWorld> = {}): PolicyWorld => ({
  tenant: {},
  org: {},
  other: {},
  puts: [],
  ...init,
});

export async function mockPolicies(
  page: Page,
  world: PolicyWorld,
  options: { me?: unknown; legacy?: boolean } = {},
) {
  await mockShell(page, { me: options.me ?? policyMe });
  await page.route(
    (url) =>
      /^\/api\/v1\/(organizations\/o1\/(settings|tenants)|tenants\/t1\/settings)$/.test(
        url.pathname,
      ),
    async (route) => {
      const req = route.request();
      const p = new URL(req.url()).pathname;
      if (
        req.method() === "PATCH" &&
        p.endsWith("/organizations/o1/settings")
      ) {
        // The organization's map is saved as a merge: only the changed keys arrive, null removes one.
        const body = req.postDataJSON() as { settings: Settings };
        world.puts.push({ path: p, body });
        const merged: Settings = { ...world.org };
        for (const [key, value] of Object.entries(body.settings))
          if (value === null) delete merged[key];
          else merged[key] = value;
        world.org = merged;
        return route.fulfill({ json: merged });
      }
      if (req.method() === "PUT") {
        const body = req.postDataJSON() as { settings: Settings };
        world.puts.push({ path: p, body });
        if (p.endsWith("/organizations/o1/settings")) world.org = body.settings;
        else world.tenant = body.settings;
        return route.fulfill({ status: 204 });
      }
      if (p.endsWith("/organizations/o1/settings")) {
        return route.fulfill({ json: world.org });
      }
      if (p.endsWith("/organizations/o1/tenants")) {
        const t = (id: string, name: string, settings: Settings) => ({
          id,
          organization_id: "o1",
          name,
          slug: name,
          max_upstreams: 10,
          created_at: "2026-09-30T00:00:00Z",
          settings,
        });
        return route.fulfill({
          json: {
            data: [
              t("t1", "platform-team", world.tenant),
              t("t2", "data-eng", world.other),
              t("t3", "security", {}),
            ],
          },
        });
      }
      // `legacy` answers like a server that predates ?include=own: the flat merged map.
      const merged = { ...world.tenant, ...world.org };
      if (
        options.legacy ||
        new URL(req.url()).searchParams.get("include") !== "own"
      )
        return route.fulfill({ json: merged });
      return route.fulfill({ json: { effective: merged, own: world.tenant } });
    },
  );
}
