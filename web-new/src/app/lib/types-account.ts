// Response shapes of the caller's own endpoints (internal/api/me_self_service.go), from the generated schema.
import type { Schema } from "./api-types";
import type { WithRoleName } from "./types-roles";

/** What a token may do: its permissions, and whether it reaches every registry of its tenant or only the listed ones. */
export type TokenScope =
  Schema<"github_com_kurra-dev_kurra_internal_auth.TokenScope">;

/**
 * auth.Token plus the tenant name it belongs to (GET /api/v1/me/tokens). `plaintext` exists only on the create
 * response (POST /api/v1/me/tokens). `scope.registry_ids` is empty unless `scope.registry_scope` is `selected`.
 */
export type MyToken = WithRoleName<Schema<"MyToken">>;

/** GET /api/v1/me/sessions: one live browser session. user_agent and ip are what the session was created with. */
export type MySession = Schema<"MySession">;

/** GET /api/v1/me/activity: one event of the caller's own audit trail (no actor: every row is theirs). */
export type MyActivityEvent = Schema<"MyActivityEvent">;

/** `meta.available_actions` is every action the caller's activity holds in the current from/to window. */
export type MyActivityMeta = Schema<"MyActivityMeta">;

// The spec has no schema for the list envelope of GET /me/activity (it is an inline object), so it is composed here.
export interface MyActivityPage {
  data: MyActivityEvent[];
  meta: MyActivityMeta;
}
