// Package detail types, copied from web/src/lib/types.ts (the response shapes of internal/api's handlers).

// One exploded per-version row (GET .../artifacts/versions). platform is set only by an ecosystem whose protocol
// hands kurra a real OS/arch (Terraform provider archives).
/**
 * Where a cached artifact came from. `well_known` is decided by the server: a public registry recognised by host
 * (name is the registry's own name); otherwise a tenant-configured upstream (name is what the tenant called it, `id`
 * is its upstream row when it has one). Absent when the server does not know the source.
 */
export interface ArtifactUpstream {
  id?: string;
  name: string;
  host: string;
  well_known: boolean;
}

export interface ArtifactSummary {
  ecosystem: string;
  name: string;
  version: string;
  path: string;
  platform?: string;
  size_bytes: number;
  cached_at: string;
  last_accessed_at: string;
  download_count: number;
  upstream?: ArtifactUpstream;
}

export interface ListMeta {
  next_cursor?: string;
  has_more: boolean;
}

export interface Checksums {
  sha256: string;
  sha1: string;
  sri: string;
}

export interface SigningKey {
  key_id: string;
  fingerprint: string;
  name?: string;
  email?: string;
  created_at: string;
  expires_at?: string;
}

export interface AttestationNotAvailable {
  kind: "not_available";
  status: "not_available";
  reason: string;
}

export interface TerraformGPGSignatureAttestation {
  kind: "terraform_gpg_signature";
  status: "verified";
  reason: string;
  verified_at: string;
  signing_key?: SigningKey;
}

export interface SLSAProvenanceDetail {
  predicate_type: string;
  builder_id: string;
  source_repository?: string;
  source_ref?: string;
  workflow_ref?: string;
  run_invocation_uri?: string;
  trust_root: string;
}

export interface SLSAProvenanceAttestation {
  kind: "slsa_provenance";
  status: "verified" | "failed";
  reason: string;
  verified_at?: string;
  slsa?: SLSAProvenanceDetail;
}

export type AttestationStatus =
  | AttestationNotAvailable
  | TerraformGPGSignatureAttestation
  | SLSAProvenanceAttestation;

export type Decision = "allow" | "block";

// source: "manual" = a stored override exists (Clear/Escalate act on it); "automated" = a checker decided.
export interface GovernanceStatus {
  decision: Decision;
  reasons?: string[];
  source?: "manual" | "automated" | "allow";
}

export type Severity = "info" | "low" | "moderate" | "high" | "critical";

export interface AdvisoryDetail {
  id: string;
  title: string;
  severity: Severity;
  url: string;
}

export interface VulnerabilityNotAvailable {
  status: "not_available" | "not_checked";
  reason: string;
}

export interface VulnerabilityChecked {
  status: "checked";
  checked_at: string;
  advisories?: AdvisoryDetail[];
}

export type VulnerabilityStatus =
  VulnerabilityNotAvailable | VulnerabilityChecked;

export interface ReputationNotAvailable {
  status: "not_available" | "error";
  reason: string;
}

export interface ReputationEvaluated {
  status: "evaluated";
  /** `warn`: a likely lookalike that is served with a warning rather than blocked. */
  decision: Decision | "warn";
  reasons?: string[];
  source: "automated_detector";
}

export type ReputationStatus = ReputationNotAvailable | ReputationEvaluated;

export type ReleaseAgeState =
  | "allowed"
  | "blocked"
  | "unknown"
  | "no_policy"
  | "locked"
  | "not_applicable"
  | "error";

export interface ReleaseAge {
  state: ReleaseAgeState;
  /** A human sentence from the server. */
  reason?: string;
  /** The effective minimum age for this ecosystem. */
  policy_days?: number;
  /** When a blocked version clears the policy. */
  available_at?: string;
  /** Whether this state stops the download. */
  blocked: boolean;
  /** Why a too-new version is allowed anyway. */
  waived?: string;
}

/**
 * What verifying the upstream registry's signature found. `not_recorded` is a version cached before signatures were
 * verified; `not_applicable` an upstream that publishes no signing keys; `error` a status that could not be read.
 */
export type RegistrySignatureState =
  | "verified"
  | "unsigned"
  | "invalid"
  | "unverifiable"
  | "not_applicable"
  | "not_recorded"
  | "error";

export type RegistrySignaturePolicy = "off" | "warn" | "require";

/**
 * What the file was compared with: `signature`, a signature over the registry's metadata (npm); or
 * `checksum_database`, the file's hash against a signed public log (Go); or `attestation`, a signed statement from
 * the publisher that it built the file (PyPI). It decides how the row is worded.
 */
export type RegistrySignatureScheme =
  "signature" | "checksum_database" | "attestation";

export interface RegistrySignature {
  state: RegistrySignatureState;
  /** Absent from an older server, which only ever checked signatures. */
  scheme?: RegistrySignatureScheme;
  /** The upstream key that made a verified signature. */
  key_id?: string;
  /** A human sentence from the server, for a state that is not a pass. */
  reason?: string;
  verified_at?: string;
  /** The effective policy; absent without governance:read or the plan feature. */
  policy?: RegistrySignaturePolicy;
  /** Whether the policy stops the download. */
  blocked: boolean;
  /** Why the policy refuses or warns about this version, in the server's words. */
  policy_reason?: string;
  /** The policy has no usable record yet and will verify on the next pull, so there is no verdict. */
  pending?: boolean;
}

// GET .../artifacts/lookup. reputation and release_age are absent for a caller without governance:read.
// registry_signature is present for a mirror whose registry signs its metadata; its policy fields need governance:read.
export interface ArtifactDetail extends ArtifactSummary {
  checksums: Checksums;
  vulnerabilities: VulnerabilityStatus;
  attestations: AttestationStatus;
  governance: GovernanceStatus;
  reputation?: ReputationStatus;
  /** When the upstream published this version; present when the ecosystem states it. */
  released_at?: string;
  release_age?: ReleaseAge;
  registry_signature?: RegistrySignature;
  /** The build attestation the upstream published beside its registry signature (npm provenance); never enforced. */
  upstream_attestation?: RegistrySignature;
}

export type ArtifactDownload =
  | { status: "ok"; url: string; expires_at: string }
  | { status: "not_available"; reason: string };

export type SBOMDocumentStatus =
  "pending" | "ready" | "failed" | "not_available";

export interface SBOMStatus {
  status: SBOMDocumentStatus;
  format?: string;
  syft_version?: string;
  size_bytes?: number;
  error?: string;
  generated_at?: string;
}

export type SBOMDownload = ArtifactDownload;

export interface OCIImageTag {
  tag: string;
  manifest_digest: string;
  media_type: string;
  resolved_at: string;
}

export interface OCIManifestEntry {
  role: "config" | "layer" | "manifest";
  position: number;
  digest: string;
  media_type: string;
  size_bytes: number;
  platform?: string;
}

export interface OCIImageHistoryEntry {
  position: number;
  created: string;
  created_by: string;
  author: string;
  comment: string;
  empty_layer: boolean;
}

export interface ChartMaintainer {
  name: string;
  email: string;
}

export interface ChartDependency {
  name: string;
  version: string;
  repository: string;
}

export interface ChartMetadata {
  version: string;
  app_version: string;
  description: string;
  maintainers: ChartMaintainer[];
  dependencies: ChartDependency[];
}

// What an override can set: a block, or an allow (an exception to a block).
export type GovernanceDecision = "block" | "allow";

export interface GovernanceOverride {
  ecosystem: string;
  name: string;
  version?: string;
  decision: GovernanceDecision;
  reason?: string;
  set_by?: string;
  set_at: string;
}

export interface AdvisoryVerdict {
  ecosystem: string;
  name: string;
  version: string;
  decision: Decision;
  reasons?: string[];
  matched_advisory_ids?: string[];
  evaluated_at: string;
}

// GET /organizations/{id}/entitlements: only the flags the detail pane reads.
export interface DetailEntitlements {
  artifact_governance: boolean;
  sbom: boolean;
  typosquat_detection: boolean;
  minimum_age: boolean;
  registry_signatures: boolean;
  advisory_block: boolean;
  slsa_provenance: boolean;
}
