// Organization > Settings > Workload identity queries (enterprise/workloadidentity). Every route is organization scoped and
// needs workload_identity:read (reads) or workload_identity:write (writes) and the workload_identity plan. Creating or
// changing a policy also needs service_principals:write in the tenant the policy belongs to.
import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { APIError, request } from "../api";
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
  const params = new URLSearchParams({ limit: String(POLICY_PAGE_SIZE) });
  if (cursor) params.set("cursor", cursor);
  if (filter.q?.trim()) params.set("q", filter.q.trim());
  if (filter.providers && filter.providers.length > 0)
    params.set("provider", filter.providers.join(","));
  if (filter.tenantId) params.set("tenant_id", filter.tenantId);
  return `${policiesPath(orgId)}?${params.toString()}`;
}

export const workloadIdentityApi = {
  providers: (orgId: string) =>
    request<{ data: WorkloadProvider[] }>("GET", `${base(orgId)}/providers`),
  list: (orgId: string, filter: PolicyFilter, cursor?: string) =>
    request<PolicyPage>("GET", listPath(orgId, filter, cursor)),
  create: (orgId: string, body: CreatePolicyInput) =>
    request<TrustPolicy>("POST", policiesPath(orgId), body),
  update: (orgId: string, id: string, body: UpdatePolicyInput) =>
    request<TrustPolicy>("PATCH", onePath(orgId, id), body),
  remove: (orgId: string, id: string) =>
    request<void>("DELETE", onePath(orgId, id)),
  test: (orgId: string, body: TestPolicyInput) =>
    request<TestPolicyResponse>("POST", `${policiesPath(orgId)}/test`, body),
};

/** One retry for a server error, none for a 4xx (a 403 will not change). */
const retry = (count: number, error: unknown) =>
  !(error instanceof APIError && error.status < 500) && count < 1;

/** The CI providers this server can verify tokens from (workload_identity:read). */
export function useWorkloadProviders(orgId: string, enabled: boolean) {
  return useQuery({
    queryKey: workloadIdentityKeys.providers(orgId),
    queryFn: async () => (await workloadIdentityApi.providers(orgId)).data,
    enabled,
    retry,
    staleTime: 5 * 60 * 1000,
  });
}

/** The organization's trust policies, newest first, a page at a time (workload_identity:read). */
export function useTrustPolicies(
  orgId: string,
  filter: PolicyFilter,
  enabled: boolean,
) {
  return useInfiniteQuery({
    queryKey: workloadIdentityKeys.list(orgId, filter),
    queryFn: ({ pageParam }) =>
      workloadIdentityApi.list(orgId, filter, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) =>
      last.meta.has_more ? last.meta.next_cursor : undefined,
    enabled,
    retry,
    retryDelay: 400,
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
    retry,
    retryDelay: 400,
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
