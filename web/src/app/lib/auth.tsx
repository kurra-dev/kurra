import { createContext, useContext, type ReactNode } from "react";
import {
  queryOptions,
  useQuery,
  useQueryClient,
  type UseQueryResult,
} from "@tanstack/react-query";

import { api } from "./api";
import { SIGN_IN_PATH } from "./paths";
import { hasTenant, type Me, type TenantMe } from "./types";

// Shared with anything that must invalidate identity after a mutation that could change it.
export const meQueryKey = ["me"] as const;

export const meOptions = queryOptions({
  queryKey: meQueryKey,
  queryFn: ({ signal }) => api.me(signal),
  retry: false, // a 401 means "signed out", not "try again"
  staleTime: 5 * 60 * 1000,
});

export function useMeQuery(): UseQueryResult<Me, unknown> {
  return useQuery(meOptions);
}

interface AuthContextValue {
  me: Me;
}

const AuthContext = createContext<AuthContextValue | null>(null);

// Assumes `me` already resolved: the _authenticated layout's beforeLoad blocks on it.
export function AuthProvider({
  me,
  children,
}: {
  me: Me;
  children: ReactNode;
}) {
  return <AuthContext.Provider value={{ me }}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) {
    throw new Error("useAuth() called outside <AuthProvider>");
  }
  return ctx;
}

/** The identity of a tenant page. Only for screens behind `requireTenant`, which keeps a session without one out. */
export function useTenantMe(): TenantMe {
  const { me } = useAuth();
  if (!hasTenant(me)) {
    throw new Error(
      "useTenantMe() called without a tenant: guard the route with requireTenant",
    );
  }
  return me;
}

// Revokes the session server-side (clears the cookie), drops the cached identity, then a full
// navigation to sign-in.
export async function signOut(queryClient: ReturnType<typeof useQueryClient>) {
  try {
    await fetch("/oauth/logout", {
      method: "POST",
      credentials: "include",
      headers: { "X-Kurra-Session": "1" },
    });
  } finally {
    queryClient.removeQueries({ queryKey: meQueryKey });
    window.location.href = SIGN_IN_PATH;
  }
}
