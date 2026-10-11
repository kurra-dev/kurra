// Response shapes for Access > Members (internal/api: listTenantUsersHandler, listInvitesHandler, listTokensHandler,
// listTenantUserSessionsHandler), from the generated schema.
import type { Schema } from "./api-types";
import type { WithRoleName } from "./types-roles";

/**
 * One member of the tenant (`tenantUserResponse`): the user row plus their role here and their latest activity. `role`
 * is a system role name or one of the tenant's own custom role names. `status` is `active` (signed in or used a
 * credential) or `pending` (neither yet); there is no disabled state.
 */
export type TenantUser = Schema<"TenantUser">;

/**
 * A pending pre-authorization of a GitHub login (`tenancy.Invite`). The list holds unconsumed invites, expired ones
 * too: `expired` is computed by the server from `expires_at`.
 */
export type MemberInvite = WithRoleName<Schema<"Invite">>;

/** The slice of an API token this page reads (`auth.Token`): who it is attributed to, never the secret. */
export type MemberToken = Pick<
  WithRoleName<Schema<"ApiToken">>,
  | "id"
  | "name"
  | "role"
  | "created_at"
  | "last_used_at"
  | "expires_at"
  | "created_by"
>;

/** One live browser session of a member in this tenant (`memberSessionResponse`). `ip` only for a caller who may revoke sessions or write users. */
export type MemberSession = Schema<"MemberSession">;

/** The query the member list is filtered, sorted and paged by (`GET .../users`). */
export interface MembersQuery {
  q: string;
  roles: string[];
  /** Server vocabulary: `active_30d`, `inactive`, `never`. */
  activity: string[];
  /** `email`, `role`, `created_at` or `last_active_at`. */
  sort: string;
  dir: "asc" | "desc";
}

/** `total` is the count matching the filters, whatever the page. */
export type PageMeta = Schema<"UserListMeta">;
