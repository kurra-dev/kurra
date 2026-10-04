// Registries queries, shared by Registry > Mirrors and Registry > Hosted. One endpoint covers every ecosystem and both
// kinds (internal/api/registries.go): the list is filtered by `kind` and `state` on the server and read to the last page
// (200 a page, a bounded number of pages) so nothing past the default page of 50 is hidden.
import {
  useMutation,
  useQueries,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { APIError, request } from "../api";
import type {
  CreateRegistryInput,
  Registry,
  RegistryKind,
  RegistryState,
  CreateUpstreamCredentialInput,
  UpdateRegistryInput,
  UpdateUpstreamCredentialInput,
  UpstreamCredential,
} from "../types-registries";

const PAGE_LIMIT = 200; // pagination.MaxLimit
const MAX_PAGES = 10;

interface Page<T> {
  data: T[];
  meta?: { has_more?: boolean; next_cursor?: string };
}

/** Follows the cursor to the last page (bounded). */
export async function readAll<T>(path: string): Promise<T[]> {
  const rows: T[] = [];
  let cursor: string | undefined;
  const sep = path.includes("?") ? "&" : "?";
  for (let i = 0; i < MAX_PAGES; i++) {
    const page = await request<Page<T>>(
      "GET",
      `${path}${sep}limit=${PAGE_LIMIT}${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ""}`,
    );
    rows.push(...page.data);
    if (!page.meta?.has_more || !page.meta.next_cursor) break;
    cursor = page.meta.next_cursor;
  }
  return rows;
}

export const tenantPath = (tenantId: string, tail: string) =>
  `/api/v1/tenants/${tenantId}/${tail}`;

export const registryKeys = {
  all: (tenantId: string) => ["registries", tenantId] as const,
  list: (tenantId: string, kind: RegistryKind, state: RegistryState) =>
    ["registries", tenantId, kind, state] as const,
  credentials: (tenantId: string) => ["credentials", tenantId] as const,
};

export const registriesApi = {
  list: (tenantId: string, kind: RegistryKind, state: RegistryState) =>
    readAll<Registry>(
      tenantPath(tenantId, `registries?kind=${kind}&state=${state}`),
    ),
  create: (tenantId: string, input: CreateRegistryInput) =>
    request<Registry>("POST", tenantPath(tenantId, "registries"), input),
  update: (tenantId: string, id: string, input: UpdateRegistryInput) =>
    request<Registry>(
      "PATCH",
      tenantPath(tenantId, `registries/${encodeURIComponent(id)}`),
      input,
    ),
  /** Soft delete; removing a removed registry is a no-op (204). */
  remove: (tenantId: string, id: string) =>
    request<void>(
      "DELETE",
      tenantPath(tenantId, `registries/${encodeURIComponent(id)}`),
    ),
  restore: (tenantId: string, id: string) =>
    request<Registry>(
      "POST",
      tenantPath(tenantId, `registries/${encodeURIComponent(id)}/restore`),
    ),
  /** Irreversible: deletes the registry's content. Needs registries:hard_delete and a removed registry. */
  purge: (tenantId: string, id: string) =>
    request<Registry>(
      "POST",
      tenantPath(tenantId, `registries/${encodeURIComponent(id)}/purge`),
    ),
  credentials: (tenantId: string) =>
    readAll<UpstreamCredential>(tenantPath(tenantId, "upstream-credentials")),
  createCredential: (tenantId: string, input: CreateUpstreamCredentialInput) =>
    request<UpstreamCredential>(
      "POST",
      tenantPath(tenantId, "upstream-credentials"),
      input,
    ),
  /** Only the fields present change; a `secret` rotates it. */
  updateCredential: (
    tenantId: string,
    id: string,
    input: UpdateUpstreamCredentialInput,
  ) =>
    request<UpstreamCredential>(
      "PATCH",
      tenantPath(tenantId, `upstream-credentials/${encodeURIComponent(id)}`),
      input,
    ),
  /** A 409 while any registry (removed ones too) references it; its details carry the registry ids. */
  removeCredential: (tenantId: string, id: string) =>
    request<void>(
      "DELETE",
      tenantPath(tenantId, `upstream-credentials/${encodeURIComponent(id)}`),
    ),
};

/** One retry for a server error, none for a 4xx (a 403 will not change). */
export const retryServerError = (count: number, error: unknown) =>
  !(error instanceof APIError && error.status < 500) && count < 1;

const STALE = 30_000;

/**
 * The tenant's registries of one kind, in every state asked for (the server filters one state at a time, so each state is
 * its own query; `active` alone is the default). A state that failed leaves the others usable (see `failed`).
 */
export function useRegistries(
  tenantId: string,
  kind: RegistryKind,
  states: readonly RegistryState[],
  enabled: boolean,
) {
  const results = useQueries({
    queries: states.map((state) => ({
      queryKey: registryKeys.list(tenantId, kind, state),
      queryFn: () => registriesApi.list(tenantId, kind, state),
      enabled,
      staleTime: STALE,
      retry: retryServerError,
    })),
  });
  const rows = results.flatMap((r) => r.data ?? []);
  const failed = results.flatMap((r, i) =>
    r.isError ? [{ state: states[i]!, error: r.error }] : [],
  );
  return {
    rows,
    failed,
    isPending: enabled && results.some((r) => r.isPending),
    isFetching: results.some((r) => r.isFetching),
    /** Every query failed, so there is nothing to show. */
    allFailed: results.length > 0 && failed.length === results.length,
    forbidden: failed.some(
      (f) => f.error instanceof APIError && f.error.status === 403,
    ),
    refetch: () => {
      for (const r of results) if (r.isError) void r.refetch();
    },
    refetchAll: () => {
      for (const r of results) void r.refetch();
    },
  };
}

/** The named credentials a mirror can reference (credentials:read). */
export function useUpstreamCredentials(tenantId: string, enabled: boolean) {
  return useQuery({
    queryKey: registryKeys.credentials(tenantId),
    queryFn: () => registriesApi.credentials(tenantId),
    enabled,
    staleTime: STALE,
    retry: retryServerError,
  });
}

function useRefreshCredentials(tenantId: string) {
  const client = useQueryClient();
  return () =>
    client.invalidateQueries({ queryKey: registryKeys.credentials(tenantId) });
}

export function useCreateUpstreamCredential(tenantId: string) {
  const refresh = useRefreshCredentials(tenantId);
  return useMutation({
    mutationFn: (input: CreateUpstreamCredentialInput) =>
      registriesApi.createCredential(tenantId, input),
    onSuccess: refresh,
    gcTime: 0, // the variables hold the secret: do not keep them in the cache
  });
}

/** Edit and rotate: the same PATCH. The mutation result never holds a secret (the response has none). */
export function useUpdateUpstreamCredential(tenantId: string) {
  const refresh = useRefreshCredentials(tenantId);
  return useMutation({
    mutationFn: (v: { id: string; input: UpdateUpstreamCredentialInput }) =>
      registriesApi.updateCredential(tenantId, v.id, v.input),
    onSuccess: refresh,
    gcTime: 0,
  });
}

export function useRemoveUpstreamCredential(tenantId: string) {
  const refresh = useRefreshCredentials(tenantId);
  return useMutation({
    mutationFn: (id: string) => registriesApi.removeCredential(tenantId, id),
    onSuccess: refresh,
  });
}

/** Drops every registry list (both pages and the shell's menu counts read this prefix). */
function useRefresh(tenantId: string) {
  const client = useQueryClient();
  return () =>
    client.invalidateQueries({ queryKey: registryKeys.all(tenantId) });
}

export function useCreateRegistry(tenantId: string) {
  const refresh = useRefresh(tenantId);
  return useMutation({
    mutationFn: (input: CreateRegistryInput) =>
      registriesApi.create(tenantId, input),
    onSuccess: refresh,
  });
}

export function useUpdateRegistry(tenantId: string) {
  const refresh = useRefresh(tenantId);
  return useMutation({
    mutationFn: (v: { id: string; input: UpdateRegistryInput }) =>
      registriesApi.update(tenantId, v.id, v.input),
    onSuccess: refresh,
  });
}

export function useRemoveRegistry(tenantId: string) {
  const refresh = useRefresh(tenantId);
  return useMutation({
    mutationFn: (id: string) => registriesApi.remove(tenantId, id),
    onSuccess: refresh,
  });
}

export function useRestoreRegistry(tenantId: string) {
  const refresh = useRefresh(tenantId);
  return useMutation({
    mutationFn: (id: string) => registriesApi.restore(tenantId, id),
    onSuccess: refresh,
  });
}

export function usePurgeRegistry(tenantId: string) {
  const refresh = useRefresh(tenantId);
  return useMutation({
    mutationFn: (id: string) => registriesApi.purge(tenantId, id),
    onSuccess: refresh,
  });
}
