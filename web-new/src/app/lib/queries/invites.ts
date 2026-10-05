// Invitations of the signed-in person (GET /api/v1/me/invites) and the GitHub onboarding calls of a signed-out
// browser. None is tenant scoped in the URL, so none is keyed by tenant.
import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";

import { APIError, request, unwrap } from "../api";
import { meQueryKey } from "../auth";
import type {
  AcceptedInvite,
  MyInvite,
  OnboardingInfo,
} from "../types-invites";
import { shellKeys } from "./shell";

export const inviteKeys = {
  mine: ["me", "invites"] as const,
  onboarding: (token: string) => ["onboarding", token] as const,
};

const ONBOARDING = "/oauth/github/onboarding";

export const inviteApi = {
  mine: () =>
    request<{ data: MyInvite[] }>("GET", "/api/v1/me/invites").then(unwrap),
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
  onboardingInfo: (token: string) =>
    request<OnboardingInfo>(
      "GET",
      `${ONBOARDING}?token=${encodeURIComponent(token)}`,
    ),
  onboardingAcceptInvite: (input: { token: string; invite_id: string }) =>
    request<{ ok: true }>("POST", `${ONBOARDING}/accept-invite`, input),
  onboardingCreate: (input: {
    token: string;
    org_name: string;
    tenant_name: string;
  }) => request<{ ok: true }>("POST", ONBOARDING, input),
};

/** One retry for a server error, none for a 4xx (a 403 or 404 will not change). */
const retry = (count: number, error: unknown) =>
  !(error instanceof APIError && error.status < 500) && count < 1;

/** Invitations waiting for the caller. Empty when there are none, or the account has no GitHub identity. */
export function useMyInvites() {
  return useQuery({
    queryKey: inviteKeys.mine,
    queryFn: inviteApi.mine,
    retry,
    retryDelay: 400,
    staleTime: 60 * 1000,
  });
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
    queryFn: () => inviteApi.onboardingInfo(token),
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
