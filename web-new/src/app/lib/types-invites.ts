// Invitations to join an organization's tenant. The signed-in side is GET /api/v1/me/invites and its accept and
// decline routes; the signed-out side is the GitHub onboarding endpoints (/oauth/github/onboarding).

/** GET /api/v1/me/invites: one invitation waiting for the caller. */
export interface MyInvite {
  id: string;
  tenant_id: string;
  tenant_name: string;
  organization_id: string;
  organization_name: string;
  role: string;
  invited_by_email?: string;
  expires_at: string;
  created_at: string;
}

/** POST /api/v1/me/invites/{id}/accept: where the caller now belongs. */
export interface AcceptedInvite {
  tenant_id: string;
  tenant_name: string;
  organization_id: string;
  organization_name: string;
  role: string;
}

/** The invitation a brand-new GitHub identity can accept during onboarding. */
export interface PendingInvite {
  id: string;
  tenant_name: string;
  role: string;
  invited_by_email?: string;
  expires_at: string;
}

/** GET /oauth/github/onboarding?token=T */
export interface OnboardingInfo {
  login: string;
  name: string;
  avatar_url: string;
  has_existing_membership: boolean;
  pending_invite?: PendingInvite;
}
