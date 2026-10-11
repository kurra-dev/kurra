// Shapes of the SSO connection API (enterprise/sso/routes.go), from the generated schema.
import type { Schema } from "./api-types";
import type { Body } from "./request-body";

/** One SSO connection. The client secret is never returned: `has_client_secret` says one is stored. */
export type SsoConnection = Schema<"SsoConnection">;

export type SsoProtocol = SsoConnection["protocol"];

/** One rule: an attribute value mapped to one (tenant, role). Several rules may share an attribute and value. */
export type SsoMappingRule = Schema<"SsoMappingRule">;

export type SsoMappingTarget = Schema<"SsoMappingTarget">;

export type CreateSsoConnectionBody = Body<
  Schema<"CreateSsoConnectionRequest">,
  "name"
> & { protocol: SsoProtocol };

export type UpdateSsoConnectionBody = Body<
  Schema<"UpdateSsoConnectionRequest">
>;

export type SsoPreviewGrant = Schema<"SsoPreviewGrant">;

export type SsoPreviewSkipped = Schema<"SsoPreviewSkipped">;

export type SsoMappingPreview = Schema<"SsoMappingPreview">;
