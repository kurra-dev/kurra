// Response shapes of the tenant blocked-artifacts endpoints (internal/api/blocked_artifacts.go).

/** The gates that can refuse a package version. */
export const BLOCK_GATES = [
  "governance",
  "advisory",
  "advisory_unavailable",
  "license",
  "reputation",
  "min_age",
] as const;
export type BlockGate = (typeof BLOCK_GATES)[number];

export const BLOCK_DECISIONS = ["quarantine", "block"] as const;
export type BlockDecision = (typeof BLOCK_DECISIONS)[number];

export const BLOCK_STATUSES = ["active", "resolved", "excepted"] as const;
export type BlockStatus = (typeof BLOCK_STATUSES)[number];

/** One reference id with what the server knows about it. */
export interface BlockedReference {
  id: string;
  title?: string;
  severity?: string;
  url?: string;
}

export interface BlockedEntry {
  id: string;
  ecosystem: string;
  name: string;
  /** Absent for some ecosystems (PyPI, docker). */
  version?: string;
  /** The file name. */
  path?: string;
  gate: BlockGate | (string & {});
  decision: BlockDecision | (string & {});
  reasons: string[];
  /** Advisory ids, such as GHSA-xxxx or an npm advisory number. */
  reference_ids: string[];
  first_blocked_at: string;
  last_blocked_at: string;
  /** Refused downloads of the version (exact). */
  block_count: number;
  /** Package listings that left the refused version out, so clients picked another version. */
  hidden_count: number;
  /** Describes each reference id; only the single-entry and re-check responses carry it. */
  references?: BlockedReference[];
  status: BlockStatus | (string & {});
  resolved_at?: string;
  tenant_id: string;
  /** Release-age blocks only: when the version clears the policy (the block then resolves by itself). */
  available_at?: string;
}

export interface BlockedPage {
  data: BlockedEntry[];
  meta: { limit: number; has_more: boolean; next_cursor?: string };
}

/** The list filters, as lists of values. */
export interface BlockedFilters {
  status: string[];
  gate: string[];
  decision: string[];
  ecosystem: string[];
  q?: string;
}
