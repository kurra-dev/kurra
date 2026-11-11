// Shapes of the SSO connection API (enterprise/sso/routes.go), from the generated schema.
import type { Schema } from "./api-types";
import type { Body } from "./request-body";

/** One SSO connection. The client secret is never returned: `has_client_secret` says one is stored. */
export type SsoConnection = Schema<"SsoConnection">;

export type SsoProtocol = SsoConnection["protocol"];

/** One tenant binding: an attribute value (or, both empty, the tenant's catch-all) giving one role in one tenant. */
export type SsoBinding = Schema<"SsoBinding">;

export type SsoBindingTarget = Schema<"SsoBindingTarget">;

export type CreateSsoBindingsBody = Schema<"CreateSsoBindingsRequest">;

export type UpdateSsoBindingBody = Schema<"UpdateSsoBindingRequest">;

/** An attribute value mapped to an organization role. Only the server's config file sets these. */
export type SsoOrgRoleRule = Schema<"SsoOrgRoleRule">;

export type CreateSsoConnectionBody = Body<
  Schema<"CreateSsoConnectionRequest">,
  "name"
> & { protocol: SsoProtocol };

export type UpdateSsoConnectionBody = Body<
  Schema<"UpdateSsoConnectionRequest">
>;
