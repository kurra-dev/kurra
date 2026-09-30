// Response shapes of the Organization Activity endpoints, copied from web/src/lib/types.ts (which mirrors internal/api).

// GET /api/v1/organizations/{org}/activity -> {"data": OrgActivityEvent[], "meta": OrgActivityMeta}
export interface OrgActivityEvent {
  /** A tenant-scoped user id (tenancy.User.ID); empty for system events. Resolve it through the org members. */
  actor: string;
  /** Dot and underscore namespaced, for example "tenant.member.grant". */
  action: string;
  artifact?: string;
  detail?: string;
  /** Absent for an organization-level event. */
  tenant_id?: string;
  organization_id?: string;
  created_at: string;
}

export interface OrgActivityMeta {
  next_cursor?: string;
  has_more: boolean;
  /** The actions present in the current tenant/from/to scope (not narrowed by `action`), sorted. */
  available_actions: string[];
}

export interface OrgActivityPage {
  data: OrgActivityEvent[];
  meta: OrgActivityMeta;
}

// GET /api/v1/organizations/{org}/members -> {"data": OrgMember[]}: one person per email.
export interface OrgMemberTenant {
  tenant_id: string;
  tenant_name: string;
  /** The tenant-scoped user id: what an event's `actor` holds. */
  user_id: string;
  role: string;
}
export interface OrgMember {
  email: string;
  tenants: OrgMemberTenant[];
}

/** The server-side filters of the feed, in the wire's names (`tenant_id` is `tenant` in the URL). */
export interface ActivityFilters {
  tenant?: string;
  actor?: string;
  action?: string;
  /** RFC 3339 instants, inclusive. */
  from?: string;
  to?: string;
}

/** The filters with their lists and the resolved period: what the queries are keyed on. */
export interface ActivityScope {
  tenant: string[];
  actor: string[];
  action: string[];
  from?: string;
  to?: string;
}

export type ExportFormat = "ndjson" | "csv";
