// Invitations of the signed-in person (GET /api/v1/me/invites) and the GitHub onboarding calls of a signed-out
// browser. None is tenant scoped in the URL, so none is keyed by tenant.
import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";

import { request, unwrap } from "../api";
import { meQueryKey } from "../auth";
import type {
  AcceptedInvite,
  MyInvite,
  OnboardingInfo,
} from "../types-invites";
import { TOKEN_HEADER } from "./select-organization";
import { shellKeys } from "./shell";

export const inviteKeys = {
  mine: ["me", "invites"] as const,
  onboarding: (token: string) => ["onboarding", token] as const,
};

const ONBOARDING = "/oauth/github/onboarding";

export const inviteApi = {
  mine: (signal?: AbortSignal) =>
    request<{ data: MyInvite[] }>("GET", "/api/v1/me/invites", undefined, {
      signal,
    }).then(unwrap),
  accept: (id: string) =>
    request<AcceptedInvite>(
      "POST",
      `/api/v1/me/invites/${encodeURIComponent(id)}/accept`,
    ),
  decline: (id: string) =>
    request<void>(
      "POST",
      `/api/v1/me/invites/${encodeURIComponent(id)}/decline`,
    ),
  onboardingInfo: (token: string, signal?: AbortSignal) =>
    request<OnboardingInfo>("GET", ONBOARDING, undefined, {
      signal,
      headers: { [TOKEN_HEADER]: token },
    }),
  onboardingAcceptInvite: (input: { token: string; invite_id: string }) =>
    request<{ ok: true }>("POST", `${ONBOARDING}/accept-invite`, input),
  onboardingCreate: (input: {
    token: string;
    org_name: string;
    tenant_name: string;
  }) => request<{ ok: true }>("POST", ONBOARDING, input),
};

export const myInvitesOptions = () =>
  queryOptions({
    queryKey: inviteKeys.mine,
    queryFn: ({ signal }) => inviteApi.mine(signal),
    staleTime: 60 * 1000,
  });

/** Invitations waiting for the caller. Empty when there are none, or the account has no GitHub identity. */
export function useMyInvites() {
  return useQuery(myInvitesOptions());
}

// Joining a tenant changes the caller's identity, organizations and tenants, so their caches go stale.
function invalidateMembership(client: QueryClient) {
  return Promise.all([
    client.invalidateQueries({ queryKey: inviteKeys.mine }),
    client.invalidateQueries({ queryKey: meQueryKey, exact: true }),
    client.invalidateQueries({ queryKey: shellKeys.organizations }),
    client.invalidateQueries({ queryKey: ["my-tenants"] }),
    client.invalidateQueries({ queryKey: ["org-tenants"] }),
  ]);
}

export function useAcceptMyInvite() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: inviteApi.accept,
    onSuccess: () => invalidateMembership(client),
  });
}

export function useDeclineMyInvite() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: inviteApi.decline,
    onSuccess: () => client.invalidateQueries({ queryKey: inviteKeys.mine }),
  });
}

/** The onboarding token is single use for the final calls, but reading who it belongs to is repeatable. */
export function useOnboardingInfo(token: string) {
  return useQuery({
    queryKey: inviteKeys.onboarding(token),
    queryFn: ({ signal }) => inviteApi.onboardingInfo(token, signal),
    enabled: token !== "",
    retry: false,
    staleTime: Infinity,
    gcTime: 0,
  });
}

export function useOnboardingAcceptInvite() {
  return useMutation({ mutationFn: inviteApi.onboardingAcceptInvite });
}

export function useOnboardingCreate() {
  return useMutation({ mutationFn: inviteApi.onboardingCreate });
}
