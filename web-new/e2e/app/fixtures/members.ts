// Fixtures for the Members page: the tenant's users, pending invites, tokens and the write endpoints. Layered on the shell fixture.
// By default it behaves like an OLDER server (the list ignores filters and has no total, create takes no role, removal
// revokes nothing). `enhanced: true` makes it a NEWER one: server-side filters, sort and paging with `meta.total`, a role on
// create, per-session list and revoke, tokens filtered by `created_by`, invites with the inviter's email and `expired`.
import type { Page } from "@playwright/test";

import {
  adminPermissions,
  entitlementsAll,
  mockApi as mockShell,
  me,
} from "./shell";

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
  permissions: ["artifacts:read", "registries:read"],
};

export interface UserRow {
  id: string;
  organization_id: string;
  email: string;
  created_at: string;
  role: string;
  last_active_at?: string;
  status?: "active" | "pending";
  last_login_at?: string;
  session_count?: number;
  token_count?: number;
  auth_providers?: string[];
  display_name?: string;
  login?: string;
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
  row("u2", "bob@acme.test", "publisher", {
    last_active_at: "2025-01-01T10:00:00Z",
  }),
  row("u3", "cy@acme.test", "reader"),
  row("u4", "dee@acme.test", "security_manager", { last_active_at: recent }),
  row("u5", "eli@acme.test", "admin", { last_active_at: recent }),
];

/** The same people as a newer server reports them: status, sign-in providers, counts. */
export const enhancedUsers = (): UserRow[] => [
  row("u1", "ada@acme.test", "admin", {
    last_active_at: recent,
    last_login_at: recent,
    status: "active",
    auth_providers: ["github"],
    display_name: "Ada Lovelace",
    login: "ada-gh",
    session_count: 1,
    token_count: 0,
  }),
  row("u2", "bob@acme.test", "publisher", {
    last_active_at: "2025-01-01T10:00:00Z",
    status: "active",
    auth_providers: ["sso"],
    session_count: 0,
    token_count: 1,
  }),
  row("u3", "cy@acme.test", "reader", {
    status: "pending",
    session_count: 0,
    token_count: 0,
  }),
  row("u4", "dee@acme.test", "security_manager", {
    last_active_at: recent,
    last_login_at: recent,
    status: "active",
    auth_providers: ["github"],
    session_count: 1,
    token_count: 0,
  }),
  row("u5", "eli@acme.test", "admin", {
    last_active_at: recent,
    status: "active",
    session_count: 0,
    token_count: 0,
  }),
];

export interface SessionRow {
  id: string;
  created_at: string;
  last_seen_at: string;
  user_agent: string;
  user_agent_summary: string;
  ip?: string;
  is_current: boolean;
}

export interface MembersWorld {
  users: UserRow[];
  invites: Record<string, unknown>[];
  /** Calls the page made, in order: "METHOD /path" with the JSON body when there is one. */
  writes: string[];
  /** Answer the next POST .../invites with this error instead of creating. */
  inviteError?: { status: number; code: string; message: string };
  /** A newer server (see the file header). */
  enhanced?: boolean;
  /** Query strings of the list requests, newest last (a newer server only). */
  listQueries: string[];
  /** The member's sessions (a newer server). */
  sessions: SessionRow[];
  /** Answer the next role change with this error. */
  roleError?: { status: number; code: string; message: string };
  /** Answer the next removal with this error. */
  removeError?: { status: number; code: string; message: string };
  /** Answer the next POST .../users with this error. */
  createError?: {
    status: number;
    code: string;
    message: string;
    details?: { field: string; message: string }[];
  };
}

export const newWorld = (init: Partial<MembersWorld> = {}): MembersWorld => ({
  users: init.enhanced ? enhancedUsers() : initialUsers(),
  invites: [
    {
      id: "i1",
      tenant_id: "t1",
      github_login: "octocat",
      role: "publisher",
      invited_by: "u1",
      ...(init.enhanced
        ? { invited_by_email: "ada@acme.test", expired: false }
        : {}),
      expires_at: new Date(Date.now() + 9 * 86_400_000).toISOString(),
      created_at: at,
    },
  ],
  writes: [],
  listQueries: [],
  sessions: [
    {
      id: "s1",
      created_at: at,
      last_seen_at: recent,
      user_agent: "Mozilla/5.0",
      user_agent_summary: "Chrome on macOS",
      ip: "10.0.0.1",
      is_current: false,
    },
  ],
  ...init,
});

const DAY = 86_400_000;

/** The newer server's filtering, sorting and paging of GET .../users. */
function serverList(world: MembersWorld, params: URLSearchParams) {
  const q = (params.get("q") ?? "").toLowerCase();
  const roles = params.getAll("role").flatMap((r) => r.split(","));
  const activity = params.getAll("activity").flatMap((a) => a.split(","));
  const now = Date.now();
  const bucket = (u: UserRow) =>
    !u.last_active_at
      ? "never"
      : now - Date.parse(u.last_active_at) <= 30 * DAY
        ? "active_30d"
        : "inactive";
  const matching = world.users.filter(
    (u) =>
      (!q || u.email.toLowerCase().includes(q)) &&
      (roles.length === 0 || roles.includes(u.role)) &&
      (activity.length === 0 || activity.includes(bucket(u))),
  );
  const sort = params.get("sort") ?? "created_at";
  const dir = params.get("dir") === "desc" ? -1 : 1;
  const key = (u: UserRow): string =>
    sort === "email"
      ? u.email
      : sort === "role"
        ? u.role
        : sort === "last_active_at"
          ? (u.last_active_at ?? "")
          : u.created_at;
  const sorted = [...matching].sort((a, b) => {
    if (sort === "last_active_at") {
      if (!a.last_active_at && !b.last_active_at) return 0;
      if (!a.last_active_at) return 1;
      if (!b.last_active_at) return -1;
    }
    return dir * key(a).localeCompare(key(b)) || a.id.localeCompare(b.id);
  });
  const limit = Number(params.get("limit") ?? "1000");
  const start = Number(params.get("cursor") ?? "0");
  const page = sorted.slice(start, start + limit);
  const more = start + limit < sorted.length;
  return {
    data: page,
    meta: {
      total: sorted.length,
      has_more: more,
      ...(more ? { next_cursor: String(start + limit) } : {}),
    },
  };
}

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
            ["r-publisher", "publisher"],
            ["r-reader", "reader"],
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
    (route) => {
      const by = new URL(route.request().url()).searchParams.get("created_by");
      const tokens = [
        {
          id: "k1",
          name: "ci-deploy",
          role: "publisher",
          created_at: at,
          created_by: "u2",
          last_used_at: recent,
        },
      ];
      return route.fulfill({
        json: {
          data:
            world.enhanced && by
              ? tokens.filter((t) => t.created_by === by)
              : tokens,
          meta: { has_more: false },
        },
      });
    },
  );
  await page.route(
    (url) => /^\/api\/v1\/tenants\/t1\/users(\/.*)?$/.test(url.pathname),
    async (route) => {
      const req = route.request();
      const reqUrl = new URL(req.url());
      const path = reqUrl.pathname;
      const rest = path.replace("/api/v1/tenants/t1/users", "");
      const method = req.method();
      const body = req.postData() ?? "";
      const m = /^\/([^/]+)(\/role|\/sessions)?(\/([^/]+))?$/.exec(rest);
      const id = m?.[1];
      // Reading sessions is not a write.
      if (method !== "GET")
        world.writes.push(`${method} ${path} ${body}`.trim());
      if (rest === "" && method === "GET") {
        if (!world.enhanced)
          return route.fulfill({
            json: { data: world.users, meta: { has_more: false } },
          });
        // The menu's count asks too (without a sort): only the page's own requests are recorded.
        if (reqUrl.searchParams.has("sort"))
          world.listQueries.push(reqUrl.search);
        return route.fulfill({ json: serverList(world, reqUrl.searchParams) });
      }
      if (rest === "" && method === "POST") {
        if (world.createError) {
          const { status, ...error } = world.createError;
          return route.fulfill({ status, json: { error } });
        }
        const b = JSON.parse(body) as { email: string; role?: string };
        const created = row(
          "u-new",
          b.email,
          world.enhanced ? (b.role ?? "reader") : "reader",
          world.enhanced ? { status: "pending", token_count: 0 } : {},
        );
        world.users.push(created);
        return route.fulfill({ status: 201, json: created });
      }
      if (m?.[2] === "/role" && method === "PUT") {
        if (world.roleError) {
          const { status, ...error } = world.roleError;
          return route.fulfill({ status, json: { error } });
        }
        world.users = world.users.map((u) =>
          u.id === id
            ? { ...u, role: (JSON.parse(body) as { role: string }).role }
            : u,
        );
        return route.fulfill({ json: { user_id: id } });
      }
      if (m?.[2] === "/sessions" && method === "GET") {
        if (!world.enhanced)
          return route.fulfill({
            status: 404,
            json: { error: { code: "not_found", message: "unmocked" } },
          });
        return route.fulfill({ json: { data: world.sessions } });
      }
      if (m?.[2] === "/sessions" && m[4] && method === "DELETE") {
        world.sessions = world.sessions.filter((s) => s.id !== m[4]);
        return route.fulfill({ status: 204 });
      }
      if (m?.[2] === "/sessions" && method === "DELETE")
        return route.fulfill({ status: 204 });
      if (!m?.[2] && method === "DELETE") {
        if (world.removeError) {
          const { status, ...error } = world.removeError;
          return route.fulfill({ status, json: { error } });
        }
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

/** Entitlements with a seat limit, for a newer server. */
export const seatEntitlements = (max: number, used: number) => ({
  ...entitlementsAll,
  max_members: max,
  member_count: used,
});
