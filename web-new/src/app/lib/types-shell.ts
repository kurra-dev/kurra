// Response shapes the shell reads (internal/api's handlers), from the generated schema.
import type { Schema } from "./api-types";

// GET /api/v1/organizations -> {"data": Organization[]}
export type Organization = Schema<"Organization">;

// GET /api/v1/organizations/{org}/tenants/mine -> {"data": Tenant[]}
export type Tenant = Schema<"Tenant">;

// GET /api/v1/organizations/{org}/tenants -> {"data": OrgTenant[]}: the tenant plus what lives in it.
// `member_count` counts people with an account in the tenant, `registry_count` the registries that are not removed and
// `token_count` the tokens that are neither revoked nor expired. `deleted_at` is set on a removed tenant, listed with
// `include_deleted=true`.
export type OrgTenant = Schema<"OrgTenant">;

/** `oss`, `enterprise` (self-hosted with the enterprise code) or `saas` (the hosted service). */
export type Edition = Schema<"Entitlements">["edition"];

/**
 * The plan, from GET /api/v1/organizations/{org}/entitlements or the tenant's view GET /api/v1/tenants/{tenant}/entitlements:
 * the same flags and max_upstreams, without the organization's tenant and seat fields.
 *
 * `edition`, `max_tenants`, `max_members` and `member_count` come from the organization route only. `edition` tells a
 * feature that is not licensed from one this edition cannot offer; `max_members` is the seat limit (0 means unlimited)
 * and `member_count` the seats in use, members plus live invites.
 */
export type Entitlements = Schema<"TenantEntitlements"> &
  Partial<
    Pick<
      Schema<"Entitlements">,
      "edition" | "max_tenants" | "max_members" | "member_count"
    >
  >;

// Cursor-list envelope meta (contributing/api.md section 9).
export type ListMeta = Schema<"PaginationMeta">;

// The count endpoints only need the rows to exist: ids are enough.
export interface IdRow {
  id: string;
}

// GET /api/v1/tenants/{tenant}/artifacts/governance -> {"data": GovernanceOverride[]}
export type GovernanceDecision = "block" | "allow";

/**
 * Which checks an "allow" exception covers. The spec's list stops at `reputation`, but the server also accepts and
 * returns `signature` and `attestation` (the enterprise handler's `enums` tag is stale).
 */
export type GovernanceScope =
  Schema<"ArtifactGovernanceOverride">["scope"] | "signature" | "attestation";

/**
 * `decision` is a plain string in the spec; the server only ever sends these two. `set_by` is the older name of
 * `set_by_id`, the same value. `accepted_advisory_ids` (scope "advisory") are the advisories accepted: a later one blocks
 * again, and an empty list accepts any.
 */
export type GovernanceOverride = Omit<
  Schema<"ArtifactGovernanceOverride">,
  "decision" | "scope"
> & {
  decision: GovernanceDecision;
  scope: GovernanceScope;
};

/** An `allow` override: it lets a blocked package through. */
export type GovernanceException = GovernanceOverride & { decision: "allow" };

/** A `block` override: a person refused the package (or every version of it). */
export type GovernanceBlock = GovernanceOverride & { decision: "block" };

/** `meta` of the governance list. `batch` is true when `POST .../artifacts/governance/batch` exists. */
export type GovernanceListMeta = Schema<"ArtifactGovernanceListMeta">;

// POST /api/v1/tenants/{tenant}/sessions
export type TenantSession = Schema<"SwitchTenantResponse">;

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
