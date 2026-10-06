// Response shapes of internal/api's handlers, copied from web/src/lib/types.ts as endpoints are needed.
import type { OrgRole } from "./types-org-members";

// GET /api/v1/me
export interface Me {
  user_id: string;
  // Display-only (a custom role's name is not one of the fixed five). Gate UI on `permissions`.
  role: string;
  // Resolved permission set, sorted, as the server enforces it.
  permissions: string[];
  tenant: { id: string; name: string; slug: string; max_upstreams: number };
  organization: { id: string; name: string };
  // Display-only: the caller's organization role, null without one (always null for a service principal or an
  // unattributed token). Its keys are already in `permissions`. Absent on an older server.
  org_role?: OrgRole | null;
  // Display-only; absent for a principal with no login on file (a machine token).
  login?: string;
  name?: string;
  avatar_url?: string;
  // Personal-token lifetime for the current tenant (GET /me): what a token gets when none is chosen, and the longest
  // allowed. `max_days` is absent when no maximum is set, so any lifetime and a token that never expires are allowed.
  token_lifetime?: { default_days: number; max_days?: number };
}
