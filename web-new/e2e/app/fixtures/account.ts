// Fixtures for the Account page, shaped like the real self-service API (internal/api/me_self_service.go).
// Layered on the shell fixture (me, organizations, tenants, entitlements): the shell mock is registered first
// and any path this one does not own falls back to it.
import type { Page } from "@playwright/test";

import { mockApi as mockShell, viewerMe } from "./shell";

export interface TokenScope {
  permissions: string[];
  registry_scope: "all" | "selected";
  registry_ids: string[];
}

export interface Token {
  id: string;
  tenant_id: string;
  tenant_name: string;
  name: string;
  role: string;
  plaintext?: string;
  created_at: string;
  last_used_at?: string;
  expires_at?: string;
  scope: TokenScope;
}

// GET /permissions: every key, its verb class and what it acts on.
export const catalog = (
  [
    ["artifacts:read", "read", "tenant"],
    ["npm:pull", "pull", "registry"],
    ["npm:publish", "publish", "registry"],
    ["npm:delete", "delete", "registry"],
    ["oci:pull", "pull", "registry"],
    ["oci:publish", "publish", "registry"],
    ["tokens:write", "write", "tenant"],
  ] as const
).map(([key, verb_class, scope]) => ({
  key,
  description: `About ${key}.`,
  verb_class,
  scope,
  registry_scoped: scope === "registry",
}));

const registryRows = [
  { id: "reg-a", display_name: "npm main", ecosystem: "npm" },
  { id: "reg-b", display_name: "PyPI main", ecosystem: "pypi" },
].map((r) => ({
  ...r,
  tenant_id: "t1",
  kind: "mirror",
  addressing: "path",
  slug: r.id,
  settings: {},
  retention_days: 30,
  state: "active",
  created_at: "2026-09-01T10:00:00Z",
  updated_at: "2026-09-01T10:00:00Z",
}));

/** The tenant's registries as full rows (the shell mock's rows carry only an id), for the registry chooser. */
export async function mockRegistries(page: Page) {
  await page.route(
    (url) => url.pathname === "/api/v1/tenants/t1/registries",
    (route) => {
      const kind = new URL(route.request().url()).searchParams.get("kind");
      return route.fulfill({
        json: {
          data: registryRows.filter((r) => r.kind === kind),
          meta: { has_more: false },
        },
      });
    },
  );
}

// What the signed-in person holds, so the create page has something to offer. tokens:self lets them create a token.
export const holderPermissions = [
  "artifacts:read",
  "registries:read",
  "npm:pull",
  "npm:publish",
  "npm:delete",
  "oci:pull",
  "tokens:self",
  "tokens:write",
];

export interface Session {
  id: string;
  user_agent: string;
  ip: string;
  created_at: string;
  last_seen_at: string;
  is_current: boolean;
}

export const CHROME =
  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36";
export const FIREFOX =
  "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:120.0) Gecko/20100101 Firefox/120.0";

export const tokens: Token[] = [
  {
    id: "k1",
    tenant_id: "t1",
    tenant_name: "platform-team",
    name: "my laptop",
    role: "viewer",
    created_at: "2026-09-01T10:00:00Z",
    last_used_at: "2026-09-10T09:00:00Z",
    scope: {
      permissions: ["npm:pull", "oci:pull"],
      registry_scope: "all",
      registry_ids: [],
    },
  },
  {
    id: "k2",
    tenant_id: "t2",
    tenant_name: "data-eng",
    name: "ci runner",
    role: "viewer",
    created_at: "2026-08-15T10:00:00Z",
    expires_at: "2027-01-01T00:00:00Z",
    scope: {
      permissions: ["npm:publish"],
      registry_scope: "selected",
      registry_ids: ["reg-a", "reg-b"],
    },
  },
];

export const sessions: Session[] = [
  {
    id: "s1",
    user_agent: CHROME,
    ip: "203.0.113.7",
    created_at: "2026-09-29T08:00:00Z",
    last_seen_at: "2026-09-30T08:00:00Z",
    is_current: true,
  },
  {
    id: "s2",
    user_agent: FIREFOX,
    ip: "198.51.100.4",
    created_at: "2026-09-20T10:00:00Z",
    last_seen_at: "2026-09-29T10:00:00Z",
    is_current: false,
  },
];

const ACTIONS = ["token.create", "upstream.create"];
// Ten minutes ago and back, so the default "last 24 hours" window holds them (the feed honours from and to).
const START = Math.floor((Date.now() - 10 * 60_000) / 60_000) * 60_000;
export const events = Array.from({ length: 30 }, (_, i) => ({
  action: ACTIONS[i % 2] as string,
  artifact: `resource-${i}`,
  detail: `event ${i}`,
  tenant_name: "platform-team",
  created_at: new Date(START - i * 90_000).toISOString(),
}));

export interface AccountOptions {
  tokens?: Token[];
  sessions?: Session[];
  /** Answer the sessions routes with this status (404 when the server keeps no session store). */
  sessionsStatus?: number;
  tokensStatus?: number;
  createStatus?: number;
  /** The `token_lifetime` GET /me reports; absent means no expiry configured (or an older server). */
  tokenLifetime?: { default_days: number; max_days?: number };
  /** Answer a create that carries expires_in_days with a 422 on that field (a ceiling the client did not know). */
  rejectDays?: string;
  /** What the signed-in person holds. Defaults to `holderPermissions`. */
  permissions?: string[];
  /** The organization role GET /me reports (`org_role`); default null, no organization role. */
  orgRole?: "owner" | "auditor" | "viewer" | null;
}

export interface Recorded {
  created: unknown[];
  revokedTokens: string[];
  revokedSessions: string[];
  revokedOthers: number;
  activity: URLSearchParams[];
}

export async function mockAccount(
  page: Page,
  options: AccountOptions = {},
): Promise<Recorded> {
  const list = [...(options.tokens ?? tokens)];
  let live = [...(options.sessions ?? sessions)];
  const recorded: Recorded = {
    created: [],
    revokedTokens: [],
    revokedSessions: [],
    revokedOthers: 0,
    activity: [],
  };
  await mockShell(page, {
    me: {
      ...viewerMe,
      permissions: options.permissions ?? holderPermissions,
      org_role: options.orgRole ?? null,
      token_lifetime: options.tokenLifetime ?? { default_days: 90 },
    },
  });
  await page.route(
    (url) => url.pathname === "/api/v1/permissions",
    (route) => route.fulfill({ json: { data: catalog } }),
  );
  await mockRegistries(page);
  await page.route(
    (url) => url.pathname.startsWith("/api/v1/me/"),
    (route) => {
      const url = new URL(route.request().url());
      const p = url.pathname;
      const method = route.request().method();
      const fail = (status: number, message: string) =>
        route.fulfill({
          status,
          json: { error: { code: "internal", message } },
        });
      if (p === "/api/v1/me/tokens" && method === "GET") {
        return options.tokensStatus
          ? fail(options.tokensStatus, "database unavailable")
          : route.fulfill({ json: { data: list } });
      }
      if (p === "/api/v1/me/tokens" && method === "POST") {
        if (options.createStatus) return fail(options.createStatus, "no room");
        const body = route.request().postDataJSON() as {
          name: string;
          permissions: string[];
          registry_ids?: string[];
          expires_in_days?: number;
          never_expires?: boolean;
        };
        recorded.created.push(body);
        if (options.rejectDays && body.expires_in_days !== undefined) {
          return route.fulfill({
            status: 422,
            json: {
              error: {
                code: "validation_error",
                message: "expires_in_days exceeds the maximum token lifetime",
                details: [
                  { field: "expires_in_days", message: options.rejectDays },
                ],
              },
            },
          });
        }
        const created = {
          id: "k9",
          tenant_id: "t1",
          tenant_name: "platform-team",
          name: body.name,
          role: "viewer",
          created_at: "2026-09-30T00:00:00Z",
          plaintext: "cg_0123456789abcdef0123456789abcdef",
          ...(body.never_expires
            ? {}
            : {
                expires_at:
                  body.expires_in_days === undefined
                    ? "2026-12-01T00:00:00Z"
                    : new Date(
                        Date.UTC(2026, 8, 30) +
                          body.expires_in_days * 86_400_000,
                      )
                        .toISOString()
                        .replace(".000Z", "Z"),
              }),
          scope: {
            permissions: body.permissions,
            registry_scope: body.registry_ids?.length
              ? ("selected" as const)
              : ("all" as const),
            registry_ids: body.registry_ids ?? [],
          },
        };
        list.push({ ...created, plaintext: undefined });
        return route.fulfill({ status: 201, json: created });
      }
      let m = p.match(/^\/api\/v1\/me\/tokens\/([^/]+)$/);
      if (m && method === "DELETE") {
        recorded.revokedTokens.push(m[1] ?? "");
        list.splice(
          list.findIndex((x) => x.id === m![1]),
          1,
        );
        return route.fulfill({ status: 204 });
      }
      if (p === "/api/v1/me/sessions" && method === "GET") {
        return options.sessionsStatus
          ? fail(options.sessionsStatus, "not found")
          : route.fulfill({ json: { data: live } });
      }
      if (p === "/api/v1/me/sessions" && method === "DELETE") {
        recorded.revokedOthers += 1;
        live = live.filter((s) => s.is_current);
        return route.fulfill({ status: 204 });
      }
      m = p.match(/^\/api\/v1\/me\/sessions\/([^/]+)$/);
      if (m && method === "DELETE") {
        recorded.revokedSessions.push(m[1] ?? "");
        live = live.filter((s) => s.id !== m![1]);
        return route.fulfill({ status: 204 });
      }
      if (p === "/api/v1/me/activity") {
        recorded.activity.push(url.searchParams);
        const action = url.searchParams.get("action");
        const cursor = Number(url.searchParams.get("cursor") ?? 0);
        const from = url.searchParams.get("from");
        const to = url.searchParams.get("to");
        const all = events.filter(
          (e) =>
            (!action || e.action === action) &&
            (!from || e.created_at >= from) &&
            (!to || e.created_at <= to),
        );
        const more = cursor + 25 < all.length;
        return route.fulfill({
          json: {
            data: all.slice(cursor, cursor + 25),
            meta: {
              has_more: more,
              ...(more ? { next_cursor: String(cursor + 25) } : {}),
              available_actions: ACTIONS,
            },
          },
        });
      }
      return route.fallback();
    },
  );
  return recorded;
}
