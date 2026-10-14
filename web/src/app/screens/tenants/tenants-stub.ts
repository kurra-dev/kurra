// A stateful fake of the tenants API for tests: the list, create, rename, delete and grant calls change the world the
// way the server does (name order, the tenant limit as a 403, a soft delete that leaves the list).
/* eslint-disable lingui/no-unlocalized-strings -- a test stub: its strings are schema names and fixture data, never shown */
import { vi } from "vitest";

import { expectMatchesSpec } from "@/test/contract";

import type { OrgMember, OrgMemberTenant } from "../../lib/types-activity";
import type { OrgTenant, Tenant } from "../../lib/types-shell";

type MemberRole = NonNullable<OrgMemberTenant["role"]>;

export const AT = "2026-03-01T10:00:00Z";

export const tenant = (
  id: string,
  name: string,
  over: Partial<Tenant> = {},
): Tenant => ({
  id,
  organization_id: "o1",
  name,
  slug: `${name}-0a1b2c3d`,
  max_upstreams: 5,
  created_at: AT,
  ...over,
});

/** A tenant as the organization's list returns it: with its counts. */
export const orgTenant = (
  id: string,
  name: string,
  over: Partial<OrgTenant> = {},
): OrgTenant => ({
  ...tenant(id, name),
  member_count: 0,
  registry_count: 0,
  token_count: 0,
  ...over,
});

export const person = (
  email: string,
  accounts: [tenantId: string, tenantName: string, role?: MemberRole][],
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
  /** Soft-deleted tenants (listed with `include_deleted=true`). */
  removed: Tenant[];
  /** Registries per tenant id, reported as `registry_count`. */
  registries: Record<string, number>;
  /** The tenant the caller is working in: deleting it is a 409. */
  currentId: string;
  /** Ids of removed tenants whose purge has started: they list `purge_started_at` and can't be restored. */
  purging: string[];
  /** The roles the roles list answers with (404 when empty, as a build without the roles routes does). */
  roles: { name: string; permissions: string[] }[];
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
    removed: [],
    registries: {},
    currentId: "t1",
    purging: [],
    roles: [],
    calls: [],
    ...over,
  };
}

/** What the server derives for an omitted slug: lower case words and a random suffix. */
export const derived = (name: string) =>
  `${name.toLowerCase().replace(/[^a-z0-9]+/g, "-")}-9f8e7d6c`;

/** A tenant as the list returns it: with its counts (and `deleted_at` when removed). */
function counted(
  world: TenantsWorld,
  t: Tenant,
  deletedAt?: string,
): OrgTenant {
  return {
    ...t,
    member_count: world.people.filter((p) =>
      p.tenants.some((a) => a.tenant_id === t.id),
    ).length,
    registry_count: world.registries[t.id] ?? 0,
    token_count: 0,
    ...(deletedAt ? { deleted_at: deletedAt } : {}),
    ...(deletedAt && world.purging.includes(t.id)
      ? { purge_started_at: deletedAt }
      : {}),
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
        const { name, slug, grant_creator } = body as {
          name: string;
          slug?: string;
          grant_creator?: string;
        };
        if (!name.trim())
          return failure(422, "validation_error", "name is required", "name");
        const wanted = slug ?? derived(name);
        // A removed tenant keeps its slug until it is purged.
        const holder = world.removed.find((t) => t.slug === wanted);
        if (holder)
          return failure(
            409,
            "conflict",
            `slug "${wanted}" is held by the deleted tenant ${holder.id} (${holder.name}); restore that tenant, or purge it to free the slug`,
            "slug",
          );
        if (world.tenants.some((t) => t.slug === wanted))
          return failure(409, "conflict", "slug is already in use", "slug");
        const created = tenant(`t${world.tenants.length + 10}`, name, {
          slug: wanted,
        });
        world.tenants = [...world.tenants, created];
        return json(
          grant_creator ? { ...created, creator_role: grant_creator } : created,
          201,
        );
      }
      const includeDeleted = url.searchParams.get("include_deleted") === "true";
      const all = sorted([
        ...world.tenants.map((t) => counted(world, t)),
        ...(includeDeleted
          ? world.removed.map((t) => counted(world, t, "2026-06-01T10:00:00Z"))
          : []),
      ]);
      const start = Number(url.searchParams.get("cursor") ?? 0);
      const page = all.slice(start, start + world.pageSize);
      const more = start + world.pageSize < all.length;
      const meta = {
        ...(more
          ? { has_more: true, next_cursor: String(start + world.pageSize) }
          : { has_more: false }),
        total: all.length,
      };
      // The stub must answer as the server does, so the screens are proved against the real shape.
      for (const row of page) expectMatchesSpec("OrgTenant", row);
      expectMatchesSpec("OrgTenantsMeta", meta);
      return json({ data: page, meta });
    }
    let m = p.match(
      /^\/api\/v1\/organizations\/o1\/tenants\/([^/]+)\/restore$/,
    );
    if (m && method === "POST") {
      const id = m[1];
      const found = world.removed.find((t) => t.id === id);
      if (!found) return failure(404, "not_found", "tenant not found");
      if (world.purging.includes(id ?? ""))
        return failure(
          409,
          "conflict",
          "tenant is being purged and can no longer be restored",
        );
      world.removed = world.removed.filter((t) => t.id !== id);
      world.tenants = [...world.tenants, found];
      const grant = (body as { grant_creator?: string } | undefined)
        ?.grant_creator;
      return json(grant ? { ...found, creator_role: grant } : found);
    }
    m = p.match(/^\/api\/v1\/organizations\/o1\/tenants\/([^/]+)\/purge$/);
    if (m && method === "POST") {
      const id = m[1] ?? "";
      if (world.tenants.some((t) => t.id === id))
        return failure(409, "conflict", "tenant is not deleted");
      if (!world.removed.some((t) => t.id === id))
        return failure(404, "not_found", "tenant not found");
      // Accepted: the tenant stays listed as purging until `finishPurges` plays the background job.
      if (!world.purging.includes(id)) world.purging = [...world.purging, id];
      const accepted = { purge_started_at: "2026-06-02T10:00:00Z" };
      expectMatchesSpec("PurgeTenantResponse", accepted);
      return json(accepted, 202);
    }
    m = p.match(/^\/api\/v1\/organizations\/o1\/tenants\/([^/]+)$/);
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
        if (id === world.currentId)
          return failure(
            409,
            "conflict",
            "you are working in this tenant; switch to another tenant before deleting it",
            "tenant_id",
          );
        world.tenants = world.tenants.filter((t) => t.id !== id);
        world.removed = [...world.removed, found];
        return json(null, 204);
      }
    }
    m = p.match(/^\/api\/v1\/organizations\/o1\/tenants\/([^/]+)\/members$/);
    if (m && method === "POST") {
      const { email, role } = body as { email: string; role: MemberRole };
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
    if (/^\/api\/v1\/tenants\/[^/]+\/roles$/.test(p)) {
      if (world.roles.length === 0)
        return failure(404, "not_found", "not found");
      return json({
        data: world.roles.map((r) => ({
          id: r.name,
          name: r.name,
          is_system: true,
          permissions: r.permissions,
          created_at: AT,
          updated_at: AT,
        })),
      });
    }
    m = p.match(/^\/api\/v1\/tenants\/([^/]+)\/sessions$/);
    if (m && method === "POST")
      return json({ tenant_id: m[1], expires_at: AT }, 201);
    return failure(404, "not_found", `no stub for ${method} ${p}`);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

/** The background purge job finishing: every purging tenant leaves the list and its slug is free. */
export function finishPurges(world: TenantsWorld) {
  world.removed = world.removed.filter((t) => !world.purging.includes(t.id));
  world.purging = [];
}

/** The calls of one kind, in order. */
export const callsOf = (world: TenantsWorld, method: string, path: RegExp) =>
  world.calls.filter((c) => c.method === method && path.test(c.path));
