// Fixtures for the Credentials page: the upstream-credentials API (list, create, patch, delete with the in-use 409) over the
// registries fixture, whose mirrors reference the credentials. State changes are applied to the world as the server would.
import type { Page } from "@playwright/test";

import {
  adminMe as registriesAdminMe,
  mockRegistries,
  newWorld as newRegistriesWorld,
  reg,
  type RegistriesWorld,
} from "./registries";
import { adminPermissions, me } from "./shell";

const at = "2026-03-01T10:00:00Z";

export const adminMe = {
  ...registriesAdminMe,
  permissions: [...registriesAdminMe.permissions, "credentials:write"],
};

/** Reads credentials and the mirrors, changes nothing. */
export const readOnlyMe = {
  ...me,
  role: "auditor",
  permissions: [...adminPermissions, "registries:read", "credentials:read"],
};

/** No credentials:read at all. */
export const noAccessMe = {
  ...me,
  role: "publisher",
  permissions: adminPermissions.filter((p) => !p.startsWith("credentials:")),
};

export interface Credential {
  id: string;
  tenant_id: string;
  name: string;
  description?: string;
  scheme: "basic" | "bearer" | "raw";
  username?: string;
  created_at: string;
  updated_at: string;
  /** Newer servers only (see `CredentialsWorld.newer`). */
  secret_rotated_at?: string;
  last_used_at?: string;
}

export interface CredentialsWorld {
  credentials: Credential[];
  registries: RegistriesWorld;
  posts: { path: string; body: Record<string, unknown> }[];
  patches: { path: string; body: Record<string, unknown> }[];
  deletes: string[];
  /** Every verify call: the credential id and the body. */
  verifies: { id: string; body: Record<string, unknown> }[];
  /** Answer every credentials list with this status. */
  listStatus?: number;
  /**
   * Behave as a newer server: rotation and last-use times, `registries` and `used_by_count` on each credential, `meta.total`,
   * the `q` and `scheme` filters and the verify endpoint. Absent: the older server the page must keep working against.
   */
  newer?: boolean;
  /** Newer server: the verify answer (default: accepted). */
  verifyAnswer?: Record<string, unknown>;
  /** Every list request URL (path and query), to assert what the page asked for. */
  listUrls: string[];
}

export const newWorld = (
  init: Partial<CredentialsWorld> = {},
): CredentialsWorld => {
  const registries = newRegistriesWorld();
  // A second mirror on the same credential, so "+N more" and the in-use refusal have something to list.
  registries.registries.push(
    reg({
      id: "corp",
      slug: "corp-npm",
      display_name: "Corp npm",
      upstream_url: "https://npm.corp.example",
      upstream_credential_id: "cr1",
    }),
    reg({
      id: "extra",
      ecosystem: "pypi",
      slug: "extra",
      display_name: "Extra index",
      upstream_url: "https://pypi.corp.example",
      upstream_credential_id: "cr1",
    }),
  );
  return {
    credentials: [
      {
        id: "cr1",
        tenant_id: "t1",
        name: "hub-login",
        description: "Docker Hub pulls",
        scheme: "basic",
        username: "ci-bot",
        created_at: at,
        updated_at: "2026-03-05T10:00:00Z",
      },
      {
        id: "cr2",
        tenant_id: "t1",
        name: "ghcr-token",
        scheme: "bearer",
        created_at: at,
        updated_at: at,
      },
      {
        id: "cr3",
        tenant_id: "t1",
        name: "cargo-key",
        scheme: "raw",
        created_at: at,
        updated_at: at,
      },
    ],
    registries,
    posts: [],
    patches: [],
    deletes: [],
    verifies: [],
    listUrls: [],
    ...init,
  };
};

/** A credential as the server answers: a newer one adds the rotation, last use and the usage of every state. */
function present(world: CredentialsWorld, c: Credential): Credential {
  if (!world.newer) return c;
  const registries = world.registries.registries
    .filter((r) => r.upstream_credential_id === c.id)
    .map((r) => ({ id: r.id, state: r.state }));
  return {
    ...c,
    secret_rotated_at: c.secret_rotated_at ?? c.created_at,
    registries,
    used_by_count: registries.filter((r) => r.state === "active").length,
  } as Credential;
}

export async function mockCredentials(
  page: Page,
  world: CredentialsWorld,
  options: { me?: unknown } = {},
) {
  await mockRegistries(page, world.registries, {
    me: options.me ?? adminMe,
  });
  // Registered after the registries fixture's own credentials route, so this one answers.
  await page.route(
    (url) => url.pathname.startsWith("/api/v1/tenants/t1/upstream-credentials"),
    async (route) => {
      const req = route.request();
      const path = new URL(req.url()).pathname;
      const method = req.method();
      const tail = path.replace("/api/v1/tenants/t1/upstream-credentials", "");
      const fulfill = (status: number, json?: unknown) =>
        route.fulfill(json === undefined ? { status } : { status, json });

      if (tail === "") {
        if (method === "POST") {
          const body = req.postDataJSON() as Record<string, unknown>;
          world.posts.push({ path, body });
          if (world.credentials.some((c) => c.name === body.name))
            return fulfill(409, {
              error: {
                code: "conflict",
                message: "an upstream credential with this name already exists",
                details: [{ field: "name", message: "already in use" }],
              },
            });
          const created: Credential = {
            id: "cr-new",
            tenant_id: "t1",
            name: String(body.name),
            ...(body.description
              ? { description: String(body.description) }
              : {}),
            scheme: body.scheme as Credential["scheme"],
            ...(body.username ? { username: String(body.username) } : {}),
            created_at: at,
            updated_at: at,
          };
          world.credentials.push(created);
          return fulfill(201, present(world, created));
        }
        world.listUrls.push(path + new URL(req.url()).search);
        if (world.listStatus)
          return fulfill(world.listStatus, {
            error: { code: "forbidden", message: "no" },
          });
        if (!world.newer)
          return fulfill(200, {
            data: world.credentials,
            meta: { has_more: false },
          });
        const params = new URL(req.url()).searchParams;
        const q = params.get("q")?.toLowerCase();
        const schemes = params.getAll("scheme").flatMap((s) => s.split(","));
        const matching = world.credentials
          .filter(
            (c) =>
              (!q ||
                c.name.toLowerCase().includes(q) ||
                (c.description ?? "").toLowerCase().includes(q)) &&
              (schemes.length === 0 || schemes.includes(c.scheme)),
          )
          .sort((a, b) => a.name.localeCompare(b.name));
        return fulfill(200, {
          data: matching.map((c) => present(world, c)),
          meta: { has_more: false, total: matching.length },
        });
      }

      const verifyMatch = tail.match(/^\/([^/]+)\/verify$/);
      if (verifyMatch && method === "POST") {
        world.verifies.push({
          id: verifyMatch[1]!,
          body: req.postDataJSON() as Record<string, unknown>,
        });
        return fulfill(
          200,
          world.verifyAnswer ?? {
            ok: true,
            status: 200,
            reachable: true,
            message: "The upstream accepted the credential.",
            checked_at: "2026-04-02T10:00:00Z",
          },
        );
      }

      const id = tail.slice(1);
      const c = world.credentials.find((x) => x.id === id);
      if (!c)
        return fulfill(404, { error: { code: "not_found", message: "no" } });
      if (method === "PATCH") {
        const body = req.postDataJSON() as Record<string, unknown>;
        world.patches.push({ path, body });
        const { secret: _secret, ...rest } = body;
        void _secret;
        Object.assign(c, rest, { updated_at: "2026-04-01T10:00:00Z" });
        if (world.newer && "secret" in body)
          c.secret_rotated_at = "2026-04-01T10:00:00Z";
        return fulfill(200, present(world, c));
      }
      if (method === "DELETE") {
        const using = world.registries.registries.filter(
          (r) => r.upstream_credential_id === id,
        );
        if (using.length > 0)
          return fulfill(409, {
            error: {
              code: "conflict",
              message:
                "upstream credential is still referenced by registries; detach it from them first",
              details: using.map((r) => ({
                field: "registry_id",
                message: r.id,
              })),
            },
          });
        world.deletes.push(id);
        world.credentials = world.credentials.filter((x) => x.id !== id);
        return fulfill(204);
      }
      return fulfill(200, present(world, c));
    },
  );
}
