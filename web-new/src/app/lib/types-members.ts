// Response shapes for Access > Members (internal/api: listTenantUsersHandler, listInvitesHandler, listTokensHandler,
// listTenantUserSessionsHandler). Fields marked "newer server" are absent from an older one: the page detects them by
// their presence and degrades to the old behaviour.

/** One member of the tenant (`tenantUserResponse`): the user row plus their role here and their latest activity. */
export interface TenantUser {
  id: string;
  organization_id?: string;
  email: string;
  created_at: string;
  /** A system role name or one of the tenant's own custom role names; empty only if the membership lookup missed. */
  role: string;
  /** The later of the latest browser session and API token activity. Omitted for a member who has done neither. */
  last_active_at?: string;
  /** Newer server. `active`: signed in or used a credential; `pending`: neither yet. There is no disabled state. */
  status?: "active" | "pending";
  /** Newer server. When the member's latest session in this tenant began. */
  last_login_at?: string;
  /** Newer server. Live sessions in this tenant; absent when the deployment keeps sessions outside Postgres. */
  session_count?: number;
  /** Newer server. Live API tokens attributed to the member in this tenant. */
  token_count?: number;
  /** Newer server. Linked sign-in providers, e.g. `github`, `sso`. Omitted when none. */
  auth_providers?: string[];
  /** Newer server. From a linked sign-in identity. */
  display_name?: string;
  login?: string;
}

/** A pending pre-authorization of a GitHub login (`tenancy.Invite`). The list holds unconsumed invites, expired ones too. */
export interface MemberInvite {
  id: string;
  tenant_id: string;
  github_login: string;
  role: string;
  /** The inviter's user id; absent when that user was later removed. */
  invited_by?: string;
  /** Newer server. The inviter's email; absent when they were removed. */
  invited_by_email?: string;
  expires_at: string;
  /** Newer server. Computed by the server from `expires_at`. */
  expired?: boolean;
  created_at: string;
}

/** The slice of an API token this page reads (`auth.Token`): who it is attributed to, never the secret. */
export interface MemberToken {
  id: string;
  name: string;
  role: string;
  created_at: string;
  last_used_at?: string;
  expires_at?: string;
  /** The attributed user id; absent for the bootstrap admin token. */
  created_by?: string;
}

/** One live browser session of a member in this tenant (`memberSessionResponse`). */
export interface MemberSession {
  id: string;
  created_at: string;
  last_seen_at: string;
  /** The raw User-Agent header. */
  user_agent: string;
  /** "Chrome on macOS"; empty when nothing is recognised. */
  user_agent_summary?: string;
  /** Only for a caller who may revoke sessions or write users. */
  ip?: string;
  is_current: boolean;
}

/** The query a newer server filters, sorts and pages the member list by (`GET .../users`). */
export interface MembersQuery {
  q: string;
  roles: string[];
  /** Server vocabulary: `active_30d`, `inactive`, `never`. */
  activity: string[];
  /** `email`, `role`, `created_at` or `last_active_at`. */
  sort: string;
  dir: "asc" | "desc";
}

export interface PageMeta {
  has_more?: boolean;
  next_cursor?: string;
  /** Newer server: the count matching the filters, whatever the page. Its presence means the list filters server-side. */
  total?: number;
}
