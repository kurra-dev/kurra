// Fixtures for Access > Service principals, shaped like internal/api/service_principals.go: the list, one principal,
// create, update (turn off and on), delete, and its tokens (list, mint, revoke), applied to the world as the server
// would (422 for a role that can't be a ceiling, 409 for a taken name or a turned off principal, 422 for a permission
// outside the role). Layered on the shell fixture, with the account fixture's catalog and registries.
import type { Page } from "@playwright/test";

import { catalog, mockRegistries } from "./account";
import { me, mockApi as mockShell } from "./shell";

const at = "2026-09-01T10:00:00Z";
const BASE = "/api/v1/tenants/t1/service-principals";

/** The shell's admin, with the service principal keys and the registry permissions a token can hold. */
export const spAdminMe = {
  ...me,
  permissions: [
    ...me.permissions,
    "service_principals:read",
    "service_principals:write",
    "roles:read",
    "npm:pull",
    "npm:publish",
    "oci:pull",
  ],
};

/** Reads service principals, changes nothing. */
export const spAuditorMe = {
  ...me,
  role: "auditor",
  permissions: ["artifacts:read", "registries:read", "service_principals:read"],
};

/** Without service_principals:read. */
export const noReadMe = {
  ...me,
  role: "publisher",
  permissions: ["artifacts:read", "registries:read", "npm:pull"],
};

export interface Principal {
  id: string;
  tenant_id: string;
  name: string;
  description?: string;
  role: string;
  disabled: boolean;
  disabled_at?: string;
  /** Live tokens; the mock sets it from `SpWorld.tokens` on every read, as the server counts them. */
  token_count: number;
  created_at: string;
  updated_at: string;
}

export interface SpToken {
  id: string;
  tenant_id: string;
  name: string;
  role: string;
  plaintext?: string;
  created_at: string;
  last_used_at?: string;
  expires_at?: string;
  scope: {
    permissions: string[];
    registry_scope: "all" | "selected";
    registry_ids: string[];
  };
}

export interface SpWorld {
  principals: Principal[];
  tokens: Record<string, SpToken[]>;
  /** Custom roles of the tenant (system roles are added by the mock). */
  customRoles: { name: string; permissions: string[] }[];
  posts: unknown[];
  patches: { id: string; body: unknown }[];
  deletes: string[];
  mints: unknown[];
  revokes: string[];
}

export const principal = (
  id: string,
  name: string,
  role: string,
  extra: Partial<Principal> = {},
): Principal => ({
  id,
  tenant_id: "t1",
  name,
  role,
  disabled: false,
  token_count: 0,
  created_at: at,
  updated_at: at,
  ...extra,
});

export const SECRET = "kurra_e2e0123456789abcdef0123456789ab";

export function newSpWorld(over: Partial<SpWorld> = {}): SpWorld {
  return {
    principals: [
      principal("sp1", "release", "publisher", {
        description: "Publishes from main",
      }),
      principal("sp2", "nightly", "reader", {
        disabled: true,
        disabled_at: at,
      }),
    ],
    tokens: {
      sp1: [
        {
          id: "k1",
          tenant_id: "t1",
          name: "ci",
          role: "publisher",
          created_at: at,
          scope: {
            permissions: ["npm:pull"],
            registry_scope: "all",
            registry_ids: [],
          },
        },
      ],
      sp2: [],
    },
    customRoles: [
      { name: "npm-only", permissions: ["npm:pull"] },
      { name: "mixed", permissions: ["npm:pull", "tokens:write"] },
    ],
    posts: [],
    patches: [],
    deletes: [],
    mints: [],
    revokes: [],
    ...over,
  };
}

const SYSTEM_ROLES = [
  { name: "admin", permissions: ["tokens:write", "npm:pull", "npm:delete"] },
  {
    name: "publisher",
    permissions: [
      "artifacts:read",
      "npm:pull",
      "npm:publish",
      "oci:pull",
      "oci:publish",
    ],
  },
  { name: "reader", permissions: ["artifacts:read", "npm:pull", "oci:pull"] },
];

const registryKeys = new Set<string>(
  catalog.filter((p) => p.scope === "registry").map((p) => p.key),
);

export async function mockServicePrincipals(
  page: Page,
  world: SpWorld,
  options: { me?: unknown } = {},
) {
  await mockShell(page, { me: options.me ?? spAdminMe });
  await mockRegistries(page);
  const error = (
    status: number,
    code: string,
    message: string,
    details?: { field: string; message: string }[],
  ) => ({
    status,
    json: { error: { code, message, ...(details ? { details } : {}) } },
  });
  await page.route(
    (url) => url.pathname === "/api/v1/permissions",
    (route) => route.fulfill({ json: { data: catalog } }),
  );
  await page.route(
    (url) => url.pathname === "/api/v1/tenants/t1/roles",
    (route) =>
      route.fulfill({
        json: {
          data: [
            ...SYSTEM_ROLES.map((r) => ({ ...r, is_system: true })),
            ...world.customRoles.map((r) => ({ ...r, is_system: false })),
          ].map((r) => ({
            id: `r-${r.name}`,
            ...r,
            created_at: at,
            updated_at: at,
          })),
        },
      }),
  );
  const ceilingOk = (name: string) =>
    name === "publisher" ||
    name === "reader" ||
    world.customRoles.some(
      (r) =>
        r.name === name &&
        r.permissions.length > 0 &&
        r.permissions.every((k) => registryKeys.has(k)),
    );
  const roleKeys = (name: string) =>
    [...SYSTEM_ROLES, ...world.customRoles].find((r) => r.name === name)
      ?.permissions ?? [];

  await page.route(
    (url) => url.pathname.startsWith(BASE),
    async (route) => {
      const req = route.request();
      const method = req.method();
      const rest = new URL(req.url()).pathname
        .slice(BASE.length)
        .split("/")
        .filter(Boolean);
      const [id, sub, tokenId] = rest;
      const live = (p: Principal): Principal => ({
        ...p,
        token_count: (world.tokens[p.id] ?? []).length,
      });
      if (!id) {
        if (method === "GET")
          return route.fulfill({
            json: {
              data: world.principals.map(live),
              meta: { has_more: false },
            },
          });
        const body = req.postDataJSON() as {
          name: string;
          description?: string;
          role: string;
        };
        world.posts.push(body);
        if (!ceilingOk(body.role))
          return route.fulfill(
            error(
              422,
              "validation_error",
              "role must be publisher, reader or a custom role holding only registry permissions",
              [
                {
                  field: "role",
                  message:
                    "must be publisher, reader or a custom role holding only registry permissions",
                },
              ],
            ),
          );
        if (
          world.principals.some(
            (p) => p.name.toLowerCase() === body.name.toLowerCase(),
          )
        )
          return route.fulfill(
            error(
              409,
              "conflict",
              "a service principal with this name already exists",
              [
                {
                  field: "name",
                  message:
                    "is already used by another service principal of this tenant",
                },
              ],
            ),
          );
        const created = principal(
          `sp${world.principals.length + 1}`,
          body.name,
          body.role,
          {
            ...(body.description ? { description: body.description } : {}),
          },
        );
        world.principals.push(created);
        world.tokens[created.id] = [];
        return route.fulfill({ status: 201, json: created });
      }
      const sp = world.principals.find((p) => p.id === id);
      if (!sp)
        return route.fulfill(
          error(404, "not_found", "service principal not found"),
        );
      if (!sub) {
        if (method === "GET") return route.fulfill({ json: live(sp) });
        if (method === "PATCH") {
          const body = req.postDataJSON() as Partial<Principal>;
          world.patches.push({ id, body });
          if (body.role !== undefined && !ceilingOk(body.role))
            return route.fulfill(
              error(422, "validation_error", "role", [
                { field: "role", message: "x" },
              ]),
            );
          Object.assign(sp, body, {
            ...(body.disabled === true ? { disabled_at: at } : {}),
          });
          return route.fulfill({ json: live(sp) });
        }
        if (method === "DELETE") {
          world.deletes.push(id);
          world.principals = world.principals.filter((p) => p.id !== id);
          return route.fulfill({ status: 204, body: "" });
        }
      }
      if (sub === "tokens" && !tokenId) {
        if (method === "GET")
          return route.fulfill({
            json: { data: world.tokens[id] ?? [], meta: { has_more: false } },
          });
        const body = req.postDataJSON() as {
          name: string;
          permissions: string[];
          registry_scope: "all" | "selected";
          registry_ids?: string[];
        };
        world.mints.push(body);
        if (sp.disabled)
          return route.fulfill(
            error(
              409,
              "conflict",
              "the service principal is disabled; enable it before minting a token",
            ),
          );
        const outside = body.permissions.filter(
          (k) => !roleKeys(sp.role).includes(k),
        );
        if (outside.length > 0)
          return route.fulfill(
            error(
              422,
              "validation_error",
              "the service principal's role does not grant every requested permission",
              outside.map((k) => ({
                field: "permissions",
                message: `${k} is not granted by the service principal's role`,
              })),
            ),
          );
        const minted: SpToken = {
          id: `k${(world.tokens[id]?.length ?? 0) + 2}`,
          tenant_id: "t1",
          name: body.name,
          role: sp.role,
          created_at: at,
          expires_at: "2026-12-30T00:00:00Z",
          scope: {
            permissions: body.permissions,
            registry_scope: body.registry_scope,
            registry_ids: body.registry_ids ?? [],
          },
        };
        world.tokens[id] = [...(world.tokens[id] ?? []), minted];
        return route.fulfill({
          status: 201,
          json: { ...minted, plaintext: SECRET },
        });
      }
      if (sub === "tokens" && tokenId && method === "DELETE") {
        world.revokes.push(tokenId);
        world.tokens[id] = (world.tokens[id] ?? []).filter(
          (k) => k.id !== tokenId,
        );
        return route.fulfill({ status: 204, body: "" });
      }
      return route.fulfill(error(405, "method_not_allowed", "no"));
    },
  );
}
