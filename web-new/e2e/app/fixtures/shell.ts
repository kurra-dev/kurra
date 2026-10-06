// Fixtures that mirror the real /api/v1 response shapes (web/src/lib/types.ts, internal/api handlers).
import type { Page, Route } from "@playwright/test";

import { smallSet, type Pkg } from "./packages";

const now = "2026-09-30T00:00:00Z";

// A tenant admin who also holds the owner organization role. Organization keys come only from the organization role.
export const ownerOrgKeys = [
  "entitlements:read",
  "org_audit:read",
  "org_memberships:read",
  "org_memberships:write",
  "org_settings:read",
  "org_tenants:read",
  "organizations:read",
];

export const adminPermissions = [
  "artifacts:read",
  "credentials:read",
  "governance:read",
  "governance:write",
  "registries:read",
  "tokens:read",
  "users:read",
  ...ownerOrgKeys,
];

export const me = {
  user_id: "u1",
  role: "admin",
  permissions: adminPermissions,
  tenant: {
    id: "t1",
    name: "platform-team",
    slug: "platform-team",
    max_upstreams: 10,
  },
  organization: { id: "o1", name: "Acme Corp" },
  org_role: "owner" as "owner" | "auditor" | "viewer" | null,
  login: "ada",
  name: "Ada Lovelace",
};

// A person with read access to packages only and no organization role: no Compliance, no Organization section.
export const viewerMe = {
  ...me,
  role: "viewer",
  org_role: null,
  permissions: ["artifacts:read", "registries:read"],
};

export const organizations = {
  data: [
    { id: "o1", name: "Acme Corp", max_tenants: 5, created_at: now },
    { id: "o2", name: "Globex", max_tenants: 3, created_at: now },
  ],
};

const tenant = (id: string, name: string, org: string) => ({
  id,
  organization_id: org,
  name,
  slug: name,
  max_upstreams: 10,
  created_at: now,
});

export const tenantsByOrg: Record<string, { data: unknown[] }> = {
  o1: {
    data: [
      tenant("t1", "platform-team", "o1"),
      tenant("t2", "data-eng", "o1"),
      tenant("t3", "security", "o1"),
    ],
  },
  o2: { data: [tenant("t9", "platform-team", "o2")] },
};

export const entitlementsAll = {
  max_tenants: 5,
  max_upstreams: 10,
  sso: true,
  advanced_rbac: true,
  artifact_governance: true,
  sbom: true,
  custom_roles: true,
  typosquat_detection: true,
  advisory_quarantine: true,
  osv_proactive_sync: true,
  private_registry: true,
  distributed_runtime: true,
  slsa_provenance: true,
  private_network_allowlist: false,
  audit_export: true,
  workload_identity: true,
  hosted_registry: true,
};

export const entitlementsCore = {
  ...entitlementsAll,
  advanced_rbac: false,
  artifact_governance: false,
  custom_roles: false,
};

/** The tenant's view of an organization plan, as the server builds it: the flags and max_upstreams, no seats. */
export function tenantView(plan: unknown): unknown {
  const rest = { ...(plan as Record<string, unknown>) };
  delete rest.max_tenants;
  delete rest.max_members;
  delete rest.member_count;
  return rest;
}

const rows = (n: number) =>
  Array.from({ length: n }, (_, i) => ({ id: `id-${i}` }));

const override = (name: string, decision: "quarantine" | "block") => ({
  ecosystem: "npm",
  name,
  decision,
  set_at: now,
});

export interface ApiFixture {
  me?: unknown;
  /** The organization's plan (GET /organizations/{o}/entitlements). */
  entitlements?: unknown;
  /** The tenant's view (GET /tenants/{t}/entitlements); default: `entitlements` without seats and max_tenants. */
  tenantEntitlements?: unknown;
  /** Cached packages the Search page lists (default: the Search page fixtures'\ small set). */
  packages?: Pkg[];
  /** Called for POST .../sessions; the tenant id is the argument. */
  onSwitch?: (tenantId: string) => void;
}

/**
 * Answers /api/** by pathname (a glob would also catch Vite's own /src/app/lib/api.ts). Unknown API paths
 * 404 with the real error envelope so a missed mock is loud.
 */
export async function mockApi(page: Page, fixture: ApiFixture = {}) {
  let current = fixture.me ?? me;
  await page.route(
    (url) => url.pathname.startsWith("/api/"),
    async (route: Route) => {
      const url = new URL(route.request().url());
      const p = url.pathname;
      const method = route.request().method();
      const json = (body: unknown, status = 200) =>
        route.fulfill({ status, json: body });

      if (p === "/api/v1/me") return json(current);
      if (p === "/api/v1/organizations") return json(organizations);
      let m = p.match(/^\/api\/v1\/organizations\/([^/]+)\/tenants\/mine$/);
      if (m) return json(tenantsByOrg[m[1] ?? ""] ?? { data: [] });
      m = p.match(/^\/api\/v1\/organizations\/([^/]+)\/tenants$/);
      if (m) return json(tenantsByOrg[m[1] ?? ""] ?? { data: [] });
      if (/\/organizations\/[^/]+\/entitlements$/.test(p)) {
        return json(fixture.entitlements ?? entitlementsAll);
      }
      if (/^\/api\/v1\/tenants\/[^/]+\/entitlements$/.test(p)) {
        return json(
          fixture.tenantEntitlements ??
            tenantView(fixture.entitlements ?? entitlementsAll),
        );
      }
      m = p.match(/^\/api\/v1\/tenants\/([^/]+)\/sessions$/);
      if (m && method === "POST") {
        const id = m[1] ?? "";
        fixture.onSwitch?.(id);
        current = {
          ...(current as object),
          tenant: { ...me.tenant, id: m[1] },
        };
        return json({ tenant_id: id, expires_at: now });
      }
      if (/\/tenants\/[^/]+\/artifacts$/.test(p)) {
        const packages = fixture.packages ?? smallSet;
        const ecosystems = url.searchParams.get("ecosystem")?.split(",");
        const name = url.searchParams.get("name")?.toLowerCase();
        const limit = Number(url.searchParams.get("limit")) || 25;
        const start = Number(url.searchParams.get("cursor") ?? 0);
        const matches = packages.filter(
          (x) =>
            (!ecosystems || ecosystems.includes(x.ecosystem)) &&
            (!name || x.name.toLowerCase().includes(name)),
        );
        return json({
          data: matches.slice(start, start + limit),
          meta:
            start + limit < matches.length
              ? { has_more: true, next_cursor: String(start + limit) }
              : { has_more: false },
        });
      }
      if (/\/tenants\/[^/]+\/bucket$/.test(p)) {
        return json({ tenant_id: "t1", bucket: "kurra-cache" });
      }
      // The unified registries list: four mirrors and one hosted registry (the menu counts).
      if (/\/tenants\/[^/]+\/registries$/.test(p)) {
        const hosted = url.searchParams.get("kind") === "hosted";
        return json({
          data: rows(hosted ? 1 : 4),
          meta: { has_more: false },
        });
      }
      if (/\/tenants\/[^/]+\/upstream-credentials$/.test(p))
        return json({ data: rows(2) });
      if (/\/tenants\/[^/]+\/users$/.test(p)) {
        return json({ data: rows(24), meta: { has_more: false } });
      }
      // Two server pages (200 + 7): the menu never follows next_cursor, so it shows no Tokens count.
      if (/\/tenants\/[^/]+\/tokens$/.test(p)) {
        const cursor = url.searchParams.get("cursor");
        return json(
          cursor
            ? { data: rows(7), meta: { has_more: false } }
            : { data: rows(200), meta: { has_more: true, next_cursor: "c2" } },
        );
      }
      if (/\/tenants\/[^/]+\/artifacts\/governance$/.test(p)) {
        return json({
          data: [
            override("left-pad", "quarantine"),
            override("event-stream", "quarantine"),
            override("colors", "block"),
          ],
        });
      }
      return json(
        {
          error: {
            code: "not_found",
            message: `no fixture for ${method} ${p}`,
          },
        },
        404,
      );
    },
  );
}

/** The old console is not served by the dev server: answer its URLs so a full navigation completes. */
export async function mockOldApp(page: Page) {
  await page.route(
    (url) => url.pathname.startsWith("/dashboard/"),
    (route) =>
      route.fulfill({
        contentType: "text/html",
        body: `<title>old console</title><p id="old">${new URL(route.request().url()).pathname}${new URL(route.request().url()).search}</p>`,
      }),
  );
}
