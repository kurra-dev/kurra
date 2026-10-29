// Fixtures for the Mirrors and Hosted pages: the unified registries API (list by kind and state, create, patch, remove, restore,
// purge), the credentials list, the mirror allowlist, reservations, the ever-hosted record and the bucket. State changes are
// applied to the world as the server would. Layered on the shell fixture.
import type { Page } from "@playwright/test";

import { adminPermissions, mockApi as mockShell, me } from "./shell";

const at = "2026-03-01T10:00:00Z";

const base = [...adminPermissions, "registries:read", "credentials:read"];

export const adminMe = {
  ...me,
  permissions: [
    ...base,
    "registries:admin",
    "registries:hard_delete",
    "upstream_access:write",
    "bucket:read",
    "bucket:write",
    "bucket:test",
    "settings:read",
  ],
};

/** Can read everything, change nothing. */
export const readOnlyMe = {
  ...me,
  role: "auditor",
  permissions: [...base, "bucket:read", "settings:read"],
};

export const noAccessMe = {
  ...me,
  role: "publisher",
  permissions: adminPermissions.filter((p) => !p.startsWith("registries:")),
};

export interface Registry {
  id: string;
  tenant_id: string;
  ecosystem: string;
  kind: "mirror" | "hosted";
  addressing: "path" | "hostname";
  slug: string;
  display_name: string;
  hostname?: string;
  settings: Record<string, unknown>;
  upstream_url?: string;
  upstream_credential_id?: string;
  retention_days: number;
  seed_key?: string;
  strict_mode?: boolean;
  state: "active" | "removed" | "purged";
  created_at: string;
  updated_at: string;
  deleted_at?: string;
  warnings?: string[];
  delivery?: {
    mode: "proxy" | "redirect";
    source: "registry" | "tenant" | "default";
    effective: "proxy" | "redirect";
    reason?: string;
  };
  delivery_capability?: Capability;
  [key: string]: unknown;
}

export interface Capability {
  redirect: boolean;
  proxy_only_reason?: string;
  warnings?: string[];
}

/** The reason the server gives for a registry that can only proxy (apk, and the classic Helm repository). */
export const PROXY_ONLY_REASON =
  "apk-tools sends its credentials again to the redirect target, which object storage rejects, so apk registries always stream through kurra.";

/** The delivery capability of an ecosystem, as the server's table has it (only the cases the specs use). */
export const capabilityFor = (ecosystem: string, oci = false): Capability => {
  if (ecosystem === "apk" || (ecosystem === "helm" && !oci))
    return { redirect: false, proxy_only_reason: PROXY_ONLY_REASON };
  if (ecosystem === "nuget")
    return {
      redirect: true,
      warnings: [
        "kurra gives clients no checksum to verify these files against, so their integrity rests on trusting the bucket.",
      ],
    };
  return { redirect: true };
};

const deliveryOf = (settings: Record<string, unknown>) => {
  const own = settings.delivery_mode;
  const mode = own === "redirect" ? "redirect" : "proxy";
  return {
    mode,
    source: own === undefined ? "default" : "registry",
    effective: mode,
  } as const;
};

export const reg = (
  over: Partial<Registry> & { id: string; slug: string },
): Registry => {
  const ecosystem = over.ecosystem ?? "npm";
  const hostname =
    ecosystem === "docker" || ecosystem === "terraform"
      ? `${over.slug}.registry.acme.test`
      : undefined;
  return {
    delivery: deliveryOf(over.settings ?? {}),
    delivery_capability: capabilityFor(ecosystem, over.settings?.oci === true),
    tenant_id: "t1",
    ecosystem,
    kind: "mirror",
    addressing: hostname ? "hostname" : "path",
    display_name: over.slug,
    ...(hostname ? { hostname } : {}),
    settings: {},
    retention_days: 30,
    state: "active",
    created_at: at,
    updated_at: at,
    ...over,
  };
};

const daysAgo = (n: number) =>
  new Date(Date.now() - n * 86_400_000).toISOString();

export const initialRegistries = (): Registry[] => [
  reg({
    id: "npmjs",
    slug: "npmjs",
    display_name: "npm",
    upstream_url: "https://registry.npmjs.org",
    seed_key: "npmjs",
  }),
  reg({
    id: "hub",
    ecosystem: "docker",
    slug: "hub",
    display_name: "Docker Hub",
    upstream_url: "https://registry-1.docker.io",
    upstream_credential_id: "cr1",
  }),
  reg({
    id: "deb",
    ecosystem: "apt",
    slug: "debian",
    display_name: "Debian",
    upstream_url: "https://deb.debian.org/debian",
  }),
  reg({
    id: "old",
    ecosystem: "pypi",
    slug: "old-index",
    display_name: "Old index",
    upstream_url: "https://pypi.example.com",
    state: "removed",
    deleted_at: daysAgo(2),
  }),
  reg({
    id: "h-npm",
    kind: "hosted",
    slug: "internal",
    display_name: "Internal npm",
    strict_mode: true,
  }),
  reg({
    id: "h-apt",
    kind: "hosted",
    ecosystem: "apt",
    slug: "corp",
    display_name: "Corp apt",
    strict_mode: false,
    retention_days: 90,
  }),
  reg({
    id: "h-old",
    kind: "hosted",
    ecosystem: "pypi",
    slug: "old-wheels",
    display_name: "Old wheels",
    strict_mode: true,
    state: "removed",
    deleted_at: daysAgo(3),
  }),
];

const credentials = [
  {
    id: "cr1",
    tenant_id: "t1",
    name: "hub-login",
    scheme: "basic",
    username: "ci-bot",
    allowed_upstreams: ["https://registry.example.com"],
    created_at: at,
    updated_at: at,
  },
  {
    id: "cr2",
    tenant_id: "t1",
    name: "ghcr-token",
    scheme: "bearer",
    allowed_upstreams: ["https://registry.example.com"],
    created_at: at,
    updated_at: at,
  },
];

export interface EverHosted {
  tenant_id: string;
  ecosystem: string;
  name: string;
  first_published_at: string;
  first_registry_id: string;
}

export interface RegistriesWorld {
  registries: Registry[];
  allowlist: { cidr: string; upstream_id: string }[];
  reservations: Record<string, unknown>[];
  /** Every registry's signing keys; each names its registry in `registry_id`. */
  signingKeys: Record<string, unknown>[];
  everHosted: EverHosted[];
  posts: { path: string; body: unknown }[];
  patches: { path: string; body: unknown }[];
  /** "METHOD path" of every delete, restore and purge. */
  actions: string[];
  /** Answer the next POST to the registries list with this error instead of creating. */
  postError?: {
    status: number;
    code: string;
    message: string;
    details?: { field: string; message: string }[];
  };
  /** Answer every registries list with this status (e.g. 403, 500). */
  listStatus?: number;
  /** The release of an ever-hosted name needs `confirm=true`. */
  releaseNeedsConfirm?: boolean;
  /** The tenant's bucket; null answers 404 `bucket_not_configured`. */
  bucket?: string | null;
  /** More of the bucket answer: `can_presign` (default true), `has_content` and so on. */
  bucketInfo?: Record<string, unknown>;
  /** The tenant's effective settings (the delivery mode registries inherit). */
  tenantSettings?: Record<string, unknown>;
}

/** GET /api/v1/delivery-capabilities: every ecosystem once per kind, Helm twice (classic by path, OCI by host). */
export const capabilityTable = () => {
  const rows: unknown[] = [];
  for (const kind of ["mirror", "hosted"])
    for (const ecosystem of [
      "npm", "pypi", "maven", "nuget", "go", "cargo", "rubygems", "composer", "terraform", "apt", "rpm", "apk", "docker",
    ]) // prettier-ignore
      rows.push({
        ecosystem,
        kind,
        addressing:
          ecosystem === "docker" || ecosystem === "terraform"
            ? "hostname"
            : "path",
        capability: capabilityFor(ecosystem),
      });
  for (const kind of ["mirror", "hosted"]) {
    rows.push({
      ecosystem: "helm",
      kind,
      addressing: "path",
      capability: capabilityFor("helm"),
    });
    rows.push({
      ecosystem: "helm",
      kind,
      addressing: "hostname",
      capability: capabilityFor("helm", true),
    });
  }
  return rows;
};

/** The server's 422 for redirect on a registry that can only proxy, or undefined when the body is acceptable. */
const deliveryRefusal = (
  ecosystem: string,
  settings: Record<string, unknown> | undefined,
  current: Record<string, unknown> = {},
) => {
  if (settings?.delivery_mode !== "redirect") return undefined;
  const capability = capabilityFor(
    ecosystem,
    settings.oci === true || current.oci === true,
  );
  if (capability.redirect) return undefined;
  return {
    error: {
      code: "validation_error",
      message: "settings are invalid",
      details: [
        {
          field: "settings.delivery_mode",
          message: `can't be redirect: ${capability.proxy_only_reason}`,
        },
      ],
    },
  };
};

/** The open Add or Edit form: a dialog of five or fewer controls, a page of six or more (the page form is the only one). */
export const formOf = (page: Page, name: string) =>
  page
    .locator('form[data-variant="page"]')
    .or(page.getByRole("dialog", { name }));

export const newWorld = (
  init: Partial<RegistriesWorld> = {},
): RegistriesWorld => ({
  registries: initialRegistries(),
  allowlist: [{ cidr: "10.0.0.0/8", upstream_id: "deb" }],
  reservations: [],
  signingKeys: [],
  everHosted: [
    {
      tenant_id: "t1",
      ecosystem: "npm",
      name: "@acme/ui",
      first_published_at: "2026-02-01T09:00:00Z",
      first_registry_id: "h-npm",
    },
    {
      tenant_id: "t1",
      ecosystem: "pypi",
      name: "acme-tools",
      first_published_at: "2026-02-05T09:00:00Z",
      first_registry_id: "h-old",
    },
  ],
  posts: [],
  patches: [],
  actions: [],
  ...init,
});

export async function mockRegistries(
  page: Page,
  world: RegistriesWorld,
  options: { me?: unknown; entitlements?: unknown } = {},
) {
  await mockShell(page, {
    me: options.me ?? adminMe,
    ...(options.entitlements ? { entitlements: options.entitlements } : {}),
  });
  await page.route(
    (url) =>
      /^\/api\/v1\/tenants\/t1\/(upstream-credentials|bucket|settings|signing-keys)$/.test(
        url.pathname,
      ) || url.pathname === "/api/v1/delivery-capabilities",
    (route) => {
      const path = new URL(route.request().url()).pathname;
      if (path.endsWith("/signing-keys")) {
        // The tenant-wide list: one entry per key, with every active registry it is on.
        const grouped = new Map<string, Record<string, unknown>>();
        for (const k of world.signingKeys) {
          const r = world.registries.find((x) => x.id === k.registry_id);
          if (!r || r.state !== "active") continue;
          const id = `${k.key_type}/${k.fingerprint}`;
          const entry = grouped.get(id) ?? {
            fingerprint: k.fingerprint,
            key_id: k.key_id,
            key_type: k.key_type,
            algorithm: k.algorithm,
            bits: k.bits,
            expires_at_key: k.expires_at_key,
            registries: [],
          };
          (entry.registries as unknown[]).push({
            registry_id: r.id,
            kind: r.kind,
            ecosystem: r.ecosystem,
            slug: r.slug,
            display_name: r.display_name,
            key_id: k.id,
            label: k.label,
            added_at: k.added_at,
            revoked_at: k.revoked_at,
          });
          grouped.set(id, entry);
        }
        return route.fulfill({ json: { data: [...grouped.values()] } });
      }
      if (path.endsWith("/bucket"))
        return world.bucket === null
          ? route.fulfill({
              status: 404,
              json: {
                error: {
                  code: "bucket_not_configured",
                  message: "no storage configured",
                },
              },
            })
          : route.fulfill({
              json: {
                tenant_id: "t1",
                bucket: world.bucket ?? "acme-kurra",
                region: "us-east-1",
                auth_mode: "static",
                created_at: at,
                can_presign: true,
                has_content: false,
                ...world.bucketInfo,
              },
            });
      if (path.endsWith("/settings"))
        return route.fulfill({ json: world.tenantSettings ?? {} });
      if (path.endsWith("/delivery-capabilities"))
        return route.fulfill({ json: { data: capabilityTable() } });
      return route.fulfill({
        json: { data: credentials, meta: { has_more: false } },
      });
    },
  );
  await page.route(
    (url) => url.pathname.startsWith("/api/v1/tenants/t1/ever-hosted"),
    (route) => {
      const url = new URL(route.request().url());
      if (route.request().method() === "DELETE") {
        const name = url.searchParams.get("name");
        const ecosystem = url.searchParams.get("ecosystem");
        if (
          world.releaseNeedsConfirm &&
          url.searchParams.get("confirm") !== "true"
        )
          return route.fulfill({
            status: 409,
            json: {
              error: {
                code: "conflict",
                message: "versions may still be hosted",
                details: [
                  {
                    field: "confirm",
                    message: "required while versions may remain",
                  },
                ],
              },
            },
          });
        world.actions.push(
          `DELETE ever-hosted ${ecosystem}:${name}${url.searchParams.get("confirm") ? " confirm" : ""}`,
        );
        world.everHosted = world.everHosted.filter(
          (n) => !(n.name === name && n.ecosystem === ecosystem),
        );
        return route.fulfill({ status: 204 });
      }
      return route.fulfill({
        json: { data: world.everHosted, meta: { has_more: false } },
      });
    },
  );
  await page.route(
    (url) => url.pathname.startsWith("/api/v1/tenants/t1/registries"),
    async (route) => {
      const req = route.request();
      const url = new URL(req.url());
      const path = url.pathname;
      const method = req.method();
      const tail = path.replace("/api/v1/tenants/t1/registries", "");
      const fulfill = (status: number, json?: unknown) =>
        route.fulfill(json === undefined ? { status } : { status, json });

      if (tail === "") {
        if (method === "POST") {
          const body = req.postDataJSON() as Record<string, unknown>;
          world.posts.push({ path, body });
          if (world.postError) {
            const { status, ...error } = world.postError;
            return fulfill(status, { error });
          }
          const refused = deliveryRefusal(
            String(body.ecosystem),
            body.settings as Record<string, unknown> | undefined,
          );
          if (refused) return fulfill(422, refused);
          const created = reg({
            id: "new-1",
            slug: String(body.slug),
            ecosystem: String(body.ecosystem),
            kind: body.kind as "mirror" | "hosted",
            display_name: String(body.display_name || body.slug),
            settings: (body.settings as Record<string, unknown>) ?? {},
            retention_days: Number(body.retention_days ?? 30),
            ...(body.upstream_url
              ? { upstream_url: String(body.upstream_url) }
              : {}),
            ...(body.kind === "hosted" ? { strict_mode: true } : {}),
          });
          world.registries.push(created);
          return fulfill(201, created);
        }
        if (world.listStatus)
          return fulfill(world.listStatus, {
            error: { code: "forbidden", message: "no" },
          });
        const kind = url.searchParams.get("kind");
        const state = url.searchParams.get("state") ?? "active";
        return fulfill(200, {
          data: world.registries.filter(
            (r) => (!kind || r.kind === kind) && r.state === state,
          ),
          meta: { has_more: false },
        });
      }

      const allow = tail.match(/^\/([^/]+)\/access\/allowlist$/);
      if (allow) {
        if (method === "POST") {
          const { cidr } = req.postDataJSON() as { cidr: string };
          world.posts.push({ path, body: { cidr } });
          const entry = { cidr, upstream_id: allow[1]! };
          world.allowlist.push(entry);
          return fulfill(201, entry);
        }
        if (method === "DELETE") {
          const cidr = url.searchParams.get("cidr");
          world.actions.push(`DELETE allowlist ${cidr}`);
          world.allowlist = world.allowlist.filter((e) => e.cidr !== cidr);
          return fulfill(204);
        }
        return fulfill(200, { data: world.allowlist });
      }

      const res = tail.match(/^\/([^/]+)\/reservations(?:\/([^/]+))?$/);
      if (res) {
        if (method === "POST") {
          const body = req.postDataJSON() as { pattern: string };
          world.posts.push({ path, body });
          const r = {
            id: `r${world.reservations.length + 1}`,
            tenant_id: "t1",
            registry_id: res[1],
            ecosystem: "npm",
            pattern: body.pattern,
            normalized_pattern: body.pattern,
            created_at: at,
            created_by: "u1",
          };
          world.reservations.push(r);
          return fulfill(201, { ...r, warnings: [] });
        }
        if (method === "DELETE") {
          world.reservations = world.reservations.filter(
            (r) => r.id !== res[2],
          );
          return fulfill(204);
        }
        return fulfill(200, { data: world.reservations, strict_mode: true });
      }

      const keys = tail.match(/^\/([^/]+)\/signing-keys(?:\/([^/]+)\/revoke)?$/);
      if (keys) {
        if (keys[2] && method === "POST") {
          const k = world.signingKeys.find((x) => x.id === keys[2]);
          if (!k)
            return fulfill(404, { error: { code: "not_found", message: "no" } });
          k.revoked_at = at;
          world.actions.push(`POST revoke ${keys[2]}`);
          return fulfill(200, k);
        }
        if (method === "POST") {
          const body = req.postDataJSON() as {
            key_type?: string;
            label?: string;
            public_key: string;
          };
          world.posts.push({ path, body });
          const n = world.signingKeys.length + 1;
          const k = {
            id: `k${n}`,
            tenant_id: "t1",
            registry_id: keys[1],
            key_type: body.key_type ?? "openpgp",
            label: body.label ?? "",
            public_key: body.public_key,
            fingerprint: String(n).repeat(40),
            key_id: String(n).repeat(16),
            algorithm: "RSA",
            bits: 4096,
            created_at_key: at,
            expires_at_key: null,
            added_by: "u1",
            added_at: at,
            revoked_at: null,
          };
          world.signingKeys.push(k);
          return fulfill(201, { data: [k] });
        }
        return fulfill(200, {
          data: world.signingKeys.filter((k) => k.registry_id === keys[1]),
        });
      }

      const life = tail.match(/^\/([^/]+)\/(restore|purge)$/);
      if (life && method === "POST") {
        const r = world.registries.find((x) => x.id === life[1]);
        if (!r)
          return fulfill(404, { error: { code: "not_found", message: "no" } });
        world.actions.push(`POST ${life[2]} ${life[1]}`);
        if (life[2] === "restore") {
          r.state = "active";
          delete r.deleted_at;
        } else r.state = "purged";
        return fulfill(200, r);
      }

      const one = tail.match(/^\/([^/]+)$/);
      if (one) {
        const r = world.registries.find((x) => x.id === one[1]);
        if (!r)
          return fulfill(404, { error: { code: "not_found", message: "no" } });
        if (method === "PATCH") {
          const body = req.postDataJSON() as Record<string, unknown>;
          world.patches.push({ path, body });
          const refused = deliveryRefusal(
            r.ecosystem,
            body.settings as Record<string, unknown> | undefined,
            r.settings,
          );
          if (refused) return fulfill(422, refused);
          Object.assign(r, body);
          if (body.settings)
            r.delivery = deliveryOf(body.settings as Record<string, unknown>);
          return fulfill(200, r);
        }
        if (method === "DELETE") {
          world.actions.push(`DELETE registry ${one[1]}`);
          r.state = "removed";
          r.deleted_at = new Date().toISOString();
          return fulfill(204);
        }
        return fulfill(200, r);
      }
      return fulfill(404, { error: { code: "not_found", message: "no" } });
    },
  );
}
