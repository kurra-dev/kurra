import {
  SEVERITY_RANK,
  severityLevel,
  type SeverityLevel,
} from "@/components/severity-pill";

import type { RowAdvisory } from "../../lib/types-advisories";

/** How many advisories each severity has, most severe first; only the levels that occur. */
export function countBySeverity(
  advisories: readonly RowAdvisory[],
): { level: SeverityLevel; count: number }[] {
  const counts = new Map<SeverityLevel, number>();
  for (const a of advisories) {
    const level = severityLevel(a.severity);
    counts.set(level, (counts.get(level) ?? 0) + 1);
  }
  return [...counts]
    .sort(([x], [y]) => SEVERITY_RANK[y] - SEVERITY_RANK[x])
    .map(([level, count]) => ({ level, count }));
}

export interface AdvisoryId {
  id: string;
  /** The public page of the id (GHSA on GitHub, CVE on the NVD); none for an id kurra has no page for. */
  href?: string;
}

const GHSA = /^GHSA-[0-9a-z]{4}-[0-9a-z]{4}-[0-9a-z]{4}$/i;
const CVE = /^CVE-\d{4}-\d{4,}$/i;
// Other OSV ids such as RUSTSEC-2024-0001 or PYSEC-2023-12: a letter prefix, a hyphen, then the rest.
const OSV = /^[A-Z][A-Z0-9]*-[0-9A-Za-z][0-9A-Za-z._-]*$/;

export function idLink(id: string): AdvisoryId {
  if (GHSA.test(id)) return { id, href: `https://github.com/advisories/${id}` };
  if (CVE.test(id))
    return { id, href: `https://nvd.nist.gov/vuln/detail/${id.toUpperCase()}` };
  if (OSV.test(id)) return { id, href: `https://osv.dev/vulnerability/${id}` };
  return { id };
}

/**
 * Every id of an advisory, most public first: GHSA, then CVE, then other OSV ids. npm's own numeric id is the last
 * resort, kept only when nothing else names the advisory. The first is the one the ID column leads with.
 */
export function advisoryIds(a: RowAdvisory): AdvisoryId[] {
  const rank = (id: string) =>
    GHSA.test(id) ? 0 : CVE.test(id) ? 1 : OSV.test(id) ? 2 : 3;
  const all = [...new Set([...(a.aliases ?? []), a.id])];
  const named = all.filter((id) => id !== a.id || rank(id) < 3);
  const ids = (named.length > 0 ? named : all)
    .map((id, i) => ({ id, i }))
    .sort((x, y) => rank(x.id) - rank(y.id) || x.i - y.i)
    .map(({ id }) => idLink(id));
  return ids;
}

const COMPARATOR = /(>=|<=|>|<|=)\s*([^\s,|]+)/g;

/** Joins alternative ranges into one phrase. The page passes a locale-aware list formatter. */
export type JoinRanges = (ranges: string[]) => string;

/** `>=1.0.0 <1.11.1 || >=2.0.0 <2.1.0` as `>= 1.0.0, < 1.11.1 or >= 2.0.0, < 2.1.0`; a range it cannot read is shown as given. */
export function formatRange(
  range: string | undefined,
  join: JoinRanges,
): string | undefined {
  const raw = range?.trim();
  if (!raw) return undefined;
  const sets = raw.split("||").map((part) => {
    const found = [...part.matchAll(COMPARATOR)].map((m) => `${m[1]} ${m[2]}`);
    return found.length > 0 ? found.join(", ") : part.trim();
  });
  return join(sets.filter(Boolean));
}

/**
 * The version that fixes the advisory: the source's patched range when it gives one, else the exclusive upper bound
 * of a single affected range (`<1.11.1` is fixed in 1.11.1). A range with several parts has no single fixed version.
 */
export function fixedIn(a: RowAdvisory, join: JoinRanges): string | undefined {
  const patched = formatRange(a.patched_versions, join);
  if (patched) return patched;
  const vulnerable = a.vulnerable_versions?.trim();
  if (!vulnerable || vulnerable.includes("||")) return undefined;
  const upper = [...vulnerable.matchAll(COMPARATOR)].filter(
    (m) => m[1] === "<",
  );
  return upper.length === 1 ? upper[0]![2] : undefined;
}

/**
 * What the advisory affects: for a container image's advisory, the packages inside the image at their versions
 * (`pcre2 10.43-r1`); otherwise the source's affected range.
 */
export function affectedVersions(
  a: RowAdvisory,
  join: JoinRanges,
): string | undefined {
  if (a.packages && a.packages.length > 0) {
    return join(a.packages.map((p) => `${p.name} ${p.version}`));
  }
  return formatRange(a.vulnerable_versions, join);
}

/**
 * What fixes the advisory: for a container image's advisory, each package's fixed release (`pcre2 10.46-r0`), none
 * when no package has one; otherwise `fixedIn`.
 */
export function fixedVersions(
  a: RowAdvisory,
  join: JoinRanges,
): string | undefined {
  if (a.packages && a.packages.length > 0) {
    const fixed = a.packages
      .filter((p) => p.fixed_in)
      .map((p) => `${p.name} ${p.fixed_in}`);
    return fixed.length > 0 ? join(fixed) : undefined;
  }
  return fixedIn(a, join);
}

/** The MITRE page for a weakness id: `CWE-459` or `459` gives its definition; `NVD-CWE-Other` and the like have none. */
export function cweUrl(id: string): string | undefined {
  const m = /^(?:CWE-)?(\d+)$/i.exec(id.trim());
  return m
    ? `https://cwe.mitre.org/data/definitions/${Number(m[1])}.html`
    : undefined;
}
