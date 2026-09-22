// Shared vocabulary for enterprise/advisoryquarantine's four severity-
// threshold settings (npm_advisory_quarantine_severity/
// npm_advisory_block_severity/osv_quarantine_severity/
// osv_block_severity) — see internal/tenancy.severityRank, which this
// mirrors exactly, and evaluate.go's parseThresholdSeverity ("info" is a
// real advisory severity but never a valid threshold value).
export const SEVERITY_LEVELS = ["low", "moderate", "high", "critical"] as const;
export type SeverityLevel = (typeof SEVERITY_LEVELS)[number];

// SEVERITY_RANK orders SEVERITY_LEVELS low to high — a LOWER rank is the
// STRICTER threshold (it catches more: quarantine-at-"low" flags every
// finding; quarantine-at-"critical" flags only the worst). Named to
// match internal/tenancy.severityRank so the two stay recognizably the
// same table if either ever needs to change.
export const SEVERITY_RANK: Record<SeverityLevel, number> = {
  low: 0,
  moderate: 1,
  high: 2,
  critical: 3,
};

export function isSeverityLevel(v: unknown): v is SeverityLevel {
  return typeof v === "string" && v in SEVERITY_RANK;
}

// floorMergeSeverity mirrors internal/tenancy.floorMergeSeverity exactly
// (same fail-toward-the-tenant posture on a malformed value on either
// side) — used to render an accurate "what this does right now" preview
// on the tenant settings screen without a third network round trip for
// the already-merged EffectiveSettings view: this and decisionAt
// together reproduce the same answer the backend would give, from data
// the screen already has (the tenant's own settings, and the org's).
// orgVal is a floor on the severity vocabulary's own ordering (low <
// moderate < high < critical): a tenant value ranked below it gets
// pulled up to the floor; one already at or above it (including further
// towards "critical") stands untouched.
export function floorMergeSeverity(
  orgVal: unknown,
  tenantVal: unknown,
): SeverityLevel | undefined {
  if (!isSeverityLevel(orgVal)) return isSeverityLevel(tenantVal) ? tenantVal : undefined;
  if (!isSeverityLevel(tenantVal)) return orgVal;
  return SEVERITY_RANK[tenantVal] < SEVERITY_RANK[orgVal] ? orgVal : tenantVal;
}

// Decision is policy.Decision's three real values, lowercase — same
// vocabulary GOVERNANCE_BADGE_VARIANT already keys off.
export type Decision = "allow" | "quarantine" | "block";

// decisionAt mirrors policy.SeverityThreshold.Evaluate's per-finding
// decision (enterprise/advisoryquarantine/evaluate.go's evaluate/
// findingDecision) for a finding at severity, given a tenant's
// configured quarantineAt/blockAt thresholds — used to render the live
// "what this does right now" preview strip. Ported statement-for-
// statement rather than simplified, so the two stay obviously
// equivalent under review:
//   - maxSeverity defaults to "critical" (nothing ever ranks above it,
//     so block never fires) unless blockAt is set and at least as
//     strict a rank as quarantineAt — then maxSeverity is one rank
//     *below* blockAt, since "block at X" must still catch X itself,
//     not just what's stricter than X (evaluate.go's own comment on
//     this exact off-by-one).
//   - a finding ranked above maxSeverity blocks; at/above quarantineAt
//     (and not already blocked) quarantines; otherwise allows.
export function decisionAt(
  severity: SeverityLevel,
  quarantineAt: SeverityLevel,
  blockAt: SeverityLevel | undefined,
): Decision {
  let maxSeverityRank = SEVERITY_RANK.critical;
  if (blockAt && SEVERITY_RANK[blockAt] >= SEVERITY_RANK[quarantineAt]) {
    maxSeverityRank = SEVERITY_RANK[blockAt] - 1;
  }

  const rank = SEVERITY_RANK[severity];
  if (rank > maxSeverityRank) return "block";
  if (rank >= SEVERITY_RANK[quarantineAt]) return "quarantine";
  return "allow";
}
