// Response shapes of the Security advisories endpoint, copied from web/src/lib/types.ts (which mirrors internal/api).

export type AdvisorySeverity =
  "info" | "low" | "moderate" | "high" | "critical";

export type AdvisoryDecision = "allow" | "block";

/** One advisory of a row (up to 10 per row, worst first). */
export interface RowAdvisory {
  /** A source id such as GHSA-xxxx, RUSTSEC-xxxx or PYSEC-xxxx; its `url` is https://osv.dev/vulnerability/<id> for OSV rows. */
  id: string;
  title?: string;
  url?: string;
  severity?: string;
  /** Other ids: the GHSA id from the URL and any CVE ids the source gave. Optional on every server. */
  aliases?: string[];
  /** The affected range as the source wrote it (npm semver, `>=1.0.0 <1.11.1`). */
  vulnerable_versions?: string;
  /** The fixed range, when the source gives one (npm's bulk feed does not). */
  patched_versions?: string;
  /** The vector is the source of truth; the score only when the source gave one. */
  cvss?: AdvisoryCvss;
  cwes?: string[];
  /** RFC 3339 UTC, only when the source gave them. */
  published?: string;
  modified?: string;
}

export interface AdvisoryCvss {
  /** "2.0", "3.0", "3.1" or "4.0". */
  version?: string;
  vector?: string;
  score?: number;
}

// GET /api/v1/tenants/{tenant}/security/advisories -> {"data": SecurityAdvisoryRow[], "meta": AdvisoriesMeta}
// (internal/api/security_advisories.go). `decision` is absent when the organization is not licensed for advisory
// blocking (or the build has no checker): "not evaluated", never a silent allow.
export interface SecurityAdvisoryRow {
  ecosystem: string;
  name: string;
  version: string;
  worst_severity: string;
  advisory_count: number;
  /** Up to 10 advisories; `advisory_count` above its length means it was truncated. Older servers omit it. */
  advisories?: RowAdvisory[];
  checked_at: string;
  decision?: AdvisoryDecision;
}

export interface AdvisoriesMeta {
  next_cursor?: string;
  has_more: boolean;
  /** Rows matching the filters, independent of the cursor. Older servers omit it; so does a decision-filtered scan past 5000 rows. */
  total?: number;
  /** True when the server reads several `ecosystem` and `decision` values (IN). Absent on an older server. */
  multi_filter?: boolean;
}

export interface AdvisoriesPage {
  data: SecurityAdvisoryRow[];
  meta: AdvisoriesMeta;
  /** Set client side by an older server's fallback: the filters whose extra values were not sent. */
  singleValueOnly?: ("ecosystem" | "decision")[];
}

/** The server-side filters, in the wire's names. */
export interface AdvisoriesFilters {
  /** Several values go out as repeated params (IN). */
  ecosystem?: string[];
  min_severity?: string;
  /** `allow`, `block` or `not_evaluated`. An older server ignores it (the list stays unfiltered). */
  decision?: string[];
}
