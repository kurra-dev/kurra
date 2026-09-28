import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { api } from "../api";

// Account screen — self-service tokens/sessions, scoped to the caller's
// own identity (internal/api/me_self_service.go). Deliberately not keyed
// by tenantID like tokensKey/usersKey elsewhere — these routes aren't
// tenant-scoped in the URL, and the data they return is per-caller, not
// per-tenant.
export const myTokensKey = ["me", "tokens"] as const;
export const mySessionsKey = ["me", "sessions"] as const;
export const myActivityKey = ["me", "activity"] as const;

// useMyTokens returns tokens across every tenant of the caller's own
// organization where their identity has an account (see
// listMyTokensHandler's doc), plus the tenants list needed to label
// each one — a person's account can genuinely span more than one
// tenant in the same org, and this avoids making them switch tenants
// repeatedly just to find a given token.
export function useMyTokens() {
  return useQuery({
    queryKey: myTokensKey,
    queryFn: api.myAccount.tokens,
  });
}

export function useCreateMyToken() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (name: string) => api.myAccount.createToken(name),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: myTokensKey }),
  });
}

export function useRevokeMyToken() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (tokenID: string) => api.myAccount.revokeToken(tokenID),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: myTokensKey }),
  });
}

export function useMySessions() {
  return useQuery({
    queryKey: mySessionsKey,
    queryFn: api.myAccount.sessions,
  });
}

export function useRevokeMySession() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (sessionID: string) => api.myAccount.revokeSession(sessionID),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: mySessionsKey }),
  });
}

export function useRevokeMyOtherSessions() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => api.myAccount.revokeOtherSessions(),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: mySessionsKey }),
  });
}

// useInfiniteMyActivity backs the Account screen's Activity tab — same
// cursor "Load more" pattern as useInfiniteTokens, following
// meta.next_cursor through the real k-way-merged pagination
// listMyActivityHandler now does (see that handler's doc). filters is
// part of the query key: changing the action/date filters starts a
// fresh paginated query rather than reusing a cached one scoped to the
// old filters.
export function useInfiniteMyActivity(filters: {
  action?: string;
  from?: string;
  to?: string;
}) {
  return useInfiniteQuery({
    queryKey: [...myActivityKey, filters] as const,
    queryFn: ({ pageParam }) =>
      api.myAccount.activity({ ...filters, cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (lastPage) =>
      lastPage.meta.has_more ? lastPage.meta.next_cursor : undefined,
  });
}

// Backs the org/tenant switcher's "+ Create organization" action — see
// api.myAccount.createOrganizationOnboardingToken's doc.
export function useCreateMyOrganizationOnboardingToken() {
  return useMutation({
    mutationFn: () => api.myAccount.createOrganizationOnboardingToken(),
  });
}
