// A registry's signing keys: the public keys a hosted registry verifies uploads against, and the ones a mirror of apt,
// rpm, apk, maven, helm or docker verifies its upstream's files against (registries:admin). Endpoints:
// internal/api/registry_signing_keys.go.
import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { request } from "../api";
import type {
  AddSigningKeyResult,
  SigningKey,
  SigningKeyType,
  TenantSigningKey,
} from "../types-registries";
import { tenantPath } from "./registries";

const keysPath = (tenantId: string, registryId: string) =>
  tenantPath(
    tenantId,
    `registries/${encodeURIComponent(registryId)}/signing-keys`,
  );

export const signingKeyKeys = {
  /** Every signing-key query of the tenant: the tenant-wide list and each registry's. */
  all: (tenantId: string) => ["registries", tenantId, "signing-keys"] as const,
  tenant: (tenantId: string) =>
    ["registries", tenantId, "signing-keys", "tenant"] as const,
  list: (tenantId: string, registryId: string) =>
    ["registries", tenantId, "signing-keys", registryId] as const,
};

export const signingKeysApi = {
  /** The tenant's keys, one entry per key with every registry it is on. */
  listTenant: (tenantId: string, signal?: AbortSignal) =>
    request<{ data: TenantSigningKey[] }>(
      "GET",
      tenantPath(tenantId, "signing-keys"),
      undefined,
      { signal },
    ),
  list: (tenantId: string, registryId: string, signal?: AbortSignal) =>
    request<{ data: SigningKey[] }>(
      "GET",
      keysPath(tenantId, registryId),
      undefined,
      { signal },
    ),
  add: (
    tenantId: string,
    registryId: string,
    body: { key_type: SigningKeyType; label?: string; public_key: string },
  ) =>
    request<AddSigningKeyResult>("POST", keysPath(tenantId, registryId), body),
  revoke: (tenantId: string, registryId: string, keyId: string) =>
    request<SigningKey>(
      "POST",
      `${keysPath(tenantId, registryId)}/${encodeURIComponent(keyId)}/revoke`,
    ),
};

/** A registry's signing keys, revoked ones included. */
export const signingKeysOptions = (tenantId: string, registryId: string) =>
  queryOptions({
    queryKey: signingKeyKeys.list(tenantId, registryId),
    queryFn: ({ signal }) => signingKeysApi.list(tenantId, registryId, signal),
    retry: false,
  });

export function useSigningKeys(
  tenantId: string,
  registryId: string,
  enabled: boolean,
) {
  return useQuery({ ...signingKeysOptions(tenantId, registryId), enabled });
}

/** Every signing key of the tenant, one entry per key (registries:admin). */
export function useTenantSigningKeys(tenantId: string, enabled: boolean) {
  return useQuery({
    queryKey: signingKeyKeys.tenant(tenantId),
    queryFn: ({ signal }) => signingKeysApi.listTenant(tenantId, signal),
    retry: false,
    enabled,
  });
}

// A change on one registry also changes the tenant-wide list, so both are refreshed.
export function useAddSigningKey(tenantId: string, registryId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      key_type: SigningKeyType;
      label?: string;
      public_key: string;
    }) => signingKeysApi.add(tenantId, registryId, body),
    onSuccess: () =>
      client.invalidateQueries({ queryKey: signingKeyKeys.all(tenantId) }),
  });
}

export function useRevokeSigningKey(tenantId: string, registryId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (keyId: string) =>
      signingKeysApi.revoke(tenantId, registryId, keyId),
    onSuccess: () =>
      client.invalidateQueries({ queryKey: signingKeyKeys.all(tenantId) }),
  });
}
