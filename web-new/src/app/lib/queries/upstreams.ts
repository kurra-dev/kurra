// Registry > Upstreams queries. Endpoints follow web/src/lib/api.ts and internal/api/admin.go. The four stores are separate
// resources (docker/helm share one) listed by cursor: every page is read (200 a page, a bounded number of pages) so nothing
// past the server's default page of 50 is hidden, as the old console did.
import {
  useMutation,
  useQueries,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { APIError, request } from "../api";
import type {
  CreateUpstreamInput,
  OciUpstream,
  SlugUpstream,
  UpstreamCredential,
  UpstreamEcosystem,
  UpstreamRow,
} from "../types-upstreams";

const PAGE_LIMIT = 200; // pagination.MaxLimit
const MAX_PAGES = 10;

/** The list stores: docker and helm share `upstreams`. */
export type UpstreamStore = "oci" | "apt" | "composer" | "rpm";
export const STORES: readonly UpstreamStore[] = [
  "oci",
  "apt",
  "composer",
  "rpm",
];

const storePath: Record<UpstreamStore, string> = {
  oci: "upstreams",
  apt: "apt-upstreams",
  composer: "composer-upstreams",
  rpm: "rpm-upstreams",
};

export const storeOf = (ecosystem: UpstreamEcosystem): UpstreamStore =>
  ecosystem === "docker" || ecosystem === "helm" ? "oci" : ecosystem;

export const upstreamKeys = {
  all: (tenantId: string) => ["upstream-page", tenantId] as const,
  list: (tenantId: string, store: UpstreamStore) =>
    ["upstream-page", tenantId, "list", store] as const,
  credentials: (tenantId: string) =>
    ["upstream-page", tenantId, "credentials"] as const,
};

interface Page<T> {
  data: T[];
  meta?: { has_more?: boolean; next_cursor?: string };
}

async function readAll<T>(path: string): Promise<T[]> {
  const rows: T[] = [];
  let cursor: string | undefined;
  for (let i = 0; i < MAX_PAGES; i++) {
    const page = await request<Page<T>>(
      "GET",
      `${path}?limit=${PAGE_LIMIT}${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ""}`,
    );
    rows.push(...page.data);
    if (!page.meta?.has_more || !page.meta.next_cursor) break;
    cursor = page.meta.next_cursor;
  }
  return rows;
}

const tenantPath = (tenantId: string, tail: string) =>
  `/api/v1/tenants/${tenantId}/${tail}`;

export const upstreamsApi = {
  list: (tenantId: string, store: UpstreamStore) =>
    store === "oci"
      ? readAll<OciUpstream>(tenantPath(tenantId, storePath.oci))
      : readAll<SlugUpstream>(tenantPath(tenantId, storePath[store])),
  credentials: (tenantId: string) =>
    readAll<UpstreamCredential>(tenantPath(tenantId, "credentials")),
  create: (tenantId: string, input: CreateUpstreamInput) => {
    const { ecosystem, ...body } = input;
    return request<OciUpstream | SlugUpstream>(
      "POST",
      tenantPath(tenantId, storePath[storeOf(ecosystem)]),
      ecosystem === "docker" || ecosystem === "helm"
        ? { ...body, ecosystem }
        : body,
    );
  },
  remove: (tenantId: string, ecosystem: UpstreamEcosystem, id: string) =>
    request<void>(
      "DELETE",
      tenantPath(tenantId, `${storePath[storeOf(ecosystem)]}/${id}`),
    ),
};

/** One retry for a server error, none for a 4xx (a 403 will not change). */
const retry = (count: number, error: unknown) =>
  !(error instanceof APIError && error.status < 500) && count < 1;

const STALE = 30_000;

/** Normalizes one store's rows to the page's shape. */
export function toUpstreamRows(
  store: UpstreamStore,
  data: readonly (OciUpstream | SlugUpstream)[],
): UpstreamRow[] {
  return data.map((row) => {
    if ("hostname" in row) {
      return {
        id: row.id,
        ecosystem: row.ecosystem,
        name: row.name ?? "",
        address: row.hostname,
        kind: "mirror",
        target: row.upstream_host ?? "",
        created_at: row.created_at,
        ...(row.health ? { health: row.health } : {}),
      };
    }
    const kind = row.kind ?? "mirror";
    return {
      id: row.id,
      ecosystem: store as UpstreamEcosystem,
      name: row.name ?? "",
      address: row.slug ?? "",
      kind,
      target: kind === "published" ? "" : (row.upstream_base ?? ""),
      created_at: row.created_at ?? "",
    };
  });
}

export interface StoreState {
  store: UpstreamStore;
  isPending: boolean;
  error: unknown;
}

/** Every store's rows, read in parallel. A store that failed leaves the others usable (see `failed`). */
export function useUpstreamRows(tenantId: string, enabled: boolean) {
  const results = useQueries({
    queries: STORES.map((store) => ({
      queryKey: upstreamKeys.list(tenantId, store),
      queryFn: () => upstreamsApi.list(tenantId, store),
      enabled,
      staleTime: STALE,
      retry,
    })),
  });
  const rows = results.flatMap((r, i) =>
    r.data ? toUpstreamRows(STORES[i]!, r.data) : [],
  );
  const failed = results.flatMap((r, i) =>
    r.isError ? [{ store: STORES[i]!, error: r.error }] : [],
  );
  return {
    rows,
    failed,
    isPending: enabled && results.some((r) => r.isPending),
    isFetching: results.some((r) => r.isFetching),
    /** Every store failed, so there is nothing to show. */
    allFailed: failed.length === STORES.length,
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

/** Which credential each upstream uses (and the fixed-registry ones by ecosystem). Needs credentials:read. */
export function useUpstreamCredentials(tenantId: string, enabled: boolean) {
  return useQuery({
    queryKey: upstreamKeys.credentials(tenantId),
    queryFn: () => upstreamsApi.credentials(tenantId),
    enabled,
    staleTime: STALE,
    retry,
  });
}

/** The shell's menu counts and the credentials page read their own keys: drop them with ours. */
function useRefresh(tenantId: string) {
  const client = useQueryClient();
  return () =>
    Promise.all([
      client.invalidateQueries({ queryKey: upstreamKeys.all(tenantId) }),
      client.invalidateQueries({ queryKey: ["upstreams", tenantId] }),
      client.invalidateQueries({ queryKey: ["apt-upstreams", tenantId] }),
      client.invalidateQueries({ queryKey: ["credentials", tenantId] }),
    ]);
}

export function useCreateUpstream(tenantId: string) {
  const refresh = useRefresh(tenantId);
  return useMutation({
    mutationFn: (input: CreateUpstreamInput) =>
      upstreamsApi.create(tenantId, input),
    onSuccess: refresh,
  });
}

export function useDeleteUpstream(tenantId: string) {
  const refresh = useRefresh(tenantId);
  return useMutation({
    mutationFn: (row: { ecosystem: UpstreamEcosystem; id: string }) =>
      upstreamsApi.remove(tenantId, row.ecosystem, row.id),
    onSuccess: refresh,
  });
}
