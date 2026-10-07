// Response shapes for Access > Service principals (internal/api/service_principals.go, auth.ServicePrincipal and auth.Token).
import type { TokenScope } from "./types-account";

/** A tenant-owned machine identity. Its tokens belong to it, not to a person. */
export interface ServicePrincipal {
  id: string;
  tenant_id: string;
  name: string;
  description?: string;
  /** The ceiling role's name: publisher, reader or a custom role of registry permissions only. */
  role: string;
  /** A disabled principal keeps its tokens, but none of them authenticates until it is enabled again. */
  disabled: boolean;
  disabled_at?: string;
  /** Live tokens: neither revoked nor expired. Turning the principal off doesn't change it. */
  token_count: number;
  /** The user who created it; absent once that user is gone. */
  created_by?: string;
  created_at: string;
  updated_at: string;
}

/** One page of a cursor-paged list. */
export interface CursorPage<T> {
  data: T[];
  meta: { has_more: boolean; next_cursor?: string };
}

/** A token owned by a service principal. `plaintext` exists only on the mint response. */
export interface ServicePrincipalToken {
  id: string;
  tenant_id: string;
  name: string;
  role: string;
  plaintext?: string;
  created_at: string;
  last_used_at?: string;
  /** Absent for a token that never expires. */
  expires_at?: string;
  scope: TokenScope;
  service_principal_id?: string;
}

/** POST .../service-principals. */
export interface CreateServicePrincipalInput {
  name: string;
  description?: string;
  role: string;
}

/** PATCH .../service-principals/{id}: only the fields sent change. */
export interface UpdateServicePrincipalInput {
  name?: string;
  description?: string;
  role?: string;
  disabled?: boolean;
}

/** POST .../service-principals/{id}/tokens. Empty `registryIds` means every registry of the tenant. */
export interface MintTokenInput {
  name: string;
  permissions: readonly string[];
  registryIds: readonly string[];
  days?: number | undefined;
  neverExpires?: boolean | undefined;
}
