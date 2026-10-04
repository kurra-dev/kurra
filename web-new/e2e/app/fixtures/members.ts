// Fixtures for the Members page: the tenant's users, pending invites, tokens and the write endpoints. Layered on the shell fixture.
import type { Page } from "@playwright/test";

import { adminPermissions, mockApi as mockShell, me } from "./shell";

const at = "2026-03-01T10:00:00Z";
const recent = new Date(Date.now() - 2 * 86_400_000).toISOString();

export const membersMe = {
  ...me,
  permissions: [
    ...adminPermissions,
    "users:write",
    "sessions:revoke",
    "roles:read",
  ],
};

export const readOnlyMe = {
  ...me,
  role: "auditor",
  permissions: ["artifacts:read", "users:read"],
};

export const noAccessMe = {
  ...me,
  role: "viewer",
  permissions: ["artifacts:read", "upstreams:read"],
};

export interface UserRow {
  id: string;
  organization_id: string;
  email: string;
  created_at: string;
  role: string;
  last_active_at?: string;
}

const row = (
  id: string,
  email: string,
  role: string,
  extra: Partial<UserRow> = {},
): UserRow => ({
  id,
  organization_id: "o1",
  email,
  role,
  created_at: at,
  ...extra,
});

export const initialUsers = (): UserRow[] => [
  row("u1", "ada@acme.test", "admin", { last_active_at: recent }),
  row("u2", "bob@acme.test", "member", {
    last_active_at: "2025-01-01T10:00:00Z",
  }),
  row("u3", "cy@acme.test", "read_only"),
  row("u4", "dee@acme.test", "security_manager", { last_active_at: recent }),
  row("u5", "eli@acme.test", "admin", { last_active_at: recent }),
];

export interface MembersWorld {
  users: UserRow[];
  invites: Record<string, unknown>[];
  /** Calls the page made, in order: "METHOD /path" with the JSON body when there is one. */
  writes: string[];
  /** Answer the next POST .../invites with this error instead of creating. */
  inviteError?: { status: number; code: string; message: string };
}

export const newWorld = (init: Partial<MembersWorld> = {}): MembersWorld => ({
  users: initialUsers(),
  invites: [
    {
      id: "i1",
      tenant_id: "t1",
      github_login: "octocat",
      role: "member",
      invited_by: "u1",
      expires_at: new Date(Date.now() + 9 * 86_400_000).toISOString(),
      created_at: at,
    },
  ],
  writes: [],
  ...init,
});

export async function mockMembers(
  page: Page,
  world: MembersWorld,
  options: { me?: unknown; entitlements?: unknown } = {},
) {
  await mockShell(page, {
    me: options.me ?? membersMe,
    ...(options.entitlements ? { entitlements: options.entitlements } : {}),
  });
  await page.route(
    (url) => url.pathname === "/api/v1/tenants/t1/roles",
    (route) =>
      route.fulfill({
        json: {
          data: [
            ["r-admin", "admin"],
            ["r-sec", "security_manager"],
            ["r-member", "member"],
            ["r-ro", "read_only"],
            ["r-aud", "auditor"],
          ].map(([id, name]) => ({
            id,
            name,
            is_system: true,
            permissions: [],
            created_at: at,
            updated_at: at,
          })),
        },
      }),
  );
  await page.route(
    (url) => url.pathname === "/api/v1/tenants/t1/tokens",
    (route) =>
      route.fulfill({
        json: {
          data: [
            {
              id: "k1",
              name: "ci-deploy",
              role: "member",
              created_at: at,
              created_by: "u2",
              last_used_at: recent,
            },
          ],
          meta: { has_more: false },
        },
      }),
  );
  await page.route(
    (url) => /^\/api\/v1\/tenants\/t1\/users(\/.*)?$/.test(url.pathname),
    async (route) => {
      const req = route.request();
      const path = new URL(req.url()).pathname;
      const rest = path.replace("/api/v1/tenants/t1/users", "");
      const method = req.method();
      const body = req.postData() ?? "";
      if (method !== "GET")
        world.writes.push(`${method} ${path} ${body}`.trim());
      if (rest === "" && method === "GET")
        return route.fulfill({
          json: { data: world.users, meta: { has_more: false } },
        });
      if (rest === "" && method === "POST") {
        const created = row(
          "u-new",
          (JSON.parse(body) as { email: string }).email,
          "read_only",
        );
        world.users.push(created);
        return route.fulfill({ status: 201, json: created });
      }
      const m = /^\/([^/]+)(\/role|\/sessions)?$/.exec(rest);
      const id = m?.[1];
      if (m?.[2] === "/role" && method === "PUT") {
        world.users = world.users.map((u) =>
          u.id === id
            ? { ...u, role: (JSON.parse(body) as { role: string }).role }
            : u,
        );
        return route.fulfill({ json: { user_id: id } });
      }
      if (m?.[2] === "/sessions" && method === "DELETE")
        return route.fulfill({ status: 204 });
      if (!m?.[2] && method === "DELETE") {
        world.users = world.users.filter((u) => u.id !== id);
        return route.fulfill({ status: 204 });
      }
      return route.fulfill({
        status: 404,
        json: { error: { code: "not_found", message: "unmocked" } },
      });
    },
  );
  await page.route(
    (url) => /^\/api\/v1\/tenants\/t1\/invites(\/.*)?$/.test(url.pathname),
    async (route) => {
      const req = route.request();
      const path = new URL(req.url()).pathname;
      const method = req.method();
      const body = req.postData() ?? "";
      if (method !== "GET")
        world.writes.push(`${method} ${path} ${body}`.trim());
      if (method === "GET") return route.fulfill({ json: world.invites });
      if (method === "POST") {
        if (world.inviteError) {
          const { status, ...error } = world.inviteError;
          return route.fulfill({ status, json: { error } });
        }
        const b = JSON.parse(body) as { github_login: string; role: string };
        const created = {
          id: "i-new",
          tenant_id: "t1",
          github_login: b.github_login,
          role: b.role,
          expires_at: new Date(Date.now() + 14 * 86_400_000).toISOString(),
          created_at: at,
        };
        world.invites.push(created);
        return route.fulfill({ status: 201, json: created });
      }
      const id = path.split("/").pop();
      world.invites = world.invites.filter((i) => i.id !== id);
      return route.fulfill({ status: 204 });
    },
  );
}
