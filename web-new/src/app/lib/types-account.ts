// Response shapes of the caller's own endpoints (internal/api/me_self_service.go), copied from web/src/lib/types.ts.

// What a token may do: its permissions, and whether it reaches every registry of its tenant or only the listed ones.
export interface TokenScope {
  permissions: string[];
  registry_scope: "all" | "selected";
  /** Empty unless `registry_scope` is `selected`. */
  registry_ids: string[];
}

// auth.Token plus the tenant name it belongs to (GET /api/v1/me/tokens). `plaintext` exists only on the create
// response (POST /api/v1/me/tokens).
export interface MyToken {
  id: string;
  tenant_id: string;
  tenant_name: string;
  name: string;
  role: string;
  plaintext?: string;
  created_at: string;
  last_used_at?: string;
  /** Absent for a token that never expires. */
  expires_at?: string;
  scope: TokenScope;
}

// GET /api/v1/me/sessions: one live browser session. user_agent and ip are what the session was created with.
export interface MySession {
  id: string;
  user_agent: string;
  ip: string;
  created_at: string;
  last_seen_at: string;
  is_current: boolean;
}

// GET /api/v1/me/activity: one event of the caller's own audit trail (no actor: every row is theirs).
export interface MyActivityEvent {
  action: string;
  artifact?: string;
  detail?: string;
  tenant_name?: string;
  created_at: string;
}

export interface MyActivityPage {
  data: MyActivityEvent[];
  meta: {
    has_more: boolean;
    next_cursor?: string;
    /** Every action the caller's activity holds in the current from/to window. */
    available_actions: string[];
  };
}
