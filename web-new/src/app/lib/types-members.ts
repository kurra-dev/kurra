// Response shapes for Access > Members (internal/api: listTenantUsersHandler, listInvitesHandler, listTokensHandler).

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
}

/** A pending pre-authorization of a GitHub login (`tenancy.Invite`). The list holds live (unconsumed) invites only. */
export interface MemberInvite {
  id: string;
  tenant_id: string;
  github_login: string;
  role: string;
  /** The inviter's user id; absent when that user was later removed. */
  invited_by?: string;
  expires_at: string;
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

export interface PageMeta {
  has_more?: boolean;
  next_cursor?: string;
}
