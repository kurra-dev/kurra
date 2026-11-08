import {
  SEVERITY_RANK,
  severityLevel,
  type SeverityLevel,
} from "@/components/severity-pill";
import { isElevated } from "@/lib/epss";

import type { AdvisoryDetail } from "../../lib/types-package-detail";

/** More matching advisories than this are summarised, not listed, in the Trust rows. */
export const MATCHED_ADVISORIES_SHOWN = 5;

type Level = SeverityLevel;

export interface MatchedAdvisories {
  total: number;
  /** Most severe first; only levels that occur. `severity` is the source's own word for the level. */
  byLevel: { level: Level; severity: string | undefined; count: number }[];
  /** The matched ids, most severe first, in the server's order within a level. */
  ids: string[];
  /** How many matched advisories score in the top two exploit-likelihood tiers. */
  elevated: number;
  /** How many matched advisories have a CVE on CISA's known-exploited list. */
  kevCount: number;
}

/**
 * The advisories that matched a version, grouped by severity. The severity comes from the version's advisory list
 * (the verdict only carries ids); an id that list does not know counts as unknown, never guessed.
 */
export function summariseMatched(
  matchedIds: readonly string[],
  advisories: readonly AdvisoryDetail[],
): MatchedAdvisories {
  const severityOf = new Map(advisories.map((a) => [a.id, a.severity]));
  const tierOf = new Map(advisories.map((a) => [a.id, a.epss?.tier]));
  const onKev = new Set(
    advisories.filter((a) => a.kev?.length).map((a) => a.id),
  );
  const rank = (id: string) => SEVERITY_RANK[severityLevel(severityOf.get(id))];
  const ids = [...new Set(matchedIds)];
  // Stable: ids of one level keep the server's order.
  const ordered = ids
    .map((id, at) => ({ id, at }))
    .sort((x, y) => rank(y.id) - rank(x.id) || x.at - y.at)
    .map((x) => x.id);
  const counts = new Map<
    Level,
    { severity: string | undefined; count: number }
  >();
  for (const id of ordered) {
    const level = severityLevel(severityOf.get(id));
    const seen = counts.get(level);
    if (seen) seen.count += 1;
    else counts.set(level, { severity: severityOf.get(id), count: 1 });
  }
  return {
    total: ordered.length,
    byLevel: [...counts].map(([level, v]) => ({
      level,
      severity: v.severity,
      count: v.count,
    })),
    ids: ordered,
    elevated: ordered.filter((id) => isElevated(tierOf.get(id))).length,
    kevCount: ordered.filter((id) => onKev.has(id)).length,
  };
}

/** How many advisories there are at each severity, most severe first; only levels that occur. */
export function countBySeverity(
  advisories: readonly AdvisoryDetail[],
): { level: Level; count: number }[] {
  const counts = new Map<Level, number>();
  for (const a of advisories) {
    const level = severityLevel(a.severity);
    counts.set(level, (counts.get(level) ?? 0) + 1);
  }
  return [...counts]
    .sort(([x], [y]) => SEVERITY_RANK[y] - SEVERITY_RANK[x])
    .map(([level, count]) => ({ level, count }));
}

/** Whether one of an image's advisories affects a package in the layer with this digest. */
export function affectsLayer(a: AdvisoryDetail, digest: string): boolean {
  return (a.packages ?? []).some((p) => p.layer === digest);
}

/** How many advisories affect one layer, in all and at each severity. */
export interface LayerAdvisories {
  total: number;
  byLevel: Partial<Record<Level, number>>;
}

/** The levels a layer's counts show, most severe first; the rest are summed after them. */
export const COUNTED_LEVELS = ["critical", "high", "moderate", "low"] as const;
export type CountedLevel = (typeof COUNTED_LEVELS)[number];

/** A layer's advisories of none of the counted levels: informational or of unknown severity. */
export function otherCount(c: LayerAdvisories): number {
  return COUNTED_LEVELS.reduce((n, l) => n - (c.byLevel[l] ?? 0), c.total);
}

/**
 * How many of an image's advisories affect a package in each layer, by layer digest; undefined when no affected
 * package names its layer (an SBOM generated before layers were recorded), so no layer can be said to have none.
 */
export function advisoriesByLayer(
  advisories: readonly AdvisoryDetail[],
): Map<string, LayerAdvisories> | undefined {
  const counts = new Map<string, LayerAdvisories>();
  let known = false;
  for (const a of advisories) {
    const layers = new Set<string>();
    for (const p of a.packages ?? []) {
      if (p.layer) layers.add(p.layer);
    }
    known ||= layers.size > 0;
    const level = severityLevel(a.severity);
    for (const l of layers) {
      const c = counts.get(l) ?? { total: 0, byLevel: {} };
      c.total += 1;
      c.byLevel[level] = (c.byLevel[level] ?? 0) + 1;
      counts.set(l, c);
    }
  }
  return known || advisories.length === 0 ? counts : undefined;
}

/**
 * A container image's affected packages and how many of them have a fixed release for at least one of their
 * advisories; undefined for a package's own advisories, which name no packages.
 */
export function fixablePackages(
  advisories: readonly AdvisoryDetail[],
): { packages: number; fixable: number } | undefined {
  const affected = new Set<string>();
  const fixable = new Set<string>();
  for (const a of advisories) {
    for (const p of a.packages ?? []) {
      affected.add(p.purl);
      if (p.fixed_in) fixable.add(p.purl);
    }
  }
  return affected.size > 0
    ? { packages: affected.size, fixable: fixable.size }
    : undefined;
}
