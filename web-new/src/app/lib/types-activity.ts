// Shapes of the Organization Activity endpoints (internal/api/audit_events.go), from the generated schema.
import type { Schema } from "./api-types";

// GET /api/v1/organizations/{org}/activity -> {"data": OrgActivityEvent[], "meta": OrgActivityMeta}
// `actor` is a tenant-scoped user id (empty for system events; resolve it through the org members), a service
// principal as `service_principal:<id>`, or a change applied from the deployment's configuration as `operator:config`.
// `action` is dot and underscore namespaced, for example "tenant.member.grant".
export type OrgActivityEvent = Schema<"AuditEvent">;

export type OrgActivityMeta = Schema<"OrgActivityMeta">;

// The spec has no schema for the list envelope (the handler documents an inline object).
export interface OrgActivityPage {
  data: OrgActivityEvent[];
  meta: OrgActivityMeta;
}

// GET /api/v1/organizations/{org}/members -> {"data": OrgMember[]}: one person per email. A tenant's `user_id` is
// what an event's `actor` holds.
export type OrgMemberTenant = Schema<"OrgMemberTenant">;
export type OrgMember = Schema<"OrgMember">;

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
