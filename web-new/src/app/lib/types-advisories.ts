// Shapes of the Security advisories endpoint (internal/api/security_advisories.go), from the generated schema.
import type { Schema } from "./api-types";

// The schema types severity ("info" to "critical") and decision ("allow" or "block") as plain strings.

/** One advisory of a row (up to 10 per row, worst first). */
export type RowAdvisory = Schema<"SecurityAdvisoryItem">;

export type AdvisoryCvss = Schema<"SecurityAdvisoryCVSS">;

// `decision` is absent when the organization is not licensed for advisory blocking (or the build has no checker):
// "not evaluated", never a silent allow. `advisory_count` above the length of `advisories` means it was truncated.
export type SecurityAdvisoryRow = Schema<"SecurityAdvisory">;

export type AdvisoriesMeta = Schema<"SecurityAdvisoryMeta">;

// The spec has no schema for the list envelope (the handler documents an inline object).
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
