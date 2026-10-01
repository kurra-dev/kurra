// Response shapes of the Security advisories endpoint, copied from web/src/lib/types.ts (which mirrors internal/api).

export type AdvisorySeverity =
  "info" | "low" | "moderate" | "high" | "critical";

export type AdvisoryDecision = "allow" | "block" | "quarantine";

// GET /api/v1/tenants/{tenant}/security/advisories -> {"data": SecurityAdvisoryRow[], "meta": AdvisoriesMeta}
// (internal/api/security_advisories.go). `decision` is absent when the organization is not licensed for advisory
// quarantine (or the build has no checker): "not evaluated", never a silent allow.
export interface SecurityAdvisoryRow {
  ecosystem: string;
  name: string;
  version: string;
  worst_severity: string;
  advisory_count: number;
  checked_at: string;
  decision?: AdvisoryDecision;
}

export interface AdvisoriesMeta {
  next_cursor?: string;
  has_more: boolean;
}

export interface AdvisoriesPage {
  data: SecurityAdvisoryRow[];
  meta: AdvisoriesMeta;
}

/** The server-side filters, in the wire's names. */
export interface AdvisoriesFilters {
  ecosystem?: string;
  min_severity?: string;
}
