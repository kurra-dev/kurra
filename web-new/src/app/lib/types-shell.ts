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
}

// GET /api/v1/organizations/{org}/entitlements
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
export type GovernanceDecision = "block" | "quarantine";
export interface GovernanceOverride {
  ecosystem: string;
  name: string;
  version?: string;
  decision: GovernanceDecision;
  reason?: string;
  set_by?: string;
  set_at: string;
}

// POST /api/v1/tenants/{tenant}/sessions
export interface TenantSession {
  tenant_id: string;
  expires_at: string;
}

// The shell's counts. `undefined` means unknown (not loaded, not permitted, or not countable): the menu omits it.
export interface ShellCounts {
  upstreams?: number;
  credentials?: number;
  members?: number;
  tokens?: number;
  tenants?: number;
  /** Isolated (quarantined) overrides awaiting review. */
  governance?: number;
}
