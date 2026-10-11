// Response shapes for Access > Service principals (internal/api/service_principals.go, auth.ServicePrincipal and auth.Token),
// from the generated schema.
import type { Schema } from "./api-types";
import type { WithRoleName } from "./types-roles";

/**
 * A tenant-owned machine identity. Its tokens belong to it, not to a person. `role` is the ceiling role's name:
 * publisher, reader or a custom role of registry permissions only. A disabled principal keeps its tokens, but none of
 * them authenticates until it is enabled again. `token_count` is the live tokens (neither revoked nor expired) and
 * turning the principal off doesn't change it.
 */
export type ServicePrincipal = WithRoleName<Schema<"ServicePrincipal">>;

/** One page of a cursor-paged list. The spec has no generic envelope, so it is composed here. */
export interface CursorPage<T> {
  data: T[];
  meta: Schema<"PaginationMeta">;
}

/** A token owned by a service principal (`auth.Token`). `plaintext` exists only on the mint response. */
export type ServicePrincipalToken = WithRoleName<Schema<"ApiToken">>;

/** POST .../service-principals. */
export type CreateServicePrincipalInput =
  Schema<"CreateServicePrincipalRequest">;

/** PATCH .../service-principals/{id}: only the fields sent change. */
export type UpdateServicePrincipalInput =
  Schema<"UpdateServicePrincipalRequest">;

/** POST .../service-principals/{id}/tokens, as the console's mint call takes it. Empty `registryIds` means every registry of the tenant. */
export interface MintTokenInput {
  name: string;
  permissions: readonly string[];
  registryIds: readonly string[];
  days?: number | undefined;
  neverExpires?: boolean | undefined;
}
