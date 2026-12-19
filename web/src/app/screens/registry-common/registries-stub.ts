// A mocked registries API for the Mirrors and Hosted page tests: the unified list, create, patch, remove, restore and purge, the
// credentials list, the mirror allowlist, reservations, the ever-hosted record and the bucket. State changes are applied to the
// world, as the server would, so a test can follow a flow through a refetch.
/* eslint-disable lingui/no-unlocalized-strings -- a test stub: its strings are schema names and fixture data, never shown */
import { vi } from "vitest";

import { expectMatchesSpec } from "@/test/contract";

import type {
  AllowlistEntry,
  DeliveryCapability,
  DeliveryCapabilityEntry,
  Discovery,
  EverHostedName,
  Registry,
  Reservation,
  SigningKey,
  TenantSigningKey,
  UpstreamCredential,
} from "../../lib/types-registries";
import type { TenantBucket } from "../../lib/types-storage";

export const AT = "2026-03-01T10:00:00Z";

type ComputedCredentialFields = Pick<
  UpstreamCredential,
  "secret_rotated_at" | "registries" | "used_by_count" | "allowed_upstreams"
>;

/** The binding a stub credential has unless its fixture names one. */
export const STUB_ALLOWED_UPSTREAM = "https://registry.example.com";

/** A credential as the stub stores it: without the fields the server computes, which the stub fills in on every answer. */
export type StubCredential = Omit<
  UpstreamCredential,
  keyof ComputedCredentialFields
> &
  Partial<ComputedCredentialFields>;

export const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

export const failure = (
  status: number,
  code: string,
  message: string,
  details?: { field: string; message: string }[],
) => json({ error: { code, message, details } }, status);

/** The proxy-only registries: apk, and the classic (path-addressed) Helm repository. */
const PROXY_ONLY_REASON =
  "clients of this registry can't follow a redirect to storage";
const isProxyOnly = (ecosystem: string, oci: boolean) =>
  ecosystem === "apk" || (ecosystem === "helm" && !oci);

/** What the server's capability table says for one ecosystem, kind and addressing. */
export function capabilityFor(
  ecosystem: string,
  oci: boolean,
): DeliveryCapability {
  return isProxyOnly(ecosystem, oci)
    ? { redirect: false, proxy_only_reason: PROXY_ONLY_REASON }
    : {
        redirect: true,
        redirectable_routes: ["large files"],
        always_proxied: ["metadata"],
        ...(ecosystem === "docker"
          ? {
              // eslint-disable-next-line lingui/no-unlocalized-strings -- fake server response in a test double
              warnings: ["Clients must reach the storage endpoint for layers."],
            }
          : {}),
      };
}

/** GET /api/v1/delivery-capabilities as the server answers it: Helm twice, every other ecosystem once per kind. */
export function capabilityTable(): DeliveryCapabilityEntry[] {
  const rows: DeliveryCapabilityEntry[] = [];
  for (const kind of ["mirror", "hosted"] as const)
    for (const ecosystem of [
      "npm",
      "pypi",
      "maven",
      "nuget",
      "go",
      "cargo",
      "rubygems",
      "composer",
      "terraform",
      "apt",
      "rpm",
      "apk",
      "docker",
    ])
      // prettier-ignore
      rows.push({
        ecosystem,
        kind,
        addressing:
          ecosystem === "docker" || ecosystem === "terraform"
            ? "hostname"
            : "path",
        capability: capabilityFor(ecosystem, false),
      });
  for (const kind of ["mirror", "hosted"] as const) {
    rows.push({
      ecosystem: "helm",
      kind,
      addressing: "path",
      capability: capabilityFor("helm", false),
    });
    rows.push({
      ecosystem: "helm",
      kind,
      addressing: "hostname",
      capability: capabilityFor("helm", true),
    });
  }
  // Homebrew is mirror-only.
  rows.push({
    ecosystem: "homebrew",
    kind: "mirror",
    addressing: "path",
    capability: {
      redirect: true,
      redirectable_routes: ["bottles (blobs/<digest>)"],
      always_proxied: ["bottle indexes (manifests/<tag>)"],
    },
  });
  return rows;
}

/** A registry as the server returns it; override what a test cares about. */
export function reg(over: Partial<Registry> & { id: string }): Registry {
  const ecosystem = over.ecosystem ?? "npm";
  const slug = over.slug ?? over.id;
  const hostname =
    ecosystem === "docker" || ecosystem === "terraform"
      ? `${slug}.registry.test`
      : undefined;
  const settings = over.settings ?? {};
  const own = settings.delivery_mode;
  const mode = own === "redirect" ? "redirect" : "proxy";
  return {
    tenant_id: "t1",
    ecosystem,
    kind: "mirror",
    addressing: hostname ? "hostname" : "path",
    slug,
    display_name: slug,
    ...(hostname
      ? {
          hostname,
          hostnames: [
            { hostname, kind: "platform", primary: true, created_at: AT },
          ],
        }
      : {}),
    settings: {},
    retention_days: 30,
    state: "active",
    created_at: AT,
    updated_at: AT,
    delivery: {
      mode,
      source: own === undefined ? "default" : "registry",
      effective: mode,
    },
    delivery_capability: capabilityFor(ecosystem, settings.oci === true),
    ...over,
  };
}

export interface RegistryWorld {
  registries: Registry[];
  credentials?: StubCredential[];
  /** Plan fields to override; `max_mirrors` and `max_hosted_registries` are 0 (unlimited) unless set. */
  entitlements?: Record<string, boolean | number>;
  /** Answer the list of a state with this status instead of its rows. */
  listStatus?: Partial<Record<"active" | "removed" | "purged", number>>;
  credsStatus?: number;
  /** Serve the credential list in pages of this many (keyset on name), to prove paging. */
  credsPageSize?: number;
  /** The answer of a verify call (default: the upstream accepted it). */
  verifyAnswer?: (registryId: string) => Response;
  /** Answer the credential create, update or delete with this instead of applying it. */
  credPostError?: () => Response;
  credPatchError?: () => Response;
  credDeleteError?: () => Response;
  postError?: () => Response;
  patchError?: () => Response;
  /** Answer a change of the primary hostname with this instead of applying it. */
  hostnameError?: () => Response;
  removeStatus?: number;
  restoreError?: () => Response;
  purgeError?: () => Response;
  /** Answer the cache purge with this instead of `{ deleted_objects: 12 }`. */
  purgeCacheError?: () => Response;
  /** The bucket the tenant keeps hosted content in; `null` answers 404 `bucket_not_configured`. */
  bucket?: string | null;
  /** More of the bucket answer: `can_presign` (default true), `has_content`, the auth mode and so on. */
  bucketInfo?: Partial<TenantBucket>;
  /** GET .../settings: the tenant's effective settings. A status answers that instead. */
  tenantSettings?: Record<string, unknown>;
  settingsStatus?: number;
  /** GET /api/v1/delivery-capabilities; the default is the server's table. */
  capabilities?: DeliveryCapabilityEntry[];
  /** GET /api/v1/discovery; the default is `https://kurra.example.com` with the registry base domain `registry.example.com`. */
  discovery?: Discovery;
  /** The mirror allowlist: rows, or a status to answer instead (404 = not in this edition). */
  allowlist?: AllowlistEntry[];
  allowlistStatus?: number;
  reservations?: Reservation[];
  reservationsStrict?: boolean;
  reserveError?: () => Response;
  /** Every registry's signing keys; each names its registry in `registry_id`. */
  signingKeys?: SigningKey[];
  /** A status to answer the signing keys list with instead (403 = no registries:admin). */
  signingKeysStatus?: number;
  /** Answered to the next register call instead of adding a key. */
  addSigningKeyError?: () => Response;
  /** Advisory warnings the register call returns, as the server does for a first apk key. */
  addSigningKeyWarnings?: string[];
  everHosted?: EverHostedName[];
  everHostedStatus?: number;
  /** The release needs `confirm=true` until it is given. */
  releaseNeedsConfirm?: boolean;
  /** Serve each state's list in pages of one to prove every page is read. */
  paged?: boolean;
}

const idOf = (path: string, tail = "") => {
  const m = path.match(
    new RegExp(`^/api/v1/tenants/t1/registries/([^/]+)${tail}$`),
  );
  return m?.[1];
};

/** The server's refusal of redirect on a registry that can only proxy: a 422 on `settings.delivery_mode`. */
function deliveryRefusal(
  ecosystem: string,
  settings: Record<string, unknown> | undefined,
  current: Record<string, unknown> = {},
): Response | undefined {
  if (settings?.delivery_mode !== "redirect") return undefined;
  const capability = capabilityFor(
    ecosystem,
    settings.oci === true || current.oci === true,
  );
  if (capability.redirect) return undefined;
  return failure(422, "validation_error", "settings are invalid", [
    {
      field: "settings.delivery_mode",
      message: `can't be redirect: ${capability.proxy_only_reason}`,
    },
  ]);
}

export function stubRegistriesApi(world: RegistryWorld) {
  const find = (id: string | undefined) =>
    world.registries.find((r) => r.id === id);
  /** A credential as the server returns it: with its rotation time and the registries referencing it, in every state. */
  const present = (c: StubCredential): StubCredential => {
    const registries = world.registries
      .filter((r) => r.upstream_credential_id === c.id)
      .map((r) => ({ id: r.id, state: r.state }));
    const shown = {
      ...c,
      allowed_upstreams: c.allowed_upstreams ?? [STUB_ALLOWED_UPSTREAM],
      secret_rotated_at: c.secret_rotated_at ?? c.created_at,
      registries,
      used_by_count: registries.filter((r) => r.state === "active").length,
    };
    expectMatchesSpec("UpstreamCredential", shown);
    return shown;
  };
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const method = init?.method ?? "GET";
    const p = url.pathname;
    const body = () => JSON.parse(String(init?.body ?? "{}"));

    if (p === "/api/v1/organizations/o1/entitlements")
      return json({
        advanced_rbac: true,
        max_mirrors: 0,
        max_hosted_registries: 0,
        max_registry_hostnames: 0,
        ...world.entitlements,
      });
    if (p === "/api/v1/tenants/t1/counts") {
      const active = (kind: Registry["kind"]) =>
        world.registries.filter((r) => r.kind === kind && r.state === "active")
          .length;
      return json({ mirrors: active("mirror"), hosted: active("hosted") });
    }
    if (p === "/api/v1/tenants/t1/upstream-credentials") {
      if (method === "POST") {
        if (world.credPostError) return world.credPostError();
        const b = body();
        const created: StubCredential = {
          id: "cr-new",
          tenant_id: "t1",
          name: b.name,
          ...(b.description ? { description: b.description } : {}),
          scheme: b.scheme,
          ...(b.username ? { username: b.username } : {}),
          ...(b.allowed_upstreams
            ? { allowed_upstreams: b.allowed_upstreams }
            : {}),
          created_at: AT,
          updated_at: AT,
        };
        world.credentials = [...(world.credentials ?? []), created];
        return json(present(created), 201);
      }
      if (world.credsStatus)
        return failure(world.credsStatus, "forbidden", "no");
      // Filters, name order, keyset pages and the filtered total.
      const q = url.searchParams.get("q")?.toLowerCase();
      const schemes = url.searchParams
        .getAll("scheme")
        .flatMap((s) => s.split(","));
      const matching = [...(world.credentials ?? [])]
        .filter(
          (c) =>
            (!q ||
              c.name.toLowerCase().includes(q) ||
              (c.description ?? "").toLowerCase().includes(q)) &&
            (schemes.length === 0 || schemes.includes(c.scheme)),
        )
        .sort((a, b) => a.name.localeCompare(b.name));
      const cursor = url.searchParams.get("cursor");
      const after = cursor
        ? matching.filter((c) => c.name.localeCompare(cursor) > 0)
        : matching;
      const size = world.credsPageSize ?? Number(url.searchParams.get("limit"));
      const page = after.slice(0, size);
      const more = after.length > page.length;
      return json({
        data: page.map(present),
        meta: {
          has_more: more,
          ...(more ? { next_cursor: page.at(-1)!.name } : {}),
          total: matching.length,
        },
      });
    }
    const verifyId = p.match(
      /^\/api\/v1\/tenants\/t1\/upstream-credentials\/([^/]+)\/verify$/,
    )?.[1];
    if (verifyId && method === "POST") {
      const { registry_id } = body();
      return (
        world.verifyAnswer?.(registry_id) ??
        json({
          ok: true,
          status: 200,
          reachable: true,
          // eslint-disable-next-line lingui/no-unlocalized-strings -- fake server response in a test double
          message: "The upstream accepted the credential.",
          checked_at: "2026-04-02T10:00:00Z",
        })
      );
    }
    const credId = p.match(
      /^\/api\/v1\/tenants\/t1\/upstream-credentials\/([^/]+)$/,
    )?.[1];
    if (credId) {
      const c = (world.credentials ?? []).find((x) => x.id === credId);
      if (!c) return failure(404, "not_found", "upstream credential not found");
      if (method === "PATCH") {
        if (world.credPatchError) return world.credPatchError();
        const { secret, ...rest } = body();
        Object.assign(c, rest, { updated_at: "2026-04-01T10:00:00Z" });
        // Only a secret moves the rotation time; a rename does not.
        if (secret !== undefined) c.secret_rotated_at = "2026-04-01T10:00:00Z";
        return json(present(c));
      }
      if (method === "DELETE") {
        if (world.credDeleteError) return world.credDeleteError();
        const using = world.registries.filter(
          (r) => r.upstream_credential_id === credId,
        );
        if (using.length > 0)
          return failure(
            409,
            "conflict",
            "upstream credential is still referenced by registries; detach it from them first",
            using.map((r) => ({ field: "registry_id", message: r.id })),
          );
        world.credentials = (world.credentials ?? []).filter(
          (x) => x.id !== credId,
        );
        return new Response(null, { status: 204 });
      }
      return json(present(c));
    }
    if (p === "/api/v1/tenants/t1/bucket")
      return world.bucket === null
        ? failure(404, "bucket_not_configured", "no storage configured")
        : json({
            tenant_id: "t1",
            bucket: world.bucket ?? "kurra-data",
            region: "us-east-1",
            auth_mode: "static",
            created_at: AT,
            can_presign: true,
            has_content: false,
            ...world.bucketInfo,
          });
    if (p === "/api/v1/delivery-capabilities")
      return json({ data: world.capabilities ?? capabilityTable() });
    if (p === "/api/v1/discovery")
      return json(
        world.discovery ?? {
          base_url: "https://kurra.example.com",
          registry_base_domain: "registry.example.com",
          registry_hostname_verify: "cname",
          homebrew_metadata: true,
          registry_scheme: "https",
        },
      );
    if (p === "/api/v1/tenants/t1/registry-hostnames/challenge")
      return json({
        record_label: "_kurra-challenge",
        record_value: "kurra-verify=t1token",
      });
    if (p === "/api/v1/tenants/t1/settings")
      return world.settingsStatus
        ? failure(world.settingsStatus, "forbidden", "no")
        : json(world.tenantSettings ?? {});

    if (p === "/api/v1/tenants/t1/registries") {
      if (method === "POST") {
        if (world.postError) return world.postError();
        const b = body();
        const refused = deliveryRefusal(b.ecosystem, b.settings);
        if (refused) return refused;
        // The server derives the slug from a hostname given alone: its dots turned to hyphens.
        const slug: string = b.slug || String(b.hostname).replaceAll(".", "-");
        const created = reg({
          id: "new-1",
          ecosystem: b.ecosystem,
          kind: b.kind,
          slug,
          display_name: b.display_name || slug,
          settings: b.settings ?? {},
          retention_days: b.retention_days ?? 30,
          ...(b.upstream_url ? { upstream_url: b.upstream_url } : {}),
          ...(b.upstream_credential_id
            ? { upstream_credential_id: b.upstream_credential_id }
            : {}),
          ...(b.kind === "hosted"
            ? { strict_mode: b.strict_mode ?? true }
            : {}),
        });
        if (b.hostname && created.hostnames) {
          // The custom hostname becomes the primary; the platform one keeps serving.
          created.hostnames = [
            {
              hostname: b.hostname,
              kind: "custom",
              primary: true,
              created_at: AT,
            },
            { ...created.hostnames[0]!, primary: false },
          ];
          created.hostname = b.hostname;
        }
        world.registries.push(created);
        return json(created, 201);
      }
      const kind = url.searchParams.get("kind");
      const state = (url.searchParams.get("state") || "active") as
        "active" | "removed" | "purged";
      const status = world.listStatus?.[state];
      if (status) return failure(status, "forbidden", "no");
      const rows = world.registries.filter(
        (r) => (!kind || r.kind === kind) && r.state === state,
      );
      if (world.paged) {
        const cursor = url.searchParams.get("cursor");
        return cursor
          ? json({ data: rows.slice(1), meta: { has_more: false } })
          : json({
              data: rows.slice(0, 1),
              meta: { has_more: rows.length > 1, next_cursor: "c2" },
            });
      }
      // The stub must answer as the server does, so the screens are proved against the real shape.
      for (const row of rows) expectMatchesSpec("Registry", row);
      return json({ data: rows, meta: { has_more: false } });
    }

    const restoreId = idOf(p, "/restore");
    if (restoreId && method === "POST") {
      if (world.restoreError) return world.restoreError();
      const r = find(restoreId)!;
      r.state = "active";
      delete r.deleted_at;
      return json(r);
    }
    const purgeCacheId = idOf(p, "/cache/purge");
    if (purgeCacheId && method === "POST") {
      if (world.purgeCacheError) return world.purgeCacheError();
      return json({ deleted_objects: 12 });
    }
    const purgeId = idOf(p, "/purge");
    if (purgeId && method === "POST") {
      if (world.purgeError) return world.purgeError();
      const r = find(purgeId)!;
      r.state = "purged";
      return json(r);
    }

    const allowId = idOf(p, "/access/allowlist");
    if (allowId) {
      if (world.allowlistStatus)
        return failure(world.allowlistStatus, "not_found", "no");
      world.allowlist ??= [];
      if (method === "POST") {
        const { cidr } = body();
        if (!/^\d+\.\d+\.\d+\.\d+\/\d+$/.test(cidr))
          return failure(422, "validation_error", "cidr must be a valid CIDR", [
            { field: "cidr", message: "must be a valid CIDR" },
          ]);
        const entry = { cidr, upstream_id: allowId };
        world.allowlist.push(entry);
        return json(entry, 201);
      }
      if (method === "DELETE") {
        const cidr = url.searchParams.get("cidr");
        world.allowlist = world.allowlist.filter((e) => e.cidr !== cidr);
        return new Response(null, { status: 204 });
      }
      return json({ data: world.allowlist });
    }

    const resId = idOf(p, "/reservations");
    if (resId) {
      world.reservations ??= [];
      if (method === "POST") {
        if (world.reserveError) return world.reserveError();
        const b = body();
        const r: Reservation = {
          id: `r${world.reservations.length + 1}`,
          tenant_id: "t1",
          registry_id: resId,
          ecosystem: find(resId)?.ecosystem ?? "npm",
          pattern: b.pattern,
          normalized_pattern: b.pattern,
          created_at: AT,
          created_by: "u1",
          tenant_only: false,
        };
        world.reservations.push(r);
        return json({ ...r, warnings: [] }, 201);
      }
      return json({
        data: world.reservations,
        strict_mode: world.reservationsStrict ?? true,
      });
    }
    const resDel = p.match(
      /^\/api\/v1\/tenants\/t1\/registries\/[^/]+\/reservations\/([^/]+)$/,
    );
    if (resDel && method === "DELETE") {
      world.reservations = (world.reservations ?? []).filter(
        (r) => r.id !== resDel[1],
      );
      return new Response(null, { status: 204 });
    }

    // The tenant-wide list: the same fingerprint on several registries is one entry, as the server groups it.
    if (p === "/api/v1/tenants/t1/signing-keys" && method === "GET") {
      if (world.signingKeysStatus)
        return failure(
          world.signingKeysStatus,
          "forbidden",
          "insufficient permission",
        );
      const grouped = new Map<string, TenantSigningKey>();
      for (const k of world.signingKeys ?? []) {
        const registry = world.registries.find((r) => r.id === k.registry_id);
        if (!registry || registry.state !== "active") continue;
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
        entry.registries.push({
          registry_id: registry.id,
          kind: registry.kind,
          ecosystem: registry.ecosystem,
          slug: registry.slug,
          display_name: registry.display_name,
          key_id: k.id,
          label: k.label,
          added_at: k.added_at,
          revoked_at: k.revoked_at,
        });
        grouped.set(id, entry);
      }
      const data = [...grouped.values()];
      for (const entry of data) expectMatchesSpec("TenantSigningKey", entry);
      return json({ data });
    }

    const keysOf = idOf(p, "/signing-keys");
    if (keysOf) {
      world.signingKeys ??= [];
      if (world.signingKeysStatus)
        return failure(
          world.signingKeysStatus,
          "forbidden",
          "insufficient permission",
        );
      if (method === "POST") {
        if (world.addSigningKeyError) return world.addSigningKeyError();
        const b = body();
        const n = world.signingKeys.length + 1;
        const k: SigningKey = {
          id: `k${n}`,
          tenant_id: "t1",
          registry_id: keysOf,
          key_type: b.key_type ?? "openpgp",
          label: b.label ?? "",
          public_key: b.public_key,
          fingerprint: `${String(n).repeat(40)}`,
          key_id: `${String(n).repeat(16)}`,
          algorithm: b.key_type === "rsa" ? "RSA" : "EdDSA",
          bits: b.key_type === "rsa" ? 2048 : 256,
          created_at_key: AT,
          expires_at_key: null,
          added_by: "u1",
          added_at: AT,
          revoked_at: null,
        };
        expectMatchesSpec("RegistrySigningKey", k);
        world.signingKeys.push(k);
        return json(
          {
            data: [k],
            ...(world.addSigningKeyWarnings
              ? { warnings: world.addSigningKeyWarnings }
              : {}),
          },
          201,
        );
      }
      return json({
        data: world.signingKeys.filter((k) => k.registry_id === keysOf),
      });
    }
    const keyRevoke = p.match(
      /^\/api\/v1\/tenants\/t1\/registries\/([^/]+)\/signing-keys\/([^/]+)\/revoke$/,
    );
    if (keyRevoke && method === "POST") {
      const k = world.signingKeys?.find(
        (x) => x.id === keyRevoke[2] && x.registry_id === keyRevoke[1],
      );
      if (!k) return failure(404, "not_found", "not found");
      if (k.revoked_at)
        return failure(409, "conflict", "key is already revoked");
      k.revoked_at = AT;
      return json(k);
    }

    const released = p.match(
      /^\/api\/v1\/tenants\/t1\/registry-hostnames\/([^/]+)$/,
    )?.[1];
    if (released && method === "DELETE") {
      const host = decodeURIComponent(released);
      if (url.searchParams.get("confirm") !== host)
        return failure(422, "validation_error", "confirm the release", [
          { field: "confirm", message: "send confirm with the hostname" },
        ]);
      const owner = world.registries.find((r) =>
        r.hostnames?.some((h) => h.hostname === host),
      );
      const entry = owner?.hostnames?.find((h) => h.hostname === host);
      if (!owner || !entry)
        return failure(404, "not_found", "hostname not found");
      if (entry.primary || entry.kind === "platform")
        return failure(409, "conflict", "this hostname cannot be released", [
          { field: "hostname", message: "is the primary or platform hostname" },
        ]);
      owner.hostnames = owner.hostnames!.filter((h) => h.hostname !== host);
      return new Response(null, { status: 204 });
    }

    const rid = idOf(p);
    if (rid) {
      const r = find(rid);
      if (!r) return failure(404, "not_found", "registry not found");
      if (method === "PATCH") {
        if (world.patchError) return world.patchError();
        const patch = body();
        if (patch.hostname !== undefined) {
          // The server asks for the new hostname to be repeated, and answers with the registry's hosts.
          if (world.hostnameError) return world.hostnameError();
          if (patch.confirm_hostname_change !== patch.hostname)
            return failure(422, "validation_error", "confirm the change", [
              {
                field: "confirm_hostname_change",
                message: "changing the hostname needs confirmation",
              },
            ]);
          const hosts = r.hostnames ?? [];
          const known = hosts.some((h) => h.hostname === patch.hostname);
          r.hostnames = [
            ...(known
              ? hosts.map((h) => ({
                  ...h,
                  primary: h.hostname === patch.hostname,
                }))
              : [
                  ...hosts.map((h) => ({ ...h, primary: false })),
                  {
                    hostname: patch.hostname,
                    kind: "custom" as const,
                    primary: true,
                    created_at: AT,
                  },
                ]),
          ].sort((a, b) => Number(b.primary) - Number(a.primary));
          r.hostname = patch.hostname;
          return json(r);
        }
        const refused = deliveryRefusal(
          r.ecosystem,
          patch.settings,
          r.settings,
        );
        if (refused) return refused;
        Object.assign(r, patch);
        if (patch.settings) {
          const own = patch.settings.delivery_mode;
          const mode = own === "redirect" ? "redirect" : "proxy";
          r.delivery = {
            mode,
            source: own === undefined ? "default" : "registry",
            effective: mode,
          };
        }
        return json(r);
      }
      if (method === "DELETE") {
        if (world.removeStatus)
          return failure(world.removeStatus, "internal_error", "boom");
        r.state = "removed";
        r.deleted_at = new Date().toISOString();
        return new Response(null, { status: 204 });
      }
      return json(r);
    }

    if (p === "/api/v1/tenants/t1/ever-hosted") {
      if (world.everHostedStatus)
        return failure(world.everHostedStatus, "forbidden", "no");
      world.everHosted ??= [];
      if (method === "DELETE") {
        const name = url.searchParams.get("name");
        const ecosystem = url.searchParams.get("ecosystem");
        if (
          world.releaseNeedsConfirm &&
          url.searchParams.get("confirm") !== "true"
        )
          return failure(409, "conflict", "versions may still be hosted", [
            { field: "confirm", message: "required while versions may remain" },
          ]);
        world.everHosted = world.everHosted.filter(
          (n) => !(n.name === name && n.ecosystem === ecosystem),
        );
        return new Response(null, { status: 204 });
      }
      return json({ data: world.everHosted, meta: { has_more: false } });
    }
    return json({}, 404);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

/** The JSON bodies of the calls made with `method` to `path`. */
export const calls = (
  fn: ReturnType<typeof stubRegistriesApi>,
  method: string,
  path: string,
) =>
  fn.mock.calls
    .filter(
      ([url, init]) =>
        new URL(String(url), "http://x").pathname === path &&
        ((init as RequestInit | undefined)?.method ?? "GET") === method,
    )
    .map(([, init]) =>
      JSON.parse(String((init as RequestInit | undefined)?.body ?? "null")),
    );

/** The full URLs (path and query) of every call, for asserting a query string. */
export const urls = (fn: ReturnType<typeof stubRegistriesApi>) =>
  fn.mock.calls.map(([u]) => String(u));
