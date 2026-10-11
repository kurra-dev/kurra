import { APP_BASE } from "../../lib/paths";
import type {
  CredentialScheme,
  Registry,
  RegistryState,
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

/* eslint-disable lingui/no-unlocalized-strings -- the three type names are HTTP authentication vocabulary, shown as written */
export const SCHEME_LABEL: Record<CredentialScheme, string> = {
  basic: "Basic",
  bearer: "Bearer",
  raw: "Raw",
};
/* eslint-enable lingui/no-unlocalized-strings */

/** The label of a credential's scheme; the server sends it as a plain string, so an unknown one shows as sent. */
export const schemeName = (scheme: string) =>
  isScheme(scheme) ? SCHEME_LABEL[scheme] : scheme;

/**
 * A mirror that references a credential. The server's usage carries only the id and the state; the name and ecosystem are
 * known when this person can list the mirrors (a removed or purged one is not in the active list, so it has none).
 */
export interface MirrorUse {
  id: string;
  state: RegistryState;
  name?: string;
  ecosystem?: string;
}

export type UsageMap = ReadonlyMap<string, readonly MirrorUse[]>;

const STATE_RANK = { active: 0, removed: 1, purged: 2 } as const;
const byBase = (a: string, b: string) =>
  a.localeCompare(b, undefined, { sensitivity: "base" });

/** Active ones first, then by name (or id when it has none). */
function sortUses(list: MirrorUse[]): MirrorUse[] {
  return list.sort(
    (a, b) =>
      STATE_RANK[a.state] - STATE_RANK[b.state] ||
      byBase(a.name ?? "", b.name ?? "") ||
      a.id.localeCompare(b.id),
  );
}

/** A usage entry's state; the spec types it as a plain string, but the server always writes a registry state. */
export const usageState = (state: string) => state as RegistryState;

/** Fallback for a server that does not send usage: derived from the mirrors list (every state). Hosted registries have no credential. */
export function usageByCredential(
  mirrors: readonly Registry[],
): Map<string, MirrorUse[]> {
  const map = new Map<string, MirrorUse[]>();
  for (const m of mirrors) {
    if (!m.upstream_credential_id) continue;
    const list = map.get(m.upstream_credential_id) ?? [];
    list.push({
      id: m.id,
      state: m.state,
      name: m.display_name,
      ecosystem: m.ecosystem,
    });
    map.set(m.upstream_credential_id, list);
  }
  for (const list of map.values()) sortUses(list);
  return map;
}

/** True when the server sent usage on every credential (a newer server); an empty list proves nothing. */
export const serverSendsUsage = (rows: readonly UpstreamCredential[]) =>
  rows.length > 0 && rows.every((c) => Array.isArray(c.registries));

/** The usage the credentials carry, named from `named` (the active mirrors, when this person can list them). */
export function usageFromCredentials(
  rows: readonly UpstreamCredential[],
  named: readonly Registry[],
): Map<string, MirrorUse[]> {
  const byId = new Map(named.map((m) => [m.id, m]));
  const map = new Map<string, MirrorUse[]>();
  for (const c of rows) {
    map.set(
      c.id,
      sortUses(
        (c.registries ?? []).map((r) => {
          const m = byId.get(r.id);
          return {
            id: r.id,
            state: usageState(r.state),
            ...(m ? { name: m.display_name, ecosystem: m.ecosystem } : {}),
          };
        }),
      ),
    );
  }
  return map;
}

/** How many of them still serve (active); removed and purged ones only block a delete. */
export const activeUses = (list: readonly MirrorUse[] | undefined) =>
  list?.filter((m) => m.state === "active").length ?? 0;

/** A mirror's own address: the Mirrors list with its drawer open (a removed or purged one needs its state shown). */
export function mirrorLink(
  mirrorsPath: string,
  r: { id: string; state: RegistryState },
): string {
  const state = r.state === "active" ? "" : `&state=${r.state}`;
  return `${mirrorsPath}?mirror=${encodeURIComponent(r.id)}${state}`;
}

/** The label of a mirror use: its name, else a short id (the server names ids only). */
export const mirrorUseLabel = (
  m: MirrorUse,
  fallback: (id: string) => string,
) => m.name ?? fallback(m.id);

/** Mirrors live under the app base; the route hands the exact path (the nav entry) so a rename follows. */
export const defaultMirrorsPath = `${APP_BASE}/registry/mirrors`;

/** `usage` is undefined when it is not known (no `registries:read`, or the lists failed). */
export function matchesQuery(
  c: UpstreamCredential,
  q: string | undefined,
  usage: UsageMap | undefined,
): boolean {
  const needle = q?.trim().toLowerCase();
  if (!needle) return true;
  return [
    c.name,
    c.description ?? "",
    c.username ?? "",
    schemeName(c.scheme),
    c.scheme,
    ...(usage?.get(c.id) ?? []).flatMap((m) => (m.name ? [m.name] : [])),
  ].some((v) => v.toLowerCase().includes(needle));
}

export function applyFilters(
  rows: readonly UpstreamCredential[],
  search: CredentialsSearch,
  usage: UsageMap | undefined,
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
  usage: UsageMap | undefined,
): UpstreamCredential[] {
  const sign = direction === "asc" ? 1 : -1;
  const count = (c: UpstreamCredential) => usage?.get(c.id)?.length ?? 0;
  const compare = (a: UpstreamCredential, b: UpstreamCredential) => {
    if (key === "created") return a.created_at.localeCompare(b.created_at);
    if (key === "updated") return a.updated_at.localeCompare(b.updated_at);
    if (key === "used") return count(a) - count(b);
    if (key === "scheme")
      return (
        byText(schemeName(a.scheme), schemeName(b.scheme)) ||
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
