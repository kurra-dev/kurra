// Organization > Settings > Workload identity queries (enterprise/workloadidentity). Every route is organization scoped and
// needs workload_identity:read (reads) or workload_identity:write (writes) and the workload_identity plan. Creating or
// changing a policy also needs service_principals:write in the tenant the policy belongs to.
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
  all: (orgId: string) => ["workload-identity", orgId] as const,
  providers: (orgId: string) =>
    [...workloadIdentityKeys.all(orgId), "providers"] as const,
  policies: (orgId: string) =>
    [...workloadIdentityKeys.all(orgId), "policies"] as const,
  list: (orgId: string, filter: PolicyFilter) =>
    [
      ...workloadIdentityKeys.policies(orgId),
      "list",
      {
        q: filter.q ?? "",
        providers: [...(filter.providers ?? [])].sort(),
        tenantId: filter.tenantId ?? "",
      },
    ] as const,
};

const base = (orgId: string) =>
  `/api/v1/organizations/${encodeURIComponent(orgId)}/workload-identity`;
const policiesPath = (orgId: string) => `${base(orgId)}/trust-policies`;
const onePath = (orgId: string, id: string) =>
  `${policiesPath(orgId)}/${encodeURIComponent(id)}`;

/** The ledger's page size. */
export const POLICY_PAGE_SIZE = 50;

function listPath(orgId: string, filter: PolicyFilter, cursor?: string) {
  return `${policiesPath(orgId)}${queryString({
    limit: POLICY_PAGE_SIZE,
    cursor,
    q: filter.q?.trim(),
    provider: filter.providers?.join(","),
    tenant_id: filter.tenantId,
  })}`;
}

export const workloadIdentityApi = {
  providers: (orgId: string, signal?: AbortSignal) =>
    request<{ data: WorkloadProvider[] }>(
      "GET",
      `${base(orgId)}/providers`,
      undefined,
      { signal },
    ),
  list: (
    orgId: string,
    filter: PolicyFilter,
    cursor?: string,
    signal?: AbortSignal,
  ) =>
    request<PolicyPage>("GET", listPath(orgId, filter, cursor), undefined, {
      signal,
    }),
  create: (orgId: string, body: CreatePolicyInput) =>
    request<TrustPolicy>("POST", policiesPath(orgId), body),
  update: (orgId: string, id: string, body: UpdatePolicyInput) =>
    request<TrustPolicy>("PATCH", onePath(orgId, id), body),
  remove: (orgId: string, id: string) =>
    request<void>("DELETE", onePath(orgId, id)),
  test: (orgId: string, body: TestPolicyInput) =>
    request<TestPolicyResponse>("POST", `${policiesPath(orgId)}/test`, body),
};

/** The CI providers this server can verify tokens from (workload_identity:read). */
export const workloadProvidersOptions = (orgId: string) =>
  queryOptions({
    queryKey: workloadIdentityKeys.providers(orgId),
    queryFn: async ({ signal }) =>
      (await workloadIdentityApi.providers(orgId, signal)).data,
    staleTime: 5 * 60 * 1000,
  });

export function useWorkloadProviders(orgId: string, enabled: boolean) {
  return useQuery({ ...workloadProvidersOptions(orgId), enabled });
}

/** The organization's trust policies, newest first, a page at a time (workload_identity:read). */
export const trustPoliciesOptions = (orgId: string, filter: PolicyFilter) =>
  infiniteQueryOptions({
    queryKey: workloadIdentityKeys.list(orgId, filter),
    queryFn: ({ pageParam, signal }) =>
      workloadIdentityApi.list(orgId, filter, pageParam, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) =>
      last.meta.has_more ? last.meta.next_cursor : undefined,
  });

export function useTrustPolicies(
  orgId: string,
  filter: PolicyFilter,
  enabled: boolean,
) {
  return useInfiniteQuery({ ...trustPoliciesOptions(orgId, filter), enabled });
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

function useInvalidate(orgId: string) {
  const queryClient = useQueryClient();
  return () =>
    queryClient.invalidateQueries({
      queryKey: workloadIdentityKeys.policies(orgId),
    });
}

export function useCreateTrustPolicy(orgId: string) {
  const invalidate = useInvalidate(orgId);
  return useMutation({
    mutationFn: (body: CreatePolicyInput) =>
      workloadIdentityApi.create(orgId, body),
    onSuccess: invalidate,
  });
}

export function useUpdateTrustPolicy(orgId: string) {
  const invalidate = useInvalidate(orgId);
  return useMutation({
    mutationFn: ({ id, body }: { id: string; body: UpdatePolicyInput }) =>
      workloadIdentityApi.update(orgId, id, body),
    onSuccess: invalidate,
  });
}

export function useDeleteTrustPolicy(orgId: string) {
  const invalidate = useInvalidate(orgId);
  return useMutation({
    mutationFn: (id: string) => workloadIdentityApi.remove(orgId, id),
    onSettled: invalidate,
  });
}

/** A dry run: mints nothing and writes nothing. */
export function useTestTrustPolicy(orgId: string) {
  return useMutation({
    mutationFn: (body: TestPolicyInput) =>
      workloadIdentityApi.test(orgId, body),
  });
}
