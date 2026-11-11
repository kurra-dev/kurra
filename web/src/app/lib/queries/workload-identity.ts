// Access > Workload identity queries (enterprise/workloadidentity), all behind the workload_identity plan. A tenant's
// trust policies live under the tenant: workload_identity:read for reads, workload_identity:write plus
// service_principals:write for writes.
import {
  infiniteQueryOptions,
  queryOptions,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { request } from "../api";
import { queryString } from "../query-string";
import type {
  CreatePolicyInput,
  PolicyFilter,
  PolicyPage,
  TestPolicyInput,
  TestPolicyResponse,
  TrustPolicy,
  UpdatePolicyInput,
  WorkloadProvider,
} from "../types-workload-identity";
import type { ServicePrincipal } from "../types-service-principals";
import {
  servicePrincipalKeys,
  servicePrincipalsApi,
} from "./service-principals";

export const workloadIdentityKeys = {
  all: (tenantId: string) => ["workload-identity", tenantId] as const,
  providers: (tenantId: string) =>
    [...workloadIdentityKeys.all(tenantId), "providers"] as const,
  policies: (tenantId: string) =>
    [...workloadIdentityKeys.all(tenantId), "policies"] as const,
  list: (tenantId: string, filter: PolicyFilter) =>
    [
      ...workloadIdentityKeys.policies(tenantId),
      "list",
      {
        q: filter.q ?? "",
        providers: [...(filter.providers ?? [])].sort(),
      },
    ] as const,
};

const base = (tenantId: string) =>
  `/api/v1/tenants/${encodeURIComponent(tenantId)}/workload-identity`;
const policiesPath = (tenantId: string) => `${base(tenantId)}/trust-policies`;
const onePath = (tenantId: string, id: string) =>
  `${policiesPath(tenantId)}/${encodeURIComponent(id)}`;

/** The ledger's page size. */
export const POLICY_PAGE_SIZE = 50;

function listPath(tenantId: string, filter: PolicyFilter, cursor?: string) {
  return `${policiesPath(tenantId)}${queryString({
    limit: POLICY_PAGE_SIZE,
    cursor,
    q: filter.q?.trim(),
    provider: filter.providers?.join(","),
  })}`;
}

export const workloadIdentityApi = {
  providers: (tenantId: string, signal?: AbortSignal) =>
    request<{ data: WorkloadProvider[] }>(
      "GET",
      `${base(tenantId)}/providers`,
      undefined,
      { signal },
    ),
  list: (
    tenantId: string,
    filter: PolicyFilter,
    cursor?: string,
    signal?: AbortSignal,
  ) =>
    request<PolicyPage>("GET", listPath(tenantId, filter, cursor), undefined, {
      signal,
    }),
  create: (tenantId: string, body: CreatePolicyInput) =>
    request<TrustPolicy>("POST", policiesPath(tenantId), body),
  update: (tenantId: string, id: string, body: UpdatePolicyInput) =>
    request<TrustPolicy>("PATCH", onePath(tenantId, id), body),
  remove: (tenantId: string, id: string) =>
    request<void>("DELETE", onePath(tenantId, id)),
  test: (tenantId: string, body: TestPolicyInput) =>
    request<TestPolicyResponse>("POST", `${policiesPath(tenantId)}/test`, body),
};

/** The CI providers this server can verify tokens from. */
export const workloadProvidersOptions = (tenantId: string) =>
  queryOptions({
    queryKey: workloadIdentityKeys.providers(tenantId),
    queryFn: async ({ signal }) =>
      (await workloadIdentityApi.providers(tenantId, signal)).data,
    staleTime: 5 * 60 * 1000,
  });

export function useWorkloadProviders(tenantId: string, enabled: boolean) {
  return useQuery({ ...workloadProvidersOptions(tenantId), enabled });
}

/** The tenant's trust policies, newest first, a page at a time. */
export const trustPoliciesOptions = (tenantId: string, filter: PolicyFilter) =>
  infiniteQueryOptions({
    queryKey: workloadIdentityKeys.list(tenantId, filter),
    queryFn: ({ pageParam, signal }) =>
      workloadIdentityApi.list(tenantId, filter, pageParam, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) =>
      last.meta.has_more ? last.meta.next_cursor : undefined,
  });

export function useTrustPolicies(
  tenantId: string,
  filter: PolicyFilter,
  enabled: boolean,
) {
  return useInfiniteQuery({
    ...trustPoliciesOptions(tenantId, filter),
    enabled,
  });
}

/** The principals a policy can name: the tenant's live ones, a bounded read of the largest pages. */
const PRINCIPAL_PAGE_SIZE = 200;
const PRINCIPAL_PAGES = 5;

export function usePrincipalChoices(tenantId: string, enabled: boolean) {
  return useQuery({
    queryKey: [...servicePrincipalKeys.all(tenantId), "choices"] as const,
    queryFn: async (): Promise<ServicePrincipal[]> => {
      const out: ServicePrincipal[] = [];
      let cursor: string | undefined;
      for (let n = 0; n < PRINCIPAL_PAGES; n += 1) {
        const res = await servicePrincipalsApi.list(
          tenantId,
          cursor,
          PRINCIPAL_PAGE_SIZE,
        );
        out.push(...res.data);
        cursor = res.meta.has_more ? res.meta.next_cursor : undefined;
        if (!cursor) break;
      }
      return out;
    },
    enabled,
  });
}

function useInvalidate(tenantId: string) {
  const queryClient = useQueryClient();
  return () =>
    queryClient.invalidateQueries({
      queryKey: workloadIdentityKeys.policies(tenantId),
    });
}

export function useCreateTrustPolicy(tenantId: string) {
  const invalidate = useInvalidate(tenantId);
  return useMutation({
    mutationFn: (body: CreatePolicyInput) =>
      workloadIdentityApi.create(tenantId, body),
    onSuccess: invalidate,
  });
}

export function useUpdateTrustPolicy(tenantId: string) {
  const invalidate = useInvalidate(tenantId);
  return useMutation({
    mutationFn: ({ id, body }: { id: string; body: UpdatePolicyInput }) =>
      workloadIdentityApi.update(tenantId, id, body),
    onSuccess: invalidate,
  });
}

export function useDeleteTrustPolicy(tenantId: string) {
  const invalidate = useInvalidate(tenantId);
  return useMutation({
    mutationFn: (id: string) => workloadIdentityApi.remove(tenantId, id),
    onSettled: invalidate,
  });
}

/** A dry run: mints nothing and writes nothing. */
export function useTestTrustPolicy(tenantId: string) {
  return useMutation({
    mutationFn: (body: TestPolicyInput) =>
      workloadIdentityApi.test(tenantId, body),
  });
}
