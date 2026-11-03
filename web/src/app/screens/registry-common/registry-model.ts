// Rules shared by Registry > Mirrors and Registry > Hosted: addressing, URLs, lifecycle and the validation the server
// repeats (internal/registries: slug.go, registries.go; internal/api/registries.go). The server stays the authority.
import { t } from "@lingui/core/macro";

import type {
  Registry,
  RegistryAddressing,
  UpstreamCredential,
} from "../../lib/types-registries";

export const NAME_MAX = 100; // maxRegistryDisplayNameLen
export const SLUG_MAX = 63; // a DNS label
export const URL_MAX = 2048; // maxRegistryUpstreamURLLen
export const RETENTION_MIN = 1;
export const RETENTION_MAX = 3650;
export const RETENTION_DEFAULT = 30;

export type FieldProblem =
  | "required"
  | "invalid"
  | "too-long"
  | "hyphen-edge"
  | "reserved"
  | "punycode"
  | "hyphen-pair"
  | "range"
  | null;

/** Platform labels a hostname-addressed slug may not take (registries.reservedLabels). */
export const RESERVED_LABELS: ReadonlySet<string> = new Set([
  "www", "api", "admin", "console", "app", "auth", "login", "sso", "static", "assets", "cdn", "docs", "status",
  "support", "help", "mail", "smtp", "ftp", "ns", "ns1", "ns2", "dashboard", "billing", "metrics", "grafana",
  "registry", "registries", "kurra", "localhost", "git", "ci", "internal", "root", "test",
]); // prettier-ignore

/** How the server addresses a registry of this ecosystem (registries.AddressingFor). */
export function addressingFor(
  ecosystem: string,
  settings?: Record<string, unknown>,
): RegistryAddressing {
  if (ecosystem === "docker" || ecosystem === "terraform") return "hostname";
  if (ecosystem === "helm" && settings?.oci === true) return "hostname";
  return "path";
}

export function validateDisplayName(v: string): FieldProblem {
  const t = v.trim();
  if (!t) return "required";
  return t.length > NAME_MAX ? "too-long" : null;
}

/** A slug: a lowercase DNS label; a hostname-addressed one also avoids xn--, "--" at 3-4 and platform labels. */
export function validateSlug(
  v: string,
  addressing: RegistryAddressing,
): FieldProblem {
  if (!v) return "required";
  if (v.length > SLUG_MAX) return "too-long";
  if (!/^[a-z0-9-]+$/.test(v)) return "invalid";
  if (v.startsWith("-") || v.endsWith("-")) return "hyphen-edge";
  if (addressing === "hostname") {
    if (v.startsWith("xn--")) return "punycode";
    if (v.length >= 4 && v.slice(2, 4) === "--") return "hyphen-pair";
    if (RESERVED_LABELS.has(v)) return "reserved";
  }
  return null;
}

/** An absolute http(s) URL with a host and no embedded credentials. The private-network check is the server's. */
export function validateUpstreamUrl(v: string): FieldProblem {
  const t = v.trim();
  if (!t) return "required";
  if (t.length > URL_MAX) return "too-long";
  try {
    const u = new URL(t);
    const ok =
      (u.protocol === "http:" || u.protocol === "https:") &&
      u.hostname !== "" &&
      u.username === "" &&
      u.password === "";
    return ok ? null : "invalid";
  } catch {
    return "invalid";
  }
}

/** A whole number from 1 to 3650. An empty value is "not set" (the default applies) and is valid. */
export function validateRetention(v: string): FieldProblem {
  const t = v.trim();
  if (!t) return null;
  if (!/^\d+$/.test(t)) return "invalid";
  const n = Number(t);
  return n < RETENTION_MIN || n > RETENTION_MAX ? "range" : null;
}

/**
 * The URL clients use. Path-addressed: the public base URL plus /<ecosystem>/<slug>/. Hostname-addressed: its own host, on https
 * unless the base URL is plain http (a dev setup), as the server does (registries.HostnameScheme).
 */
export function clientUrl(registry: Registry, origin: string): string {
  if (registry.addressing === "hostname") {
    const scheme = origin.startsWith("http://") ? "http" : "https";
    return `${scheme}://${registry.hostname ?? registry.slug}`;
  }
  return `${origin}/${registry.ecosystem}/${registry.slug}/`;
}

/** The URL without scheme and trailing slash, for a table cell. */
export const shortUrl = (url: string) =>
  url.replace(/^https?:\/\//, "").replace(/\/$/, "");

const DAY = 24 * 60 * 60 * 1000;

/** When a removed registry stops being restorable: removal plus its retention (UTC days, like the server). */
export function retentionEnd(registry: Registry): Date | undefined {
  if (registry.state !== "removed" || !registry.deleted_at) return undefined;
  const removed = new Date(registry.deleted_at);
  if (Number.isNaN(removed.getTime())) return undefined;
  const end = new Date(removed);
  end.setUTCDate(end.getUTCDate() + registry.retention_days);
  return end;
}

/** Removed and still inside its retention window: Restore will work. */
export function isRestorable(registry: Registry, now: Date): boolean {
  const end = retentionEnd(registry);
  return end !== undefined && end.getTime() > now.getTime();
}

/** Whole days left to restore a removed registry (0 once the window ended). */
export function daysToRestore(registry: Registry, now: Date): number {
  const end = retentionEnd(registry);
  if (!end) return 0;
  return Math.max(0, Math.ceil((end.getTime() - now.getTime()) / DAY));
}

/** A registry whose content can still be hard-deleted: removed, or purged with the content delete unfinished. */
export const isPurgeable = (registry: Registry) =>
  registry.state === "removed" ||
  (registry.state === "purged" && !registry.content_deleted_at);

/** Where a registry's status sorts: serving, serving with a warning, removed and restorable, removed for good, purged. */
export function statusRank(registry: Registry, now: Date): number {
  if (registry.state === "purged") return 4;
  if (registry.state === "removed") return isRestorable(registry, now) ? 2 : 3;
  return registry.warnings?.length ? 1 : 0;
}

export const isDefaultMirror = (registry: Registry) => !!registry.seed_key;

/** The type of an upstream credential, resolved when called so it follows the active locale. */
export function schemeLabel(scheme: string): string {
  switch (scheme) {
    case "basic":
      return t({
        id: "registry-common.credential-type-basic",
        message: "Basic",
        comment:
          "Type of an upstream credential: HTTP Basic authentication with a username and secret.",
      });
    case "bearer":
      return t({
        id: "registry-common.credential-type-bearer",
        message: "Bearer",
        comment:
          "Type of an upstream credential: a bearer token sent in the Authorization header.",
      });
    default:
      return t({
        id: "registry-common.credential-type-raw",
        message: "Raw",
        comment:
          "Type of an upstream credential: a value sent as the whole Authorization header.",
      });
  }
}

/** "ci-bot (Basic, ci)": the upstream credential's name and how it authenticates. Never a secret. */
export function credentialLabel(
  c: Pick<UpstreamCredential, "name" | "scheme" | "username">,
): string {
  const scheme = schemeLabel(c.scheme);
  return c.username
    ? t({
        id: "registry-common.credential-label-user",
        message: `${{ name: c.name }} (${{ scheme }}, ${{ username: c.username }})`,
        comment:
          "Name of an upstream credential in a list. Placeholders: the credential name, its type (Basic, Bearer or Raw) and the username it uses.",
      })
    : t({
        id: "registry-common.credential-label",
        message: `${{ name: c.name }} (${{ scheme }})`,
        comment:
          "Name of an upstream credential in a list. Placeholders: the credential name and its type (Basic, Bearer or Raw).",
      });
}

export function credentialsById(
  credentials: readonly UpstreamCredential[] | undefined,
): Map<string, UpstreamCredential> {
  return new Map((credentials ?? []).map((c) => [c.id, c]));
}

/** An unfinished purge: the content delete has not completed. */
export const purgePending = (registry: Registry) =>
  registry.state === "purged" && !registry.content_deleted_at;

/** The permission keys the pages gate on (internal/rbac). */
export const PERM = {
  read: "registries:read",
  admin: "registries:admin",
  hardDelete: "registries:hard_delete",
  credentials: "credentials:read",
  access: "upstream_access:write",
} as const;

/** A per-tenant registry limit (mirrors or hosted) as the header chip and the Create and Restore actions need it. */
export interface RegistryQuota {
  used: number;
  max: number;
  full: boolean;
}

/** Null when the count is unknown or the limit is zero or missing (unlimited or unknown): nothing is shown or blocked. */
export function registryQuota(
  used: number | undefined,
  max: number | undefined,
): RegistryQuota | null {
  if (used === undefined || max === undefined || max <= 0) return null;
  return { used, max, full: used >= max };
}

/** Whether `error` text is the server's private-network refusal for upstream_url. */
export const isPrivateNetworkRefusal = (message: string) =>
  /public, resolvable host|private address/i.test(message);

/** The settings of a registry as [key, value] strings for a drawer (only the ones set; the delivery mode has its own fact). */
export function settingEntries(r: Registry): [string, string][] {
  return Object.entries(r.settings ?? {})
    .filter(
      ([k, v]) =>
        k !== "delivery_mode" && v !== undefined && v !== null && v !== "",
    )
    .map(([k, v]) => [k, Array.isArray(v) ? v.join(", ") : String(v)]);
}
