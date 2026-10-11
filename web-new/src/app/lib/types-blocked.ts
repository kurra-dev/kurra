// Shapes of the tenant blocked-artifacts endpoints (internal/api/blocked_artifacts.go), from the generated schema.
import { allOf, type Schema } from "./api-types";

/** One reference id with what the server knows about it. */
export type BlockedReference = Schema<"internal_api.blockedReferenceResponse">;
export type BlockedEntry = Schema<"internal_api.blockedArtifactResponse">;
export type BlockedPage = Schema<"internal_api.blockedArtifactListResponse">;

/** The gates that can refuse a package version. */
export type BlockGate = BlockedEntry["gate"];
export const BLOCK_GATES = allOf<BlockGate>()([
  "governance",
  "advisory",
  "advisory_unavailable",
  "license",
  "reputation",
  "min_age",
  "signature",
  "attestation",
  "scan",
]);

export type BlockStatus = BlockedEntry["status"];
export const BLOCK_STATUSES = allOf<BlockStatus>()([
  "active",
  "resolved",
  "excepted",
]);

/** The list filters, as lists of values. */
export interface BlockedFilters {
  status: string[];
  gate: string[];
  ecosystem: string[];
  q?: string;
}
