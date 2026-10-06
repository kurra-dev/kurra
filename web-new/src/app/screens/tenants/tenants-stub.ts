// A stateful fake of the tenants API for tests: the list, create, rename, delete and grant calls change the world the
// way the server does (name order, the tenant limit as a 403, a soft delete that leaves the list).
import { vi } from "vitest";

import type { OrgMember } from "../../lib/types-activity";
import type { Tenant } from "../../lib/types-shell";

export const AT = "2026-03-01T10:00:00Z";

export const tenant = (id: string, name: string, over: Partial<Tenant> = {}) =>
  ({
    id,
    organization_id: "o1",
    name,
    slug: `${name}-0a1b2c3d`,
    max_upstreams: 5,
    created_at: AT,
    ...over,
  }) satisfies Tenant;

export const person = (
  email: string,
  accounts: [tenantId: string, tenantName: string, role?: string][],
): OrgMember => ({
  email,
  tenants: accounts.map(([tenant_id, tenant_name, role], i) => ({
    tenant_id,
    tenant_name,
    user_id: `${email}-${i}`,
    role: role ?? "admin",
  })),
});

export interface Call {
  method: string;
  path: string;
  query: string;
  body?: unknown;
}

export interface TenantsWorld {
  tenants: Tenant[];
  people: OrgMember[];
  /** The tenant ids the caller has an account in (the switcher's list). */
  mine: string[];
  /** The organization's own limit (0: none). */
  organizationMax: number;
  /** The licensed limit (0: no override). */
  licensedMax: number;
  /** Rows per server page, to exercise the cursor. */
  pageSize: number;
  /** Answer a request with this instead of the normal handling. */
  fail?: (call: Call) => Response | undefined;
  calls: Call[];
}

export const json = (body: unknown, status = 200) =>
  new Response(status === 204 ? null : JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

export const failure = (
  status: number,
  code: string,
  message: string,
  field?: string,
) =>
  json(
    {
      error: {
        code,
        message,
        ...(field ? { details: [{ field, message }] } : {}),
      },
    },
    status,
  );

export function newWorld(over: Partial<TenantsWorld> = {}): TenantsWorld {
  return {
    tenants: [
      tenant("t1", "platform-team"),
      tenant("t2", "data-eng", { created_at: "2026-04-01T10:00:00Z" }),
      tenant("t3", "security", { created_at: "2026-05-01T10:00:00Z" }),
    ],
    people: [
      person("ada@acme.test", [
        ["t1", "platform-team"],
        ["t2", "data-eng"],
      ]),
      person("bob@acme.test", [["t2", "data-eng"]]),
      person("cy@acme.test", [["t3", "security"]]),
    ],
    mine: ["t1", "t2"],
    organizationMax: 0,
    licensedMax: 0,
    pageSize: 200,
    calls: [],
    ...over,
  };
}

const sorted = (list: Tenant[]) =>
  [...list].sort(
    (a, b) => a.name.localeCompare(b.name) || a.id.localeCompare(b.id),
  );

/** Installs the fake as the global fetch and returns the spy. */
export function stubTenantsApi(world: TenantsWorld) {
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    const call: Call = {
      method,
      path: url.pathname,
      query: url.search,
      body,
    };
    world.calls.push(call);
    const forced = world.fail?.(call);
    if (forced) return forced;

    const p = url.pathname;
    if (p === "/api/v1/organizations")
      return json({
        data: [
          {
            id: "o1",
            // eslint-disable-next-line lingui/no-unlocalized-strings -- fake server response in a test double
            name: "Acme",
            max_tenants: world.organizationMax,
            created_at: AT,
          },
        ],
      });
    if (p === "/api/v1/organizations/o1/entitlements")
      return json({ max_tenants: world.licensedMax, max_upstreams: 10 });
    if (p === "/api/v1/organizations/o1/members")
      return json({ data: world.people });
    if (p === "/api/v1/organizations/o1/tenants/mine")
      return json({
        data: sorted(world.tenants.filter((t) => world.mine.includes(t.id))),
      });
    if (p === "/api/v1/organizations/o1/tenants") {
      if (method === "POST") {
        const max =
          world.licensedMax > 0 ? world.licensedMax : world.organizationMax;
        if (max > 0 && world.tenants.length >= max)
          return failure(
            403,
            "quota_exceeded",
            `organization has reached its tenant limit (${max})`,
          );
        const { name, slug } = body as { name: string; slug: string };
        const created = tenant(`t${world.tenants.length + 10}`, name, { slug });
        world.tenants = [...world.tenants, created];
        return json(created, 201);
      }
      const all = sorted(world.tenants);
      const start = Number(url.searchParams.get("cursor") ?? 0);
      const page = all.slice(start, start + world.pageSize);
      const more = start + world.pageSize < all.length;
      return json({
        data: page,
        meta: more
          ? { has_more: true, next_cursor: String(start + world.pageSize) }
          : { has_more: false },
      });
    }
    let m = p.match(/^\/api\/v1\/organizations\/o1\/tenants\/([^/]+)$/);
    if (m) {
      const id = m[1];
      const found = world.tenants.find((t) => t.id === id);
      if (!found) return failure(404, "not_found", "tenant not found");
      if (method === "PUT") {
        const name = (body as { name: string }).name;
        if (!name)
          return failure(422, "validation_error", "name is required", "name");
        const updated = { ...found, name };
        world.tenants = world.tenants.map((t) => (t.id === id ? updated : t));
        return json(updated);
      }
      if (method === "DELETE") {
        world.tenants = world.tenants.filter((t) => t.id !== id);
        return json(null, 204);
      }
    }
    m = p.match(/^\/api\/v1\/organizations\/o1\/tenants\/([^/]+)\/members$/);
    if (m && method === "POST") {
      const { email, role } = body as { email: string; role: string };
      const id = m[1] ?? "";
      const name = world.tenants.find((t) => t.id === id)?.name ?? id;
      world.people = world.people.map((x) =>
        x.email === email
          ? {
              ...x,
              tenants: [
                ...x.tenants,
                { tenant_id: id, tenant_name: name, user_id: "new", role },
              ],
            }
          : x,
      );
      return json({ user: { email }, membership: { role } });
    }
    m = p.match(/^\/api\/v1\/tenants\/([^/]+)\/sessions$/);
    if (m && method === "POST")
      return json({ tenant_id: m[1], expires_at: AT }, 201);
    return failure(404, "not_found", `no stub for ${method} ${p}`);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

/** The calls of one kind, in order. */
export const callsOf = (world: TenantsWorld, method: string, path: RegExp) =>
  world.calls.filter((c) => c.method === method && path.test(c.path));
