// Shapes of the package detail endpoints (internal/api/artifacts.go and the OCI, SBOM, governance and advisory
// handlers), from the generated schema. The schema types most status and decision fields as plain strings, so the
// values a screen branches on are documented here rather than enforced.
import type { Schema } from "./api-types";

/**
 * Where a cached artifact came from. `well_known` is decided by the server: a public registry recognised by host
 * (name is the registry's own name); otherwise a tenant-configured upstream (name is what the tenant called it, `id`
 * is its upstream row when it has one). Absent when the server does not know the source.
 */
export type ArtifactUpstream = Schema<"ArtifactUpstream">;

// One exploded per-version row (GET .../artifacts/versions). platform is set only by an ecosystem whose protocol
// hands kurra a real OS/arch (Terraform provider archives).
export type ArtifactSummary = Schema<"ArtifactSummary">;

export type ListMeta = Schema<"PaginationMeta">;

export type Checksums = Schema<"Checksums">;

export type SigningKey = Schema<"SigningKey">;

export type SLSAProvenanceDetail = Schema<"SlsaProvenanceDetail">;

// `kind` says which of `signing_key` (terraform_gpg_signature) or `slsa` (slsa_provenance) is set.
export type AttestationStatus = Schema<"AttestationStatus">;

// source: "manual" = a stored override exists (Clear/Escalate act on it); "automated" = a checker decided.
export type GovernanceStatus = Schema<"GovernanceStatus">;

export type AdvisoryDetail = Schema<"AdvisoryDetail">;

// status: "not_available" | "not_checked" | "checked"; `checked_at` and `advisories` come with "checked".
export type VulnerabilityStatus = Schema<"VulnerabilityStatus">;

// A mirrored image's evaluation, on its VulnerabilityStatus as `image`. state: "not_evaluated" | "pending" |
// "evaluated" | "stale"; reason, for the first two: "no_sbom" | "sbom_pending" | "sbom_failed" | "queued".
export type ImageEvaluation = Schema<"ImageEvaluation">;

// status: "evaluated" | "not_available" | "error"; an evaluated decision is "allow", "block" or "warn" (a likely
// lookalike that is served with a warning rather than blocked).
export type ReputationStatus = Schema<"ReputationStatus">;

// state: "allowed", "blocked", "unknown", "no_policy", "locked", "not_applicable" or "error".
export type ReleaseAge = Schema<"ReleaseAgeStatus">;

export type RegistrySignature = Schema<"RegistrySignatureStatus">;

/** Where and how a verified attestation says a file was built, read from the signer's certificate. */
export type Provenance = Schema<"ProvenanceStatus">;

/**
 * What verifying the upstream registry's signature found. `not_recorded` is a version cached before signatures were
 * verified; `not_applicable` an upstream that publishes no signing keys; `error` a status that could not be read.
 */
export type RegistrySignatureState = RegistrySignature["state"];

export type RegistrySignaturePolicy = NonNullable<RegistrySignature["policy"]>;

/**
 * What the file was compared with: `signature`, a signature over the registry's metadata (npm); or
 * `checksum_database`, the file's hash against a signed public log (Go); or `attestation`, a signed statement from
 * the publisher that it built the file (PyPI). It decides how the row is worded.
 */
export type RegistrySignatureScheme = RegistrySignature["scheme"];

// GET .../artifacts/lookup. reputation and release_age are absent for a caller without governance:read.
// registry_signature is present for a mirror whose registry signs its metadata; its policy fields need governance:read.
// upstream_attestation is the build attestation the upstream published beside its registry signature (npm
// provenance); it is never enforced.
export type ArtifactDetail = Schema<"ArtifactDetail">;

// status: "ok" with `url` and `expires_at`, or "not_available" with `reason`.
export type ArtifactDownload = Schema<"ArtifactDownload">;

// status: "pending" | "ready" | "failed" | "not_available".
export type SBOMStatus = Schema<"SbomStatus">;

export type SBOMDownload = Schema<"SbomDownloadResponse">;

export type OCIImageTag = Schema<"OciTag">;

// role: "config" | "layer" | "manifest".
export type OCIManifestEntry = Schema<"OciManifestEntry">;

export type OCIImageHistoryEntry = Schema<"OciImageHistoryEntry">;

// One mirror's build info for a platform image: annotations and BuildKit provenance, reported by the upstream and
// never verified.
export type OCIBuildInfo = Schema<"OciBuildInfo">;

export type OCIBuildMaterial = Schema<"OciBuildMaterial">;

export type ChartMaintainer = Schema<"OciChartMaintainer">;

export type ChartDependency = Schema<"OciChartDependency">;

export type ChartMetadata = Schema<"OciChartMetadata">;

// What an override can set: a block, or an allow (an exception to a block).
export type GovernanceDecision = "block" | "allow";

export type GovernanceOverride = Schema<"ArtifactGovernanceOverride">;

export type AdvisoryVerdict = Schema<"AdvisoryVerdict">;

// GET /organizations/{id}/entitlements: only the flags the detail pane reads.
export type DetailEntitlements = Pick<
  Schema<"Entitlements">,
  | "artifact_governance"
  | "sbom"
  | "typosquat_detection"
  | "minimum_age"
  | "registry_signatures"
  | "advisory_block"
  | "slsa_provenance"
>;
