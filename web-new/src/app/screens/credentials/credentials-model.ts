import { APP_BASE } from "../../lib/paths";
import type {
  CredentialScheme,
  Registry,
  UpstreamCredential,
} from "../../lib/types-registries";
import {
  splitList,
  type CredentialsSearch,
  type SortDir,
  type SortKey,
} from "./credentials-state";

export const NAME_MAX = 100;
export const DESCRIPTION_MAX = 500;
export const USERNAME_MAX = 255;
export const SECRET_MAX = 8192;

export const SCHEMES: readonly CredentialScheme[] = ["basic", "bearer", "raw"];

export const SCHEME_LABEL: Record<CredentialScheme, string> = {
  basic: "Basic",
  bearer: "Bearer",
  raw: "Raw header",
};

/** The mirrors referencing each credential, active ones first, then by name. Hosted registries have no credential. */
export function usageByCredential(
  mirrors: readonly Registry[],
): Map<string, Registry[]> {
  const rank = { active: 0, removed: 1, purged: 2 } as const;
  const map = new Map<string, Registry[]>();
  for (const m of mirrors) {
    if (!m.upstream_credential_id) continue;
    const list = map.get(m.upstream_credential_id) ?? [];
    list.push(m);
    map.set(m.upstream_credential_id, list);
  }
  for (const list of map.values())
    list.sort(
      (a, b) =>
        rank[a.state] - rank[b.state] ||
        a.display_name.localeCompare(b.display_name, undefined, {
          sensitivity: "base",
        }) ||
        a.id.localeCompare(b.id),
    );
  return map;
}

/** A mirror's own address: the Mirrors list with its drawer open (a removed or purged one needs its state shown). */
export function mirrorLink(mirrorsPath: string, r: Registry): string {
  const state = r.state === "active" ? "" : `&state=${r.state}`;
  return `${mirrorsPath}?mirror=${encodeURIComponent(r.id)}${state}`;
}

/** Mirrors live under the app base; the route hands the exact path (the nav entry) so a rename follows. */
export const defaultMirrorsPath = `${APP_BASE}/registry/mirrors`;

/** `usage` is undefined when it is not known (no `upstreams:read`, or the lists failed). */
export function matchesQuery(
  c: UpstreamCredential,
  q: string | undefined,
  usage: ReadonlyMap<string, readonly Registry[]> | undefined,
): boolean {
  const needle = q?.trim().toLowerCase();
  if (!needle) return true;
  return [
    c.name,
    c.description ?? "",
    c.username ?? "",
    SCHEME_LABEL[c.scheme],
    c.scheme,
    ...(usage?.get(c.id) ?? []).map((m) => m.display_name),
  ].some((v) => v.toLowerCase().includes(needle));
}

export function applyFilters(
  rows: readonly UpstreamCredential[],
  search: CredentialsSearch,
  usage: ReadonlyMap<string, readonly Registry[]> | undefined,
): UpstreamCredential[] {
  const schemes = splitList(search.scheme);
  const use = splitList(search.use);
  // Both or neither is no filter; the Use filter only means something when the usage is known.
  const used = usage && use.length === 1 ? use[0] === "used" : undefined;
  return rows.filter(
    (c) =>
      (schemes.length === 0 || schemes.includes(c.scheme)) &&
      (used === undefined || (usage?.get(c.id)?.length ?? 0) > 0 === used) &&
      matchesQuery(c, search.q, usage),
  );
}

/** Active filters: schemes, uses, and the search. */
export const appliedFilterCount = (s: CredentialsSearch) =>
  splitList(s.scheme).length + splitList(s.use).length + (s.q?.trim() ? 1 : 0);

export const effectiveSort = (s: CredentialsSearch) => ({
  key: (s.sort ?? "name") as SortKey,
  direction: (s.dir ?? "asc") as SortDir,
});

const byText = (a: string, b: string) =>
  a.localeCompare(b, undefined, { sensitivity: "base" });

export function sortRows(
  rows: readonly UpstreamCredential[],
  key: SortKey,
  direction: SortDir,
  usage: ReadonlyMap<string, readonly Registry[]> | undefined,
): UpstreamCredential[] {
  const sign = direction === "asc" ? 1 : -1;
  const count = (c: UpstreamCredential) => usage?.get(c.id)?.length ?? 0;
  const compare = (a: UpstreamCredential, b: UpstreamCredential) => {
    if (key === "created") return a.created_at.localeCompare(b.created_at);
    if (key === "updated") return a.updated_at.localeCompare(b.updated_at);
    if (key === "used") return count(a) - count(b);
    if (key === "scheme")
      return (
        byText(SCHEME_LABEL[a.scheme], SCHEME_LABEL[b.scheme]) ||
        byText(a.name, b.name)
      );
    return byText(a.name, b.name);
  };
  return [...rows].sort(
    (a, b) => sign * compare(a, b) || a.id.localeCompare(b.id),
  );
}

export type FieldProblem = "required" | "too-long" | null;

export function validateName(v: string): FieldProblem {
  const t = v.trim();
  if (!t) return "required";
  return t.length > NAME_MAX ? "too-long" : null;
}

export const validateDescription = (v: string): FieldProblem =>
  v.length > DESCRIPTION_MAX ? "too-long" : null;

/** Basic needs a username; no other scheme uses one. */
export function validateUsername(
  scheme: CredentialScheme,
  v: string,
): FieldProblem {
  if (scheme !== "basic") return null;
  if (!v.trim()) return "required";
  return v.length > USERNAME_MAX ? "too-long" : null;
}

/** The server's only rules: present, at most 8,192 characters. Never a format or strength rule (SEC-08). */
export function validateSecret(v: string): FieldProblem {
  if (!v) return "required";
  return v.length > SECRET_MAX ? "too-long" : null;
}

export const isScheme = (v: string): v is CredentialScheme =>
  (SCHEMES as readonly string[]).includes(v);
