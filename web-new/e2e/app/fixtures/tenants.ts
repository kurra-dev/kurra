// Fixtures for Organization > Tenants: the organization's tenants (GET .../tenants, paged), its people (GET .../members),
// the switcher's list (tenants/mine) and the create, rename, delete, grant and switch calls, applied to the world as the
// server would (name order, the tenant limit as a 403, a soft delete). Layered on the shell fixture.
import type { Page } from "@playwright/test";

import { me, mockApi as mockShell, viewerMe } from "./shell";

const at = "2026-09-01T10:00:00Z";

/** The shell's admin holds the owner organization role (with the tenant write key) and the current tenant t1. */
export const ownerMe = {
  ...me,
  permissions: [...me.permissions, "org_tenants:write"],
};

/** An organization viewer: reads tenants and nothing else. */
export const readerMe = {
  ...viewerMe,
  org_role: "viewer" as const,
  permissions: [
    ...viewerMe.permissions,
    "organizations:read",
    "org_tenants:read",
    "entitlements:read",
  ],
};

/** A tenant admin with no organization role. */
export const tenantAdminMe = {
  ...viewerMe,
  role: "admin",
  permissions: [...viewerMe.permissions, "users:read", "users:write"],
};

export interface TenantRecord {
  id: string;
  organization_id: string;
  name: string;
  slug: string;
  max_upstreams: number;
  created_at: string;
}

export const record = (
  id: string,
  name: string,
  created = at,
): TenantRecord => ({
  id,
  organization_id: "o1",
  name,
  slug: `${name}-0a1b2c3d`,
  max_upstreams: 10,
  created_at: created,
});

export interface Person {
  email: string;
  accounts: { tenantId: string; tenantName: string }[];
}

export interface TenantsWorld {
  tenants: TenantRecord[];
  people: Person[];
  /** Tenant ids the signed-in person has an account in. */
  mine: string[];
  /** The licensed tenant limit (0: none). */
  limit: number;
  creates: { name: string; slug: string }[];
  renames: { id: string; name: string }[];
  deletes: string[];
  grants: { id: string; email: string; role: string }[];
  switches: string[];
  /** Fail the next create with this status. */
  failCreate?: { status: number; code: string; message: string };
  /** Calls to the organization's tenant list (to prove nothing is requested without the key). */
  listCalls: number;
}

export function newWorld(over: Partial<TenantsWorld> = {}): TenantsWorld {
  return {
    tenants: [
      record("t1", "platform-team", "2026-01-01T10:00:00Z"),
      record("t2", "data-eng", "2026-02-01T10:00:00Z"),
      record("t3", "security", "2026-03-01T10:00:00Z"),
    ],
    people: [
      {
        email: "ada@acme.test",
        accounts: [
          { tenantId: "t1", tenantName: "platform-team" },
          { tenantId: "t2", tenantName: "data-eng" },
        ],
      },
      {
        email: "bob@acme.test",
        accounts: [{ tenantId: "t2", tenantName: "data-eng" }],
      },
      {
        email: "cy@acme.test",
        accounts: [{ tenantId: "t3", tenantName: "security" }],
      },
    ],
    mine: ["t1", "t2"],
    limit: 0,
    creates: [],
    renames: [],
    deletes: [],
    grants: [],
    switches: [],
    listCalls: 0,
    ...over,
  };
}

const sorted = (list: TenantRecord[]) =>
  [...list].sort((a, b) => a.name.localeCompare(b.name));

const error = (
  status: number,
  code: string,
  message: string,
  field?: string,
) => ({
  status,
  json: {
    error: {
      code,
      message,
      ...(field ? { details: [{ field, message }] } : {}),
    },
  },
});

export async function mockTenants(
  page: Page,
  world: TenantsWorld,
  options: { me?: unknown } = {},
) {
  await mockShell(page, {
    me: options.me ?? ownerMe,
    entitlements: { max_tenants: world.limit, max_upstreams: 10 },
    onSwitch: (id) => world.switches.push(id),
  });
  // Later routes win: the list, its writes and the switcher's list replace the shell's read-only answers.
  await page.route(
    (url) => url.pathname === "/api/v1/organizations/o1/tenants/mine",
    (route) =>
      route.fulfill({
        json: {
          data: sorted(world.tenants.filter((t) => world.mine.includes(t.id))),
        },
      }),
  );
  await page.route(
    (url) => url.pathname === "/api/v1/organizations/o1/members",
    (route) =>
      route.fulfill({
        json: {
          data: world.people.map((p) => ({
            email: p.email,
            tenants: p.accounts.map((a) => ({
              tenant_id: a.tenantId,
              tenant_name: a.tenantName,
              user_id: `${p.email}-${a.tenantId}`,
              role: "admin",
            })),
          })),
        },
      }),
  );
  await page.route(
    (url) => url.pathname === "/api/v1/organizations/o1/tenants",
    async (route) => {
      const req = route.request();
      if (req.method() === "POST") {
        const body = req.postDataJSON() as { name: string; slug: string };
        world.creates.push(body);
        if (world.failCreate)
          return route.fulfill(error(...flat(world.failCreate)));
        if (world.limit > 0 && world.tenants.length >= world.limit)
          return route.fulfill(
            error(
              403,
              "quota_exceeded",
              `organization has reached its tenant limit (${world.limit})`,
            ),
          );
        const created = {
          ...record(`t${world.tenants.length + 10}`, body.name),
          slug: body.slug,
        };
        world.tenants = [...world.tenants, created];
        return route.fulfill({ status: 201, json: created });
      }
      world.listCalls += 1;
      return route.fulfill({
        json: { data: sorted(world.tenants), meta: { has_more: false } },
      });
    },
  );
  await page.route(
    (url) =>
      /^\/api\/v1\/organizations\/o1\/tenants\/(?!mine$)[^/]+$/.test(
        url.pathname,
      ),
    async (route) => {
      const req = route.request();
      const id = decodeURIComponent(
        new URL(req.url()).pathname.split("/").pop() ?? "",
      );
      const found = world.tenants.find((t) => t.id === id);
      if (!found)
        return route.fulfill(error(404, "not_found", "tenant not found"));
      if (req.method() === "PUT") {
        const { name } = req.postDataJSON() as { name: string };
        world.renames.push({ id, name });
        world.tenants = world.tenants.map((t) =>
          t.id === id ? { ...t, name } : t,
        );
        return route.fulfill({ json: { ...found, name } });
      }
      if (req.method() === "DELETE") {
        world.deletes.push(id);
        world.tenants = world.tenants.filter((t) => t.id !== id);
        return route.fulfill({ status: 204, body: "" });
      }
      return route.fulfill(error(405, "method_not_allowed", "no"));
    },
  );
  await page.route(
    (url) =>
      /^\/api\/v1\/organizations\/o1\/tenants\/[^/]+\/members$/.test(
        url.pathname,
      ),
    async (route) => {
      const req = route.request();
      const id = new URL(req.url()).pathname.split("/").slice(-2)[0] ?? "";
      const body = req.postDataJSON() as { email: string; role: string };
      world.grants.push({ id, ...body });
      const name = world.tenants.find((t) => t.id === id)?.name ?? id;
      world.people = world.people.map((p) =>
        p.email === body.email
          ? {
              ...p,
              accounts: [...p.accounts, { tenantId: id, tenantName: name }],
            }
          : p,
      );
      return route.fulfill({ json: { membership: { role: body.role } } });
    },
  );
}

const flat = (f: { status: number; code: string; message: string }) =>
  [f.status, f.code, f.message] as const;
