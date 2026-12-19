// Registries queries, shared by Registry > Mirrors and Registry > Hosted. One endpoint covers every ecosystem and both
// kinds (internal/api/registries.go): the list is filtered by `kind` and `state` on the server and read to the last page
// (200 a page, a bounded number of pages) so nothing past the default page of 50 is hidden.
import { useEffect } from "react";
import {
  infiniteQueryOptions,
  keepPreviousData,
  queryOptions,
  useInfiniteQuery,
  useMutation,
  useQueries,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { APIError, request } from "../api";
import { queryString } from "../query-string";
import type {
  CreateRegistryInput,
  CredentialListMeta,
  DeliveryCapabilityEntry,
  DeliveryMode,
  Discovery,
  HostnameChallenge,
  Registry,
  RegistryKind,
  RegistryState,
  CreateUpstreamCredentialInput,
  UpdateRegistryInput,
  UpdateUpstreamCredentialInput,
  UpstreamCredential,
  VerifyCredentialResult,
} from "../types-registries";

const PAGE_LIMIT = 200; // pagination.MaxLimit
const MAX_PAGES = 10;

interface Page<T> {
  data: T[];
  meta?: { has_more?: boolean; next_cursor?: string };
}

/** Follows the cursor to the last page (bounded). */
export async function readAll<T>(
  path: string,
  signal?: AbortSignal,
): Promise<T[]> {
  const rows: T[] = [];
  let cursor: string | undefined;
  const sep = path.includes("?") ? "&" : "?";
  for (let i = 0; i < MAX_PAGES; i++) {
    const page = await request<Page<T>>(
      "GET",
      `${path}${sep}limit=${PAGE_LIMIT}${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ""}`,
      undefined,
      { signal },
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
  deliveryCapabilities: ["delivery-capabilities"] as const,
  discovery: ["discovery"] as const,
  hostnameChallenge: (tenantId: string) =>
    ["hostname-challenge", tenantId] as const,
  tenantSettings: (tenantId: string) => ["tenant-settings", tenantId] as const,
};

export const registriesApi = {
  /** Whether redirect delivery works for each ecosystem, kind and addressing (any signed-in person). */
  deliveryCapabilities: (signal?: AbortSignal) =>
    request<{ data: DeliveryCapabilityEntry[] }>(
      "GET",
      "/api/v1/delivery-capabilities",
      undefined,
      { signal },
    ).then((r) => r.data),
  /** The registry base domain and scheme hostname-addressed registries are reached on (any signed-in person). */
  discovery: (signal?: AbortSignal) =>
    request<Discovery>("GET", "/api/v1/discovery", undefined, { signal }),
  /** The TXT record that shows the tenant is the one claiming a custom hostname. Needs registries:read. */
  hostnameChallenge: (tenantId: string, signal?: AbortSignal) =>
    request<HostnameChallenge>(
      "GET",
      tenantPath(tenantId, "registry-hostnames/challenge"),
      undefined,
      { signal },
    ),
  /** The tenant's effective settings (its own merged with the organization's). Needs settings:read. */
  tenantSettings: (tenantId: string, signal?: AbortSignal) =>
    request<Record<string, unknown>>(
      "GET",
      tenantPath(tenantId, "settings"),
      undefined,
      { signal },
    ),
  list: (
    tenantId: string,
    kind: RegistryKind,
    state: RegistryState,
    signal?: AbortSignal,
  ) =>
    readAll<Registry>(
      tenantPath(tenantId, `registries${queryString({ kind, state })}`),
      signal,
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
  /** Irreversible: deletes a mirror's cached objects; it refills from upstream. Needs registries:hard_delete. */
  purgeCache: (tenantId: string, id: string) =>
    request<{ deleted_objects: number }>(
      "POST",
      tenantPath(tenantId, `registries/${encodeURIComponent(id)}/cache/purge`),
    ),
  /**
   * Stops a custom hostname serving. `confirm` must repeat the hostname. The primary and platform hostnames cannot be
   * released (409). Needs registries:admin.
   */
  releaseHostname: (tenantId: string, hostname: string) =>
    request<void>(
      "DELETE",
      tenantPath(
        tenantId,
        `registry-hostnames/${encodeURIComponent(hostname)}${queryString({ confirm: hostname })}`,
      ),
    ),
  credentials: (tenantId: string, signal?: AbortSignal) =>
    readAll<UpstreamCredential>(
      tenantPath(tenantId, "upstream-credentials"),
      signal,
    ),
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
  /** One page, filtered by `q` and `scheme` on the server. */
  credentialsPage: (
    tenantId: string,
    o: {
      cursor?: string;
      limit: number;
      q?: string;
      scheme?: readonly string[];
    },
    signal?: AbortSignal,
  ) =>
    request<{ data: UpstreamCredential[]; meta: CredentialListMeta }>(
      "GET",
      tenantPath(
        tenantId,
        `upstream-credentials${queryString({
          limit: o.limit,
          cursor: o.cursor,
          q: o.q,
          scheme: o.scheme,
        })}`,
      ),
      undefined,
      { signal },
    ),
  credential: (tenantId: string, id: string, signal?: AbortSignal) =>
    request<UpstreamCredential>(
      "GET",
      tenantPath(tenantId, `upstream-credentials/${encodeURIComponent(id)}`),
      undefined,
      { signal },
    ),
  /** Probes a mirror's upstream with the credential applied. A 200 even when the probe fails (`ok: false`). */
  verifyCredential: (tenantId: string, id: string, registryId: string) =>
    request<VerifyCredentialResult>(
      "POST",
      tenantPath(
        tenantId,
        `upstream-credentials/${encodeURIComponent(id)}/verify`,
      ),
      { registry_id: registryId },
    ),
  /** A 409 while any registry (removed ones too) references it; its details carry the registry ids. */
  removeCredential: (tenantId: string, id: string) =>
    request<void>(
      "DELETE",
      tenantPath(tenantId, `upstream-credentials/${encodeURIComponent(id)}`),
    ),
};

/** One kind's registries in one state, read to the last page. */
export const registriesOptions = (
  tenantId: string,
  kind: RegistryKind,
  state: RegistryState,
) =>
  queryOptions({
    queryKey: registryKeys.list(tenantId, kind, state),
    queryFn: ({ signal }) => registriesApi.list(tenantId, kind, state, signal),
  });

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
      ...registriesOptions(tenantId, kind, state),
      enabled,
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

/** What redirect delivery can do per ecosystem, kind and addressing. Static for a deployment, so it is kept for the session. */
export function useDeliveryCapabilities(enabled = true) {
  return useQuery({
    queryKey: registryKeys.deliveryCapabilities,
    queryFn: ({ signal }) => registriesApi.deliveryCapabilities(signal),
    enabled,
    staleTime: Infinity,
  });
}

/** Where registries live. Static for a deployment, so it is kept for the session. */
export function useDiscovery(enabled = true) {
  return useQuery({
    queryKey: registryKeys.discovery,
    queryFn: ({ signal }) => registriesApi.discovery(signal),
    enabled,
    staleTime: Infinity,
  });
}

/** The tenant's hostname challenge, read once a hostname needs it. It never changes. */
export function useHostnameChallenge(tenantId: string, enabled: boolean) {
  return useQuery({
    queryKey: registryKeys.hostnameChallenge(tenantId),
    queryFn: ({ signal }) => registriesApi.hostnameChallenge(tenantId, signal),
    enabled,
    staleTime: Infinity,
  });
}

/**
 * The public base URL path-addressed registries are served on and clients are pointed at. The browser's own origin stands in
 * until the deployment has answered, and if it never does.
 */
export function usePublicBaseUrl(): string {
  const { data } = useDiscovery();
  return (
    data?.base_url ??
    (typeof window === "undefined" ? "" : window.location.origin)
  );
}

/**
 * The delivery mode a registry without its own inherits (the tenant's effective setting): proxy when the tenant sets none.
 * `undefined` while unknown, or when this person cannot read settings (settings:read).
 */
export function useInheritedDeliveryMode(tenantId: string, enabled: boolean) {
  return useQuery({
    queryKey: registryKeys.tenantSettings(tenantId),
    queryFn: ({ signal }) => registriesApi.tenantSettings(tenantId, signal),
    enabled,
    select: (settings): DeliveryMode =>
      settings.delivery_mode === "redirect" ? "redirect" : "proxy",
  });
}

/** The named credentials a mirror can reference (credentials:read). */
export function useUpstreamCredentials(tenantId: string, enabled: boolean) {
  return useQuery({
    queryKey: registryKeys.credentials(tenantId),
    queryFn: ({ signal }) => registriesApi.credentials(tenantId, signal),
    enabled,
  });
}

/** The ledger's page size (pagination.MaxLimit) and the bound on pages read in one go. */
export const LEDGER_PAGE = 200;
export const LEDGER_MAX_PAGES = 10;

export interface LedgerFilter {
  q?: string;
  scheme: readonly string[];
}

const ledgerPage = (
  tenantId: string,
  o: { q?: string; scheme?: readonly string[] },
) => ({
  queryFn: ({
    pageParam,
    signal,
  }: {
    pageParam: string | undefined;
    signal: AbortSignal;
  }) =>
    registriesApi.credentialsPage(
      tenantId,
      { cursor: pageParam, limit: LEDGER_PAGE, ...o },
      signal,
    ),
  initialPageParam: undefined as string | undefined,
  getNextPageParam: (last: { meta: CredentialListMeta }) =>
    last.meta.has_more && last.meta.next_cursor
      ? last.meta.next_cursor
      : undefined,
});

/** The first, unfiltered page of the Credentials ledger (more pages follow the cursor). */
export const credentialsLedgerOptions = (tenantId: string) =>
  infiniteQueryOptions({
    queryKey: [...registryKeys.credentials(tenantId), "ledger"] as const,
    ...ledgerPage(tenantId, {}),
  });

/**
 * The Credentials ledger. When the list needs more than one page (`has_more`) it is "paged": q and scheme are sent to the
 * server (keyset on name), "Load more" reads the next page, and `needsAll` (a sort or a client-side filter that needs every
 * row) reads the rest, bounded. When everything fits in one page, q and scheme are applied here.
 */
export function useCredentialsLedger(
  tenantId: string,
  enabled: boolean,
  filter: LedgerFilter,
  needsAll: boolean,
) {
  const base = useInfiniteQuery({
    ...credentialsLedgerOptions(tenantId),
    enabled,
  });
  const paged = base.data?.pages[0]?.meta.has_more === true;

  const q = filter.q?.trim() || undefined;
  const scheme = [...filter.scheme].sort();
  const filterActive = paged && (q !== undefined || scheme.length > 0);
  const filtered = useInfiniteQuery({
    queryKey: [
      ...registryKeys.credentials(tenantId),
      "ledger",
      { q: q ?? null, scheme },
    ] as const,
    enabled: enabled && filterActive,
    placeholderData: keepPreviousData,
    ...ledgerPage(tenantId, { q, scheme }),
  });
  const active = filterActive ? filtered : base;

  const readRest = paged && needsAll;
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = active;
  const loaded = active.data?.pages.length ?? 0;
  useEffect(() => {
    if (
      readRest &&
      hasNextPage &&
      !isFetchingNextPage &&
      loaded < LEDGER_MAX_PAGES
    )
      void fetchNextPage();
  }, [readRest, hasNextPage, isFetchingNextPage, loaded, fetchNextPage]);

  const pages = active.data?.pages ?? [];
  return {
    rows: pages.flatMap((p) => p.data),
    /** The filtered count the server reports. */
    total: pages.at(-1)?.meta.total,
    /** Paged mode: filters go to the server and more pages can be loaded. */
    paged,
    filterActive,
    hasMore: Boolean(hasNextPage),
    loadMore: () => void fetchNextPage(),
    isFetchingNextPage,
    isPending: base.isPending || (filterActive && filtered.isPending),
    isError: active.isError,
    error: active.error,
    isSuccess: base.isSuccess,
    isFetching: base.isFetching || (filterActive && filtered.isFetching),
    refetch: () => {
      void base.refetch();
      if (filterActive) void filtered.refetch();
    },
  };
}

/** One credential by id: for a deep link to one the loaded pages do not hold. */
export function useUpstreamCredential(
  tenantId: string,
  id: string | undefined,
  enabled: boolean,
) {
  return useQuery({
    queryKey: [...registryKeys.credentials(tenantId), "one", id] as const,
    queryFn: ({ signal }) => registriesApi.credential(tenantId, id!, signal),
    enabled: enabled && Boolean(id),
  });
}

/** Verify: a probe, not a change. The result belongs to the caller; nothing is cached and no list is refreshed. */
export function useVerifyUpstreamCredential(tenantId: string) {
  return useMutation({
    mutationFn: (v: { id: string; registryId: string }) =>
      registriesApi.verifyCredential(tenantId, v.id, v.registryId),
    gcTime: 0,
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

/** Releasing a hostname changes the registry's hosts, so the registry lists are refetched. */
export function useReleaseRegistryHostname(tenantId: string) {
  const refresh = useRefresh(tenantId);
  return useMutation({
    mutationFn: (hostname: string) =>
      registriesApi.releaseHostname(tenantId, hostname),
    onSuccess: refresh,
  });
}

/** The registry rows do not change when a mirror's cache is purged, so nothing is refetched. */
export function usePurgeRegistryCache(tenantId: string) {
  return useMutation({
    mutationFn: (id: string) => registriesApi.purgeCache(tenantId, id),
  });
}
