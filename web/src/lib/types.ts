// Types mirror internal/api's JSON response shapes 1:1. Hand-written,
// not sourced from the generated schema (`make frontend-client-gen` /
// `npm run generate:api-schema` → lib/api-schema.gen.ts, gitignored,
// same convention as routeTree.gen.ts): swag emits Swagger 2.0 with
// every field marked optional (no `required` support in the doc
// comments this codebase writes), so the generated types are far less
// ergonomic than these — every consumer would need a null-check on
// every field. The generated file still exists and is real (wired into
// the Makefile, run it to see current drift), it's just not what the
// app imports. Keep these in sync with the Go structs they name in each
// comment.

// tenancy.Role — note read_only uses an underscore, not a hyphen. These
// are the five system roles seeded by the RBAC model review's
// Phase 1. Phase 4 added tenant-custom roles on top of this fixed set —
// see RoleRecord below — but a membership/token's display role stays one
// of these five strings for a system role, or a custom role's own name
// for a custom one (both are just `Role.Name` server-side — see
// api.tenantUserResponse's doc).
export type Role =
  "admin" | "security_manager" | "member" | "read_only" | "auditor";

export const ROLES: Role[] = [
  "admin",
  "security_manager",
  "member",
  "read_only",
  "auditor",
];

export const ROLE_LABELS: Record<Role, string> = {
  admin: "Admin: full tenant config",
  security_manager: "Security manager: governance overrides and SBOM retry",
  member: "Member: day-to-day use, can self-serve a token",
  read_only: "Read-only: view everything, change nothing",
  auditor: "Auditor: compliance visibility, including governance history",
};

// api.meResponse
export interface Me {
  user_id: string;
  // Plain string, not Role — display-only (the Avatar tooltip); a
  // custom-role principal's own role here is that role's name, not one
  // of the fixed five. Gate real UI on permissions below, not this.
  role: string;
  // This principal's resolved permission set (internal/auth.Principal.
  // Permissions, sorted) — gate nav items/action buttons on membership
  // here, e.g. `me.permissions.includes("governance:read")`, not on
  // `role` above: a tenant's own custom role shows exactly what its
  // bundle actually grants, the same way the server enforces it, rather
  // than only ever matching one of the five system role names.
  permissions: string[];
  tenant: { id: string; name: string; slug: string; max_upstreams: number };
  organization: { id: string; name: string };
  // Display-only, resolved from whichever login mechanism provisioned
  // this user (GitHub OAuth, enterprise SSO) — see api.Deps.Profile.
  // Absent (not just "") for a principal with no login on file, e.g. a
  // machine token — fall back to initials in that case.
  login?: string;
  name?: string;
  avatar_url?: string;
}

// org.Organization
export interface Organization {
  id: string;
  name: string;
  max_tenants: number;
  settings?: Record<string, unknown>;
  created_at: string;
}

// tenancy.Tenant
export interface Tenant {
  id: string;
  organization_id: string;
  name: string;
  slug: string;
  max_upstreams: number;
  settings?: Record<string, unknown>;
  created_at: string;
}

// api.tenantUserResponse (tenancy.User + resolved role). role is a plain
// string, not the fixed Role union: tenancy.Membership.Role is itself
// just a string type server-side, and since Phase 4 it can name either
// one of the five system roles or one of this tenant's own custom roles
// — see validateRoleName's doc. Empty for a user created but not yet
// assigned a role.
export interface TenantUser {
  id: string;
  tenant_id: string;
  email: string;
  created_at: string;
  role: string;
  // The later of their most recent browser session and API token
  // activity (internal/api's listTenantUsersHandler) — omitted, not an
  // empty string, for a user who's never done either.
  last_active_at?: string;
}

// tenancy.Invite — a pending pre-authorization of a GitHub login,
// consumed on that login's first "Sign in with GitHub" (see
// internal/githubauth's provision()). role is a plain string for the
// same reason TenantUser.role is. invited_by is the inviting user's id,
// omitted if they were later removed.
export interface Invite {
  id: string;
  tenant_id: string;
  github_login: string;
  role: string;
  invited_by?: string;
  expires_at: string;
  created_at: string;
}

// tenancy.OrgMember — one distinct person (by email) with a User row in
// at least one of the organization's tenants, backing the "add an
// existing org member to this tenant" picker on the tenant management
// screen. OSS/Core, not to be confused with OrgMembership below (the
// enterprise-only org-level Owner/Auditor/Viewer role system) — this is
// just "which tenants does this email already have a tenant-scoped
// account in, and at what role."
export interface OrgMember {
  email: string;
  tenants: OrgMemberTenant[];
}

// tenancy.OrgMemberTenant — role is "" for a User row created but never
// assigned one, same convention as TenantUser.role.
export interface OrgMemberTenant {
  tenant_id: string;
  tenant_name: string;
  user_id: string;
  role: string;
}

// auth.Token — plaintext is only ever present exactly once, on the
// create response. role is a plain string for the same reason
// TenantUser.role is — see its doc.
export interface Token {
  id: string;
  tenant_id: string;
  name: string;
  role: string;
  plaintext?: string;
  created_at: string;
  last_used_at?: string;
  // Absent for a token that never expires (no token_max_lifetime_days
  // policy applied when it was issued).
  expires_at?: string;
  // The attributed tenancy.User.ID — absent for a token with no
  // attributed user (the bootstrap admin token). Resolve to a display
  // name/email client-side (the tenant's user list is already fetched
  // for the create-token "attribute to" picker) rather than expecting
  // the API to have joined one in.
  created_by?: string;
}

// api.myTokenResponse — auth.Token plus the tenant name it belongs to,
// resolved server-side (internal/api's listMyTokensHandler) so the
// Account screen never needs a client-side join, or any fallback to a
// raw tenant_id, to label a token minted under a sibling tenant of the
// caller's own organization.
export interface MyToken extends Token {
  tenant_name: string;
}

// meSessionResponse (internal/api/me_self_service.go) — one browser
// session for the Account screen's "Active sessions" card. user_agent/ip
// are the raw values the session was created with — no server-side
// geolocation exists, so the screen renders them as-is rather than
// inventing a city/country the wireframe shows.
export interface MySession {
  id: string;
  user_agent: string;
  ip: string;
  created_at: string;
  last_seen_at: string;
  is_current: boolean;
}

// myActivityRow (internal/api/me_self_service.go) — one row of the
// caller's own recent audit-trail activity, for the Account screen's
// Activity tab. No actor field: every row is already known to be the
// caller's own. tenant_name/artifact/detail are omitted server-side
// when empty, same "omitempty" convention as everywhere else.
export interface MyActivityEvent {
  action: string;
  artifact?: string;
  detail?: string;
  tenant_name?: string;
  created_at: string;
}

// myActivityMeta (internal/api/me_self_service.go) — next_cursor/
// has_more follow the same shape every cursor-paginated list uses,
// plus available_actions: every distinct action value the caller's
// own activity currently holds (given whatever from/to is active),
// which the Activity tab's action filter renders its options from —
// never a hardcoded list, so it can't drift out of sync with the
// backend (including enterprise-only actions on a licensed org).
export interface MyActivityMeta {
  next_cursor?: string;
  has_more: boolean;
  available_actions: string[];
}

// auditEventRow (internal/api/audit_events.go) — one row of the org-wide
// Activity feed (GET .../organizations/{org_id}/activity), the
// aggregate of every tenant-scoped event across every tenant of the
// organization plus its own organization-scoped events. Unlike
// MyActivityEvent (the self-service /me/activity feed, which resolves
// tenant_name server-side since it never needs the raw id), this carries
// the raw actor/tenant_id/organization_id: the org-wide screen already
// fetches the org's tenant list for its own tenant filter, so it joins
// tenant_id -> name client-side rather than duplicating that lookup
// server-side for every row of every page.
export interface OrgActivityEvent {
  actor: string;
  action: string;
  artifact?: string;
  detail?: string;
  tenant_id?: string;
  organization_id?: string;
  created_at: string;
}

// orgActivityMeta (internal/api/audit_events.go) — same shape as
// MyActivityMeta, for the org-wide feed above.
export interface OrgActivityMeta {
  next_cursor?: string;
  has_more: boolean;
  available_actions: string[];
}

// upstream.Upstream — ecosystem is always "docker" or "helm"; every
// other ecosystem has a fixed public upstream, no row here. See
// createUpstreamHandler's doc.
export type OCIEcosystem = "docker" | "helm";

// upstreamHealthResponse — a rolling success/failure rate derived
// passively from real traffic (never an active probe — see
// internal/health's package doc), over the trailing WindowSecs. "unknown"
// means fewer than health.MinSamples requests have gone through in that
// window, not that anything is wrong.
export type UpstreamHealthStatus = "ok" | "degraded" | "down" | "unknown";

export interface UpstreamHealth {
  status: UpstreamHealthStatus;
  successes: number;
  failures: number;
  window_secs: number;
}

export interface Upstream {
  id: string;
  tenant_id: string;
  name: string;
  hostname: string;
  upstream_host: string;
  ecosystem: OCIEcosystem;
  created_at: string;
  // Absent only if no health tracker is configured on the server at all
  // (shouldn't happen in a real deployment) — otherwise always present,
  // "unknown" standing in for "not enough traffic yet".
  health?: UpstreamHealth;
}

// aptupstream.Upstream — a tenant-configured apt repository upstream,
// addressed by a per-tenant Slug (GET /apt/{slug}/...) rather than a
// globally-unique hostname the way Upstream (OCI) is — see
// internal/aptupstream's package doc for why apt doesn't share OCI's
// literal-hostname-addressing constraint.
export interface AptUpstream {
  id: string;
  tenant_id: string;
  name: string;
  slug: string;
  upstream_base: string;
  created_at: string;
}

// composerupstream.Upstream / rpmupstream.Upstream — slug-addressed like
// AptUpstream (GET /composer/{slug}/..., /rpm/{slug}/...), plus a kind:
// "mirror" pulls through upstream_base, "published" is a self-hosted repo
// (enterprise) whose upstream_base is stored but never read.
export type SlugUpstreamKind = "mirror" | "published";

export interface KindedSlugUpstream {
  id: string;
  tenant_id: string;
  name: string;
  slug: string;
  upstream_base: string;
  kind: SlugUpstreamKind;
  created_at: string;
}

export type KindedSlugEcosystem = "composer" | "rpm";

// enterprise/upstreamaccess.AllowlistEntry/TokenScope — per-upstream IP
// allowlist / token-scope restrictions. Docker/Helm mirrors only
// (upstream_id references oci_upstreams — see that package's migration
// doc), not every credentialed ecosystem the wireframe's own picker
// draws; RegistryAccess.dc.html's port scopes this to what the real
// backend actually enforces. The whole route family 404s outright on an
// OSS build (enterprise/upstreamaccess is //go:build enterprise).
export interface AllowlistEntry {
  upstream_id: string;
  cidr: string;
}

export interface TokenScope {
  upstream_id: string;
  token_id: string;
}

// enterprise/netallowlist.Entry's wire-safe view — an organization-
// configured exception to the default private-network SSRF block. See
// the private network allowlist design. Self-hosted only: the whole
// route family behaves as if unlicensed on kurra's own SaaS build,
// regardless of subscription tier (enterprise/saas.Checker.HasFeature's
// own unconditional override) — same "route exists, license doesn't"
// posture as every other enterprise-gated route, not a 404.
export interface NetworkAllowlistEntry {
  id: string;
  organization_id: string;
  prefix: string;
  description: string;
  created_by: string;
  created_at: string;
}

// enterprise/workloadidentity.TrustPolicy's wire-safe view — an
// organization's statement of which CI workload (a GitHub Actions
// workflow's repository/ref/environment claims, matched most-specific-
// first) may exchange its own platform-issued identity token for a
// kurra token, and which tenant/role it gets. See
// the workload identity design. repository/ref accept an exact
// string or a glob ("*"/"?", never crossing a "/"); environment is
// exact-match only, empty meaning unconstrained for all three.
export interface WorkloadIdentityTrustPolicy {
  id: string;
  organization_id: string;
  provider: string;
  repository: string;
  ref: string;
  environment: string;
  tenant_id: string;
  role: Role;
  created_by: string;
  created_at: string;
}

// credentialedEcosystems in internal/api/admin.go — every ecosystem a
// Credential can apply to. Terraform is deliberately excluded.
export type CredentialedEcosystem =
  | "npm"
  | "pypi"
  | "nuget"
  | "go"
  | "cargo"
  | "maven"
  | "docker"
  | "helm"
  | "apt"
  | "composer"
  | "rpm"
  | "rubygems";

export const CREDENTIALED_ECOSYSTEMS: CredentialedEcosystem[] = [
  "npm",
  "pypi",
  "nuget",
  "go",
  "cargo",
  "maven",
  "docker",
  "helm",
  "apt",
  "composer",
  "rpm",
  "rubygems",
];

// The 12 ecosystems the package browser's `ecosystem:` search qualifier
// (lib/search-query.ts) actually matches against — CREDENTIALED_ECOSYSTEMS
// minus apt (not browsable/searchable the same way) plus terraform (its
// own provider-mirror protocol, no credential record). Shared by
// package-browser.tsx, sign-in.tsx, and global-search.tsx's qualifier
// suggestions so the list isn't maintained in three places.
export const PACKAGE_SEARCH_ECOSYSTEMS = [
  "cargo",
  "composer",
  "docker",
  "go",
  "helm",
  "maven",
  "npm",
  "nuget",
  "pypi",
  "rpm",
  "rubygems",
  "terraform",
] as const;

// The fixed default upstream host each non-OCI ecosystem's
// registry.Adapter hardcodes today (internal/registry/<eco>/<eco>.go's
// defaultUpstream constant) — docker/helm have no fixed default at all,
// since a mirror upstream is provisioned per hostname instead (see
// Upstreams.tsx). None of these six are overridable from the web console
// yet (npm has a real per-tenant override, but it lives in tenant
// Settings, not here — see internal/tenancy.NpmUpstreamSettingsKey), so
// this is display-only until that changes.
export const DEFAULT_UPSTREAM_HOSTS: Partial<
  Record<CredentialedEcosystem, string>
> = {
  npm: "registry.npmjs.org",
  pypi: "pypi.org",
  nuget: "api.nuget.org",
  go: "proxy.golang.org",
  cargo: "crates.io",
  maven: "repo1.maven.org",
  rubygems: "rubygems.org",
};

export type CredentialScheme = "bearer" | "basic" | "raw";

// credential.Credential
export interface Credential {
  id: string;
  tenant_id: string;
  ecosystem: CredentialedEcosystem;
  upstream_id?: string;
  scheme: CredentialScheme;
  username?: string;
  created_at: string;
}

// bucket.AuthMode — "assume_role" (real AWS, cross-account STS, no
// long-lived secret) or "static" (any S3-compatible endpoint —
// MinIO/RustFS/real AWS — with a long-lived access key, for an operator
// with no AWS account at all).
export type BucketAuthMode = "assume_role" | "static";

// bucketResponse (bucket.Bucket +, for auth_mode assume_role, the two
// IAM policy documents). role_arn/external_id apply only to assume_role;
// endpoint/force_path_style/access_key_id apply only to static (the
// paired secret is write-only — never returned, see PutBucketRequest).
export interface Bucket {
  tenant_id: string;
  bucket: string;
  region: string;
  auth_mode: BucketAuthMode;
  endpoint?: string;
  force_path_style?: boolean;
  role_arn?: string;
  external_id?: string;
  access_key_id?: string;
  created_at: string;
  trust_policy?: string;
  bucket_policy?: string;
}

// api.putBucketRequest
export interface PutBucketRequest {
  bucket: string;
  region: string;
  auth_mode: BucketAuthMode;
  endpoint?: string;
  force_path_style?: boolean;
  role_arn?: string;
  access_key_id?: string;
  secret_access_key?: string;
}

// api.bucketTestConnectionResponse — a real AssumeRole + a cheap S3
// call against the tenant's already-saved bucket, never a client-
// supplied one (see bucketTestConnectionHandler's own doc on why:
// kurra can only correctly assume a role whose trust policy already
// references a real, persisted ExternalID). ok:false is a real,
// expected outcome (the caller's own AWS setup is wrong), not an HTTP
// error — reason is the underlying AWS SDK error text.
export interface BucketTestConnectionResponse {
  ok: boolean;
  reason?: string;
}

// DefaultStorageInfo — the deployment's own default blob store, what a
// tenant with no bucket of their own falls back to. kind is always "s3"
// — kurra has no other storage backend.
export interface DefaultStorageInfo {
  kind: "s3";
  bucket?: string;
  endpoint?: string;
  region?: string;
}

// usage.Counters
export interface UsageCounters {
  ecosystem: string;
  request_count: number;
  cache_hit_count: number;
  bytes_served: number;
}

// entitlementsResponse
export interface Entitlements {
  max_tenants: number;
  max_upstreams: number;
  sso: boolean;
  advanced_rbac: boolean;
  artifact_governance: boolean;
  sbom: boolean;
  custom_roles: boolean;
  typosquat_detection: boolean;
  advisory_quarantine: boolean;
  osv_proactive_sync: boolean;
  private_registry: boolean;
  distributed_runtime: boolean;
  slsa_provenance: boolean;
  private_network_allowlist: boolean;
  audit_export: boolean;
  workload_identity: boolean;
}

// enterprise/saas.planResponse — one purchasable plan (GET
// .../billing/plans). Only exists on a "saas"-tagged build (kurra's own
// hosted product) — every self-hosted deployment (OSS or licensed
// enterprise) 404s this route entirely, since there's no Stripe
// integration to list plans from. features are raw entitlement.Feature
// strings — the exact same vocabulary Entitlements' own boolean keys
// use, so both render through the same FEATURE_CATALOG
// (lib/entitlements.ts). display_price is operator-authored text (e.g.
// "$199 / month"), never a real Stripe amount this backend never reads —
// absent entirely for a plan with no fixed price to show (a Contact-
// sales tier).
export interface Plan {
  price_id: string;
  plan_id: string;
  features: string[];
  max_tenants: number;
  max_upstreams: number;
  display_price?: string;
}

// enterprise/saas.subscriptionResponse — the organization's current
// plan (GET .../billing/subscription), the read route
// Billing.dc.html's own gap-note flagged as missing: listing what's
// purchasable and starting a purchase already existed, but nothing
// answered "what is this org on right now." plan_id "" means no
// subscription row exists at all — the console's own synthetic Free
// tier, never a real catalog entry (there's no $0 Stripe price for it).
export interface Subscription {
  plan_id: string;
  features: string[];
  max_tenants: number;
  max_upstreams: number;
  status?: string;
}

// rbac.PermissionInfo — one GET /permissions catalog entry. Available to
// any authenticated principal regardless of license (decision 9), since
// the web console renders the full catalog even in a custom-roles
// upsell panel.
export interface PermissionInfo {
  key: string;
  description: string;
}

// enterprise/customroles's roleResponse (rbac.Role + its permission
// bundle) — GET/POST/PUT .../tenants/{id}/roles. Named RoleRecord, not
// Role, to keep this distinct from the fixed five-value Role string type
// above: a RoleRecord is either one of those five system roles
// (is_system true, tenant_id omitted) or one of this tenant's own
// Phase 4 custom roles (is_system false, tenant_id set). tenant_id is
// omitted (not null) for a system role, per contributing/api.md §6.
export interface RoleRecord {
  id: string;
  tenant_id?: string;
  name: string;
  description?: string;
  is_system: boolean;
  permissions: string[];
  created_at: string;
  updated_at: string;
}

// api.packageQueryFilter's query params (internal/api/artifacts.go) — one
// plain snake_case field per catalog.ListFilter field, not a raw search
// string. The package browser's "key:value"/"-key:value" syntax is parsed
// into this shape client-side (see lib/search-query.ts) before being sent;
// api.tenants.artifacts also accepts it directly for callers that already
// know exactly what they want to filter on.
//
// Every field is a comma-separated OR list on the wire except the
// min_/max_/*_after/*_before ranges, which take one value each. "not_"
// fields exclude (AND-NOT) rather than match.
export interface PackageSearchParams {
  ecosystem?: string;
  not_ecosystem?: string;
  name?: string;
  not_name?: string;
  version?: string;
  not_version?: string;
  platform?: string;
  not_platform?: string;
  path?: string;
  not_path?: string;
  // upstream matches the tenant's configured upstream name — only
  // meaningful for docker/helm, the only ecosystems with a real upstream
  // (see internal/upstream's doc); a no-op filter elsewhere for now.
  upstream?: string;
  not_upstream?: string;
  sha256?: string;
  sha1?: string;
  sha?: string;
  min_size_bytes?: number;
  max_size_bytes?: number;
  min_download_count?: number;
  max_download_count?: number;
  // *_after/*_before are RFC3339 timestamps.
  cached_after?: string;
  cached_before?: string;
  accessed_after?: string;
  accessed_before?: string;
  limit?: number;
}

// api.packageSummary — one browse/search-page row: one per (ecosystem,
// name) regardless of how many versions are cached under it. See
// ArtifactSummary for the exploded per-version shape the detail page's
// version selector uses.
export interface PackageSummary {
  ecosystem: string;
  name: string;
  version_count: number;
  last_accessed_at: string;
  download_count: number;
}

// api.artifactSummary — one exploded per-version row (from
// .../artifacts/versions), and the shape ArtifactDetail extends. platform
// is a human-readable OS/arch label ("linux_amd64") set only by an
// ecosystem whose protocol hands kurra a real OS/arch dimension —
// Terraform's provider archives today (see
// internal/registry/registry.go's Artifact.Platform doc) — where more
// than one cached row can share ecosystem/name/version and differ only
// by platform. Absent for every other ecosystem.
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
}

// api.listArtifactsMeta
export interface ListArtifactsMeta {
  next_cursor?: string;
  has_more: boolean;
}

// api.checksums
export interface Checksums {
  sha256: string;
  sha1: string;
  sri: string;
}

// api.notAvailable — CVE scanning has no backend yet (the product scope doc
// Phase 2/3); this is the honest "not yet built" shape vulnerabilities
// always carries, not fabricated data. attestations used to be this
// shape unconditionally too, but a Terraform provider archive now has a
// real backend — see AttestationStatus below.
export interface NotAvailable {
  status: "not_available";
  reason: string;
}

// api.signingKey — the public identity of the PGP key that verified a
// signature, mirroring internal/registry/terraform.SigningKeyInfo.
// name/email come from the key's primary user ID and are absent if it
// has none; expires_at is absent for a key with no expiration set.
export interface SigningKey {
  key_id: string;
  fingerprint: string;
  name?: string;
  email?: string;
  created_at: string;
  expires_at?: string;
}

// api.attestationStatus's "not_available" shape — no real verification
// backend has anything to say for this artifact (every ecosystem kurra
// hasn't wired one for, or a row cached before this feature existed).
export interface AttestationNotAvailable {
  kind: "not_available";
  status: "not_available";
  reason: string;
}

// api.attestationStatus's Terraform shape — a provider archive kurra has
// checked against its SHA256SUMS + GPG signature (internal/registry/
// terraform's package doc). Always "verified": a GPG check either finds
// and verifies the signature or reports not_available, never a "failed"
// state of its own. reason is human-readable text naming the signing key
// fingerprint, not machine-parsed (verified_at used to be baked into this
// same string and regex-scraped back out client-side — now its own real
// field). signing_key is that same key's public identity, for display
// alongside the reason text.
export interface TerraformGPGSignatureAttestation {
  kind: "terraform_gpg_signature";
  status: "verified";
  reason: string;
  verified_at: string;
  signing_key?: SigningKey;
}

// api.slsaProvenanceDetail — populated only alongside a "verified"
// SLSAProvenanceAttestation. Builder/source fields come from the
// Sigstore bundle's Fulcio certificate + in-toto predicate, never from
// anything the publisher merely claimed — see
// the SLSA attestation design.
export interface SLSAProvenanceDetail {
  predicate_type: string;
  builder_id: string;
  source_repository?: string;
  source_ref?: string;
  workflow_ref?: string;
  run_invocation_uri?: string;
  trust_root: string;
}

// api.attestationStatus's SLSA shape — a tenant-supplied Sigstore bundle
// (from `npm publish --provenance` today, verified inline against the
// self-published tarball's own digest) for a self-produced artifact,
// distinct from Terraform's proxied-provider check above. Unlike
// Terraform, a "failed" attestation is a real, persisted outcome — a bad
// or tampered bundle someone tried to attach — not just "nothing to
// show," so reason/verified_at stay meaningful on both statuses; slsa is
// only ever set once status is "verified".
export interface SLSAProvenanceAttestation {
  kind: "slsa_provenance";
  status: "verified" | "failed";
  reason: string;
  verified_at?: string;
  slsa?: SLSAProvenanceDetail;
}

// attestations is AttestationNotAvailable for every ecosystem kurra has
// no verification backend for; otherwise whichever real backend actually
// produced this result — see attestationStatus's own doc
// (internal/api/artifacts.go) for why Kind, not a bare status check,
// is what a caller should switch on.
export type AttestationStatus =
  | AttestationNotAvailable
  | TerraformGPGSignatureAttestation
  | SLSAProvenanceAttestation;

// api.governanceStatus — mirrors policy.Verdict; "allow" is every
// artifact's status on an OSS/unlicensed build, since
// api.Deps.Blocklist is nil there. source distinguishes "manual" (a real
// artifactgovernance override row exists — Clear/Escalate act on
// something) from "automated" (an automated checker like
// advisoryquarantine decided this, no override row to clear) from
// "allow" (no override, no automated checker either) — absent only on an
// OSS build with no Blocklist configured at all.
export interface GovernanceStatus {
  decision: "allow" | "block" | "quarantine";
  reasons?: string[];
  source?: "manual" | "automated" | "allow";
}

// api.advisoryDetail — one npm advisory, read straight off the cached
// raw npm advisory JSON kurra already has (no new upstream data, just
// the first time it's serialized back to a client).
export interface AdvisoryDetail {
  id: string;
  title: string;
  severity: "info" | "low" | "moderate" | "high" | "critical";
  url: string;
}

// api.vulnerabilityStatus — a discriminated union, not a bare list,
// because "confirmed zero advisories" (checked, empty array) and "never
// checked" are different facts worth showing differently. npm reads its
// own separate advisory system; cargo/go/maven/nuget are backed by the
// generic, OSS-core OSV engine (internal/osv) once that ecosystem's
// proactive sync — an enterprise-only capability — has completed at
// least once, so an OSS build normally still reports not_checked for
// them, honestly, rather than a fabricated "clean." docker/helm/
// terraform (no OSV ecosystem of their own) and pypi (no real per-row
// Version yet — see PackagePyPI.dc.html's note) always report
// not_available. See internal/api/vulnerability_status.go for the exact
// split. OSS-tier and ungated regardless of ecosystem — see
// docs/npm/README.md's advisory-quarantine section on why raw advisory
// data and the enterprise-gated computed verdict (GovernanceStatus) are
// kept deliberately separate.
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

// api.reputationStatus — see the reputation verdict plan.
// Deliberately not GovernanceStatus reused: Governance is a persisted,
// admin-authored decision; reputation/typosquat is a live, unreviewed
// heuristic guess with no persisted row and no override path.
// not_available/error cover "nothing was really evaluated" (no checker
// wired, org not licensed, ecosystem has no popularity seed data, or a
// transient check error) — deliberately never collapsed into a silent
// "allow" the way GovernanceStatus's own nil-Blocklist default is.
// reasons (when present) is already redacted server-side to a generic
// category string — enterprise/typosquat's exact match reason (edit
// distance, algorithm, matched candidate) never reaches this client.
export interface ReputationNotAvailable {
  status: "not_available" | "error";
  reason: string;
}

export interface ReputationEvaluated {
  status: "evaluated";
  decision: "allow" | "block" | "quarantine";
  reasons?: string[];
  source: "automated_detector";
}

export type ReputationStatus = ReputationNotAvailable | ReputationEvaluated;

// api.artifactDetail. reputation is absent (not merely null) for a
// caller without governance:read — see lookupArtifactHandler.
export interface ArtifactDetail extends ArtifactSummary {
  checksums: Checksums;
  vulnerabilities: VulnerabilityStatus;
  attestations: AttestationStatus;
  governance: GovernanceStatus;
  reputation?: ReputationStatus;
}

// api.artifactDownloadResponse — status "ok" carries a presigned GET url
// (expires_at is when it stops working); "not_available" means this
// tenant's resolved storage backend can't presign (no S3-compatible
// bucket configured) or the blob has since been evicted from storage —
// still a 200, see the handler's doc — with reason explaining which.
export type ArtifactDownload =
  | { status: "ok"; url: string; expires_at: string }
  | { status: "not_available"; reason: string };

// --- Enterprise-only: enterprise/sbom (docker/helm SBOM generation) ---
// Same posture as GovernanceOverride above: these routes only exist on a
// licensed enterprise build — see EnterprisePanel.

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

export type SBOMDownload =
  | { status: "ok"; url: string; expires_at: string }
  | { status: "not_available"; reason: string };

// api.ociTagSummary — one known tag for an OCI (docker/helm) repo, from
// internal/ociimage. Distinct from ArtifactSummary: a tag-addressed pull
// is never cached (see internal/api/oci.go), so most real-world images
// (`docker pull foo:latest`) have a tag here with no matching
// ArtifactSummary row at all.
export interface OCIImageTag {
  tag: string;
  manifest_digest: string;
  media_type: string;
  resolved_at: string;
}

// api.ociManifestEntrySummary — one descriptor a manifest/index
// references: its config blob, one filesystem layer, or — role
// "manifest" — one child manifest of a multi-arch index, in which case
// platform is set and digest/size_bytes/media_type describe that child
// manifest itself, not a layer.
export interface OCIManifestEntry {
  role: "config" | "layer" | "manifest";
  position: number;
  digest: string;
  media_type: string;
  size_bytes: number;
  platform?: string;
}

// api.ociImageHistoryEntrySummary — one entry of an image config blob's
// own "history" array, extracted the first time kurra downloaded that
// config blob from upstream (internal/api/oci_image_history.go). Ordered
// by position; empty_layer entries (ENV/CMD/LABEL/... — anything that
// didn't produce a filesystem layer) have no corresponding
// OCIManifestEntry — see PackageDetail's layerHistoryByPosition for how
// the two get zipped back together.
export interface OCIImageHistoryEntry {
  position: number;
  created: string;
  created_by: string;
  author: string;
  comment: string;
  empty_layer: boolean;
}

// api.ociChartMaintainerSummary/ociChartDependencySummary — straight off
// a Helm chart's Chart.yaml, see ChartMetadata below.
export interface ChartMaintainer {
  name: string;
  email: string;
}

export interface ChartDependency {
  name: string;
  version: string;
  repository: string;
}

// api.ociChartMetadataSummary — a Helm chart's Chart.yaml-derived fields,
// extracted from its manifest's config blob the first time kurra
// downloaded it from upstream (internal/api/oci_helm_chart_metadata.go) —
// history's counterpart for the helm ecosystem, see OCIImageHistoryEntry
// above.
export interface ChartMetadata {
  version: string;
  app_version: string;
  description: string;
  maintainers: ChartMaintainer[];
  dependencies: ChartDependency[];
}

// --- Enterprise-only: artifactgovernance.Override (overrideResponse) ---
// Manual "denylist"/"isolate" admin overrides — see EnterprisePanel's
// doc on OrgMembership/SSOConnection above for the same posture: this
// route only exists on a licensed enterprise build.

export type GovernanceDecision = "block" | "quarantine";

export interface GovernanceOverride {
  ecosystem: string;
  name: string;
  version?: string; // absent = every version
  decision: GovernanceDecision;
  reason?: string;
  set_by?: string;
  set_at: string;
}

// api.securityAdvisoryRow — one row of the tenant-wide Security
// advisories list. ecosystem is carried explicitly (not hardcoded to
// "npm") even though npm is the only ecosystem with any data today.
// decision is absent when the caller's organization isn't licensed for
// advisory_quarantine (or the backend has no Blocklist checker
// configured at all) — "not evaluated," never a silent "allow" — same
// nil-field-when-unlicensed pattern ArtifactDetail.reputation already
// uses.
export interface SecurityAdvisoryRow {
  ecosystem: string;
  name: string;
  version: string;
  worst_severity: string;
  advisory_count: number;
  checked_at: string;
  decision?: "allow" | "block" | "quarantine";
}

// enterprise/advisoryquarantine.verdictResponse — one tenant's computed
// advisory-quarantine verdict, including which exact advisory ids
// matched. Enterprise-only; see useAdvisoryQuarantineVerdicts.
export interface AdvisoryQuarantineVerdict {
  ecosystem: string;
  name: string;
  version: string;
  decision: "allow" | "block" | "quarantine";
  reasons?: string[];
  matched_advisory_ids?: string[];
  evaluated_at: string;
}

// The map[string]any settings bag tenants/orgs both use — see
// tenancy.EffectiveSettings.
export type SettingsMap = Record<string, unknown>;

// --- Enterprise-only: orgrbac.Membership / sso.Connection ---
// Both structs (enterprise/orgrbac/orgrbac.go, enterprise/sso/sso.go) now
// carry full json:"snake_case" tags and their list routes wrap in
// {"data": [...]}, same as every OSS response — brought into
// contributing/api.md compliance in enterprise commit f3291f0. These
// routes only exist on an enterprise-tagged build with enterprise/orgrbac
// + enterprise/sso wired in (see cmd/kurra/orgaccess_enterprise.go,
// sso_enterprise.go); on an OSS build or an unlicensed org they 404 / are
// never reached, matching Entitlements' advanced_rbac/sso flags.

// "viewer", not "member" — see the role naming fix:
// the wire value "member" used to mean an org-scope read-only tier here
// while also meaning a genuine tenant-scope write role (Role's own
// "member"), an ambiguous collision renamed away from rather than kept.
export type OrgRole = "owner" | "auditor" | "viewer";

export interface OrgMembership {
  user_id: string;
  organization_id: string;
  role: OrgRole;
  created_at: string;
}

export type SSOProtocol = "oidc" | "saml";

export interface SSOConnection {
  id: string;
  organization_id: string;
  protocol: SSOProtocol;
  default_tenant_id: string;
  // Plain string, not Role — createConnectionHandler resolves it via
  // ValidateRoleName, same as TenantUser.role/Token.role, so it can name
  // either a system role or one of default_tenant_id's own custom roles.
  default_role: string;
  oidc_issuer?: string;
  oidc_client_id?: string;
  // oidc_client_secret is never echoed back by the API — always absent
  // (omitempty) in a response.
  oidc_client_secret?: string;
  saml_idp_sso_url?: string;
  saml_idp_entity_id?: string;
  saml_idp_cert_pem?: string;
  saml_sp_entity_id?: string;
  created_at: string;
}
