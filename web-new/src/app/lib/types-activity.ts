// Response shapes of the Organization Activity endpoints, copied from web/src/lib/types.ts (which mirrors internal/api).

// GET /api/v1/organizations/{org}/activity -> {"data": OrgActivityEvent[], "meta": OrgActivityMeta}
export interface OrgActivityEvent {
  /**
   * A tenant-scoped user id (tenancy.User.ID); empty for system events. Resolve it through the org members. A service
   * principal is `service_principal:<id>`, a change applied from the deployment's configuration `operator:config`.
   */
  actor: string;
  /** Dot and underscore namespaced, for example "tenant.member.grant". */
  action: string;
  artifact?: string;
  detail?: string;
  /** Absent for an organization-level event. */
  tenant_id?: string;
  organization_id?: string;
  created_at: string;
  /**
   * Structured context (`ci_actor` and `service_principal_id` on a workload identity exchange, for example). Keys vary by
   * action; absent when the event has none. Never the request origin (`ip`, `user_agent`).
   */
  metadata?: Record<string, unknown>;
}

export interface OrgActivityMeta {
  next_cursor?: string;
  has_more: boolean;
  /** The actions present in the current tenant/from/to scope (not narrowed by `action`), sorted. */
  available_actions: string[];
  /** True when the server honours repeated tenant_id/actor/action params. Absent on an older server. */
  multi_filter?: boolean;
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

/** The server-side filters of the feed as the URL holds them (`tenant_id` is `tenant`; a list is a comma list). */
export interface ActivityFilters {
  tenant?: string;
  actor?: string;
  action?: string;
  /** RFC 3339 instants, inclusive. */
  from?: string;
  to?: string;
}

/** The same as one request carries them: a list is sent as repeated params and needs `meta.multi_filter`. */
export interface ActivityRequestFilters {
  tenant?: string | string[];
  actor?: string | string[];
  action?: string | string[];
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
