// Response shapes the shell reads, copied from web/src/lib/types.ts (which mirrors internal/api's handlers).

// GET /api/v1/organizations -> {"data": Organization[]}
export interface Organization {
  id: string;
  name: string;
  max_tenants: number;
  created_at: string;
}

// GET /api/v1/organizations/{org}/tenants/mine -> {"data": Tenant[]}
export interface Tenant {
  id: string;
  organization_id: string;
  name: string;
  slug: string;
  max_upstreams: number;
  created_at: string;
  /** Organization tenant list only, and only on a server that counts: people with an account in the tenant. */
  member_count?: number;
  /** Registries that are not removed (same list and server as `member_count`). */
  registry_count?: number;
  /** Tokens that are neither revoked nor expired (same list and server as `member_count`). */
  token_count?: number;
  /** Set on a removed tenant, listed with `include_deleted=true`. */
  deleted_at?: string;
}

/** `oss`, `enterprise` (self-hosted with the enterprise code) or `saas` (the hosted service). */
export type Edition = "oss" | "enterprise" | "saas";

// GET /api/v1/organizations/{org}/entitlements, or the tenant's view GET /api/v1/tenants/{tenant}/entitlements: the
// same flags and max_upstreams, without the organization's tenant and seat fields.
export interface Entitlements {
  /**
   * The build serving the API: tells a feature that is not licensed from one this edition cannot offer. Organization
   * route only, and only on a server that sends it (absent means unknown: nothing is hidden for the edition).
   */
  edition?: Edition;
  /** Organization route only. */
  max_tenants?: number;
  max_upstreams: number;
  /** Organization route only: the seat limit; 0 means unlimited. */
  max_members?: number;
  /** Organization route only: seats in use, members plus live invites. */
  member_count?: number;
  sso: boolean;
  advanced_rbac: boolean;
  artifact_governance: boolean;
  sbom: boolean;
  custom_roles: boolean;
  typosquat_detection: boolean;
  minimum_age: boolean;
  registry_signatures: boolean;
  advisory_block: boolean;
  osv_proactive_sync: boolean;
  private_registry: boolean;
  distributed_runtime: boolean;
  slsa_provenance: boolean;
  private_network_allowlist: boolean;
  audit_export: boolean;
  workload_identity: boolean;
  /** Creating a hosted registry (kurra as the origin of the tenant's own packages). */
  hosted_registry: boolean;
}

// Cursor-list envelope meta (contributing/api.md section 9).
export interface ListMeta {
  next_cursor?: string;
  has_more: boolean;
}

// The count endpoints only need the rows to exist: ids are enough.
export interface IdRow {
  id: string;
}

// GET /api/v1/tenants/{tenant}/artifacts/governance -> {"data": GovernanceOverride[]}
export type GovernanceDecision = "block" | "allow";
export interface GovernanceOverride {
  ecosystem: string;
  name: string;
  version?: string;
  decision: GovernanceDecision;
  reason?: string;
  /** The setter's user id (an older server sends only this, and it is the same value as `set_by_id`). */
  set_by?: string;
  /** Additive, newer servers: who set it, as an id and a display name. Absent for an automated entry. */
  set_by_id?: string;
  set_by_name?: string;
  set_at: string;
  /** "allow" exceptions only: which checks it covers (absent means all). */
  scope?:
    | "all"
    | "advisory"
    | "license"
    | "min_age"
    | "reputation"
    | "signature"
    | "attestation";
  /** With scope "advisory": the advisories accepted; a later one blocks again. Empty accepts any. */
  accepted_advisory_ids?: string[];
  expires_at?: string;
}

/** An `allow` override: it lets a blocked package through. */
export type GovernanceException = GovernanceOverride & { decision: "allow" };

/** A `block` override: a person refused the package (or every version of it). */
export type GovernanceBlock = GovernanceOverride & { decision: "block" };

/** `meta` of the governance list. A server without the filtered/paged list sends none of it (or no `meta` at all). */
export interface GovernanceListMeta {
  /** Rows matching the filters, whatever the cursor and limit. */
  total?: number;
  has_more?: boolean;
  next_cursor?: string;
  /** True when `POST .../artifacts/governance/batch` exists. */
  batch?: boolean;
}

// POST /api/v1/tenants/{tenant}/sessions
export interface TenantSession {
  tenant_id: string;
  expires_at: string;
}

// The shell's counts. `undefined` means unknown (not loaded, not permitted, or not countable): the menu omits it.
export interface ShellCounts {
  /** Active mirrors. */
  mirrors?: number;
  /** Active hosted registries. */
  hosted?: number;
  credentials?: number;
  members?: number;
  tokens?: number;
  tenants?: number;
}
