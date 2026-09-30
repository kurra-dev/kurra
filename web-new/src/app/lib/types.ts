// Response shapes of internal/api's handlers, copied from web/src/lib/types.ts as endpoints are needed.

// GET /api/v1/me
export interface Me {
  user_id: string;
  // Display-only (a custom role's name is not one of the fixed five). Gate UI on `permissions`.
  role: string;
  // Resolved permission set, sorted, as the server enforces it.
  permissions: string[];
  tenant: { id: string; name: string; slug: string; max_upstreams: number };
  organization: { id: string; name: string };
  // Display-only; absent for a principal with no login on file (a machine token).
  login?: string;
  name?: string;
  avatar_url?: string;
  // Effective personal-token lifetime for the current tenant (GET /me). Absent when no expiry is configured, and on
  // a server that predates it: the create dialog then offers an optional, unbounded number of days.
  token_lifetime?: { default_days: number; max_days: number };
}
