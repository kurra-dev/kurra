// Invitations to join an organization's tenant. The signed-in side is GET /api/v1/me/invites and its accept and
// decline routes; the signed-out side is the GitHub onboarding endpoints (/oauth/github/onboarding).
import type { Schema } from "./api-types";

/** GET /api/v1/me/invites: one invitation waiting for the caller. */
export type MyInvite = Schema<"MyInvite">;

/** POST /api/v1/me/invites/{id}/accept: where the caller now belongs. */
export type AcceptedInvite = Schema<"AcceptMyInviteResponse">;

/** The invitation a brand-new GitHub identity can accept during onboarding. */
export type PendingInvite = Schema<"PendingInviteInfo">;

/**
 * GET /oauth/github/onboarding, the token in the X-Kurra-Token header. The spec describes the body as an inline object, so it has no schema of its own;
 * only `pending_invite` is a named one.
 */
export interface OnboardingInfo {
  login: string;
  name: string;
  avatar_url: string;
  has_existing_membership: boolean;
  /** False on an invite-only deployment; absent from older servers, which allowed it. */
  can_create_organization?: boolean;
  pending_invite?: PendingInvite;
}
