// Fixtures for the Roles page: the permission catalog, a tenant's roles (system plus custom) and the write endpoints.
// Layered on the shell fixture.
import type { Page } from "@playwright/test";

import { adminPermissions, mockApi as mockShell, me } from "./shell";

const at = "2026-09-01T09:30:00Z";

export const rolesMe = {
  ...me,
  permissions: [...adminPermissions, "roles:read", "roles:write"],
};

export const readOnlyMe = {
  ...me,
  role: "auditor",
  permissions: [...adminPermissions, "roles:read"],
};

export const catalog = [
  { key: "artifacts:read", description: "Browse cached artifacts" },
  { key: "oci_images:read", description: "Browse cached container images" },
  { key: "upstreams:read", description: "See upstream registries" },
  {
    key: "upstreams:write",
    description: "Add, change and remove upstream registries",
  },
  { key: "tokens:read", description: "See API tokens" },
  {
    key: "tokens:write",
    description: "Create and revoke API tokens for others",
  },
  {
    key: "governance:read",
    description: "See isolated and denylisted artifacts",
  },
  {
    key: "governance:write",
    description: "Isolate, release and denylist artifacts",
  },
  { key: "org_settings:write", description: "Change organization settings" },
];

export interface RoleRow {
  id: string;
  tenant_id?: string;
  name: string;
  description?: string;
  is_system: boolean;
  permissions: string[];
  created_at: string;
  updated_at: string;
  member_count?: number;
  token_count?: number;
}

const role = (
  id: string,
  name: string,
  permissions: string[],
  extra: Partial<RoleRow> = {},
): RoleRow => ({
  id,
  name,
  is_system: true,
  permissions,
  created_at: at,
  updated_at: at,
  ...extra,
});

export const initialRoles = (): RoleRow[] => [
  role(
    "r-admin",
    "admin",
    catalog.slice(0, 8).map((c) => c.key),
  ),
  role("r-sec", "security_manager", [
    "artifacts:read",
    "governance:read",
    "governance:write",
  ]),
  role("r-member", "member", [
    "artifacts:read",
    "oci_images:read",
    "upstreams:read",
  ]),
  role("r-ro", "read_only", [
    "artifacts:read",
    "upstreams:read",
    "tokens:read",
  ]),
  role("r-aud", "auditor", ["artifacts:read", "governance:read"]),
  role("c-bot", "Deploy bot", ["artifacts:read", "oci_images:read"], {
    is_system: false,
    tenant_id: "t1",
    description: "CI pushes and pulls images",
    updated_at: "2026-09-20T14:05:00Z",
  }),
  role("c-spare", "Spare", [], { is_system: false, tenant_id: "t1" }),
];

export interface RolesWorld {
  roles: RoleRow[];
  posts: unknown[];
  puts: { id: string; body: unknown }[];
  deletes: string[];
  /** A newer server: role name -> counts carried on every role of the list (absent: an older server). */
  serverCounts?: Record<string, { members: number; tokens: number }>;
  /** Answer the next POST with this error instead of creating. */
  postError?: {
    status: number;
    code: string;
    message: string;
    details?: { field: string; message: string }[];
  };
}

export const newWorld = (init: Partial<RolesWorld> = {}): RolesWorld => ({
  roles: initialRoles(),
  posts: [],
  puts: [],
  deletes: [],
  ...init,
});

export async function mockRoles(
  page: Page,
  world: RolesWorld,
  options: { me?: unknown; entitlements?: unknown } = {},
) {
  await mockShell(page, {
    me: options.me ?? rolesMe,
    ...(options.entitlements ? { entitlements: options.entitlements } : {}),
  });
  await page.route(
    (url) => url.pathname === "/api/v1/permissions",
    (route) => route.fulfill({ json: { data: catalog } }),
  );
  // Members per role: two people hold "member"; none hold the custom roles.
  await page.route(
    (url) => url.pathname === "/api/v1/tenants/t1/users",
    (route) =>
      route.fulfill({
        json: {
          data: [{ role: "member" }, { role: "member" }, { role: "admin" }],
          meta: { has_more: false },
        },
      }),
  );
  await page.route(
    (url) => /^\/api\/v1\/tenants\/t1\/roles(\/[^/]+)?$/.test(url.pathname),
    async (route) => {
      const req = route.request();
      const id = new URL(req.url()).pathname.split("/roles/")[1];
      if (req.method() === "POST") {
        const body = req.postDataJSON() as Partial<RoleRow>;
        world.posts.push(body);
        if (world.postError) {
          const { status, ...error } = world.postError;
          return route.fulfill({ status, json: { error } });
        }
        const created: RoleRow = {
          id: "c-new",
          tenant_id: "t1",
          is_system: false,
          name: body.name ?? "",
          permissions: body.permissions ?? [],
          created_at: at,
          updated_at: at,
          ...(body.description ? { description: body.description } : {}),
        };
        world.roles.push(created);
        return route.fulfill({ status: 201, json: created });
      }
      if (req.method() === "PUT" && id) {
        const body = req.postDataJSON() as Partial<RoleRow>;
        world.puts.push({ id, body });
        world.roles = world.roles.map((r) =>
          r.id === id ? { ...r, ...body } : r,
        );
        return route.fulfill({ json: world.roles.find((r) => r.id === id) });
      }
      if (req.method() === "DELETE" && id) {
        world.deletes.push(id);
        world.roles = world.roles.filter((r) => r.id !== id);
        return route.fulfill({ status: 204 });
      }
      const counts = world.serverCounts;
      return route.fulfill({
        json: {
          data: counts
            ? world.roles.map((r) => ({
                ...r,
                member_count: counts[r.name]?.members ?? 0,
                token_count: counts[r.name]?.tokens ?? 0,
              }))
            : world.roles,
        },
      });
    },
  );
}
