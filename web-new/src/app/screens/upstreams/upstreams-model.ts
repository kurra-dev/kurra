import { APP_BASE } from "../../lib/paths";
import { DEFAULT_BUILT_IN } from "./built-in-registries";
import { ecosystemName } from "../package-detail/ecosystem";
import { upstreamsMessages as t } from "./upstreams.messages";
import type {
  CredentialScheme,
  UpstreamHealth,
  UpstreamCredential,
  UpstreamEcosystem,
  UpstreamRow,
} from "../../lib/types-upstreams";
import {
  splitList,
  type SortDir,
  type SortKey,
  type UpstreamsSearch,
} from "./upstreams-state";

export { DEFAULT_BUILT_IN };

/** The ecosystems of the Add dialog, in the order it offers them. */
export const ADD_ORDER: readonly UpstreamEcosystem[] = [
  "docker",
  "helm",
  "apt",
  "composer",
  "rpm",
];

export const isUpstreamEcosystem = (
  v: string | undefined,
): v is UpstreamEcosystem =>
  v !== undefined && (ADD_ORDER as readonly string[]).includes(v);

export const usesHostname = (e: UpstreamEcosystem) =>
  e === "docker" || e === "helm";
export const hasKind = (e: UpstreamEcosystem) =>
  e === "composer" || e === "rpm";

export function matchesQuery(row: UpstreamRow, q: string | undefined): boolean {
  const needle = q?.trim().toLowerCase();
  if (!needle) return true;
  return [row.name, row.address, row.target, ecosystemName(row.ecosystem)].some(
    (v) => v.toLowerCase().includes(needle),
  );
}

export function applyFilters(
  rows: readonly UpstreamRow[],
  search: UpstreamsSearch,
): UpstreamRow[] {
  const eco = splitList(search.eco);
  return rows.filter(
    (r) =>
      (eco.length === 0 || eco.includes(r.ecosystem)) &&
      matchesQuery(r, search.q),
  );
}

export const appliedFilterCount = (s: UpstreamsSearch) =>
  splitList(s.eco).length + (s.q?.trim() ? 1 : 0);

export const effectiveSort = (s: UpstreamsSearch) => ({
  key: (s.sort ?? "name") as SortKey,
  direction: (s.dir ?? "asc") as SortDir,
});

const byText = (a: string, b: string) =>
  a.localeCompare(b, undefined, { sensitivity: "base" });

export function sortRows(
  rows: readonly UpstreamRow[],
  key: SortKey,
  direction: SortDir,
): UpstreamRow[] {
  const sign = direction === "asc" ? 1 : -1;
  const compare = (a: UpstreamRow, b: UpstreamRow) => {
    if (key === "created") return a.created_at.localeCompare(b.created_at);
    if (key === "ecosystem")
      return (
        byText(ecosystemName(a.ecosystem), ecosystemName(b.ecosystem)) ||
        byText(a.name, b.name)
      );
    return byText(a.name, b.name) || byText(a.address, b.address);
  };
  return [...rows].sort(
    (a, b) => sign * compare(a, b) || a.id.localeCompare(b.id),
  );
}

/** The credential configured for an upstream (it is linked by the upstream's id). */
export function credentialByUpstream(
  credentials: readonly UpstreamCredential[] | undefined,
): Map<string, UpstreamCredential> {
  const map = new Map<string, UpstreamCredential>();
  for (const c of credentials ?? [])
    if (c.upstream_id) map.set(c.upstream_id, c);
  return map;
}

/** The credential of a fixed-registry ecosystem (one per tenant, no upstream id). */
export function credentialByEcosystem(
  credentials: readonly UpstreamCredential[] | undefined,
): Map<string, UpstreamCredential> {
  const map = new Map<string, UpstreamCredential>();
  for (const c of credentials ?? [])
    if (!c.upstream_id) map.set(c.ecosystem, c);
  return map;
}

const SCHEME: Record<CredentialScheme, string> = {
  basic: "Basic",
  bearer: "Bearer",
  raw: "Raw header",
};

/** "Basic, ci-bot" or "Bearer token": the scheme, and the user where there is one. Never a secret. */
export function credentialLabel(c: UpstreamCredential): string {
  return c.username ? `${SCHEME[c.scheme]}, ${c.username}` : SCHEME[c.scheme];
}

// Validation mirrors createUpstreamHandler / createAptUpstreamHandler / createComposerUpstreamHandler /
// createRPMUpstreamHandler; the server enforces it again (and adds the SSRF check, which only it can do).
export const NAME_MAX = 200;
export const SLUG_MAX = 200;
export const HOSTNAME_MAX = 253;
export const BASE_MAX = 2000;

export type FieldProblem = "required" | "invalid" | "too-long" | null;

export function validateName(v: string): FieldProblem {
  const t = v.trim();
  if (!t) return "required";
  return t.length > NAME_MAX ? "too-long" : null;
}

export function validateSlug(v: string): FieldProblem {
  if (!v) return "required";
  if (v.length > SLUG_MAX) return "too-long";
  return /^[A-Za-z0-9_.-]+$/.test(v) && v !== "." && v !== ".."
    ? null
    : "invalid";
}

/** The bare host clients connect to: no scheme, path, port or userinfo. */
export function validateHostname(v: string): FieldProblem {
  if (!v) return "required";
  if (v.length > HOSTNAME_MAX) return "too-long";
  return /[\s/:@]/.test(v) ? "invalid" : null;
}

/** The real registry: "host" or "host:port", no scheme or path. */
export function validateUpstreamHost(v: string): FieldProblem {
  if (!v) return "required";
  if (v.length > HOSTNAME_MAX + 6) return "too-long";
  const m = /^(?:[A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\])(?::(\d{1,5}))?$/.exec(v);
  if (!m) return "invalid";
  return m[1] && (Number(m[1]) < 1 || Number(m[1]) > 65535) ? "invalid" : null;
}

/** An absolute http(s) URL with a host and no embedded credentials. */
export function validateBase(v: string): FieldProblem {
  if (!v) return "required";
  if (v.length > BASE_MAX) return "too-long";
  try {
    const u = new URL(v);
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

/** A short rendering of a target for a cell: a bare host stays, a URL drops its scheme. */
export function shortTarget(target: string): string {
  return target.replace(/^https?:\/\//, "").replace(/\/$/, "");
}

/** The host to show in the Upstream column's hover and the filter: the part clients never see. */
export function upstreamHostOf(row: UpstreamRow): string {
  if (!row.target) return "";
  try {
    return new URL(row.target).host;
  } catch {
    return row.target;
  }
}

/** Where a client addresses this upstream (docker/helm: the hostname; the rest: a path on the gateway). */
export function clientAddress(row: UpstreamRow, origin: string): string {
  return usesHostname(row.ecosystem)
    ? row.address
    : `${origin}/${row.ecosystem}/${row.address}/`;
}

/** The snippet that points a client at the upstream. Placeholders are `<UPPER_CASE>` (the code block marks them). */
export function clientSnippet(
  row: UpstreamRow,
  origin: string,
): { code: string; language: "shell" | "ini" } {
  const url = clientAddress(row, origin);
  switch (row.ecosystem) {
    case "docker":
      return {
        language: "shell",
        code: [
          `echo "$KURRA_TOKEN" | docker login ${row.address} -u token --password-stdin`,
          `docker pull ${row.address}/<IMAGE>:<TAG>`,
        ].join("\n"),
      };
    case "helm":
      return {
        language: "shell",
        code: [
          `echo "$KURRA_TOKEN" | helm registry login ${row.address} -u token --password-stdin`,
          `helm pull oci://${row.address}/<CHART> --version <VERSION>`,
        ].join("\n"),
      };
    case "apt":
      return {
        language: "shell",
        code: `echo "deb ${url} <SUITE> <COMPONENT>" | sudo tee /etc/apt/sources.list.d/${row.address}.list`,
      };
    case "composer":
      return {
        language: "shell",
        code: `composer config repositories.${row.address} composer ${url}`,
      };
    case "rpm":
      return {
        language: "ini",
        code: [`[${row.address}]`, `name=${row.name}`, `baseurl=${url}`].join(
          "\n",
        ),
      };
  }
}

/** An upstream's own address: the list with its drawer open. */
export const upstreamHref = (id: string) =>
  `${APP_BASE}/registry/upstreams/${encodeURIComponent(id)}`;

/** The health pill's words, for the status column's accessible text. */
export const healthLabel = (h: UpstreamHealth | undefined) =>
  !h
    ? t.healthNotTracked
    : h.status === "ok"
      ? t.healthOk
      : h.status === "degraded"
        ? t.healthDegraded
        : h.status === "down"
          ? t.healthDown
          : t.healthUnknown;

/** The words behind the glyph: the state and, with traffic, the rate it comes from. */
export function healthText(health: UpstreamHealth): string {
  const label =
    health.status === "ok"
      ? t.healthOk
      : health.status === "degraded"
        ? t.healthDegraded
        : health.status === "down"
          ? t.healthDown
          : t.healthUnknown;
  if (health.status === "unknown") return label;
  const total = health.successes + health.failures;
  return `${label}: ${t.healthDetail(health.successes, total, Math.round(health.window_secs / 60))}`;
}
