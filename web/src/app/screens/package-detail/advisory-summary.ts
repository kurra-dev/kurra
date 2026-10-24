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
