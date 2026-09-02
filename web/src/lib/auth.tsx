import { createContext, useContext, type ReactNode } from "react";
import {
  useQuery,
  useQueryClient,
  type UseQueryResult,
} from "@tanstack/react-query";

import { api, SIGN_IN_PATH } from "./api";
import type { Me } from "./types";

// meQueryKey is shared with anything that needs to invalidate identity
// after a mutation that could change it (there isn't one today — role
// changes take effect on the *next* request per internal/session's
// Verify doc, not this one — but the key stays centralized regardless).
export const meQueryKey = ["me"] as const;

export function useMeQuery(): UseQueryResult<Me, unknown> {
  return useQuery({
    queryKey: meQueryKey,
    queryFn: api.me,
    retry: false, // a 401 here means "signed out," not "try again"
    staleTime: 5 * 60 * 1000,
  });
}

interface AuthContextValue {
  me: Me;
}

const AuthContext = createContext<AuthContextValue | null>(null);

// AuthProvider assumes the query has already resolved successfully —
// the /dashboard layout route's loader (see routes/app.tsx) is what actually
// blocks on useMeQuery and redirects to "/" on failure, so by the time
// this mounts `me` is known good.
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
    throw new Error(
      "useAuth() called outside <AuthProvider> — every /dashboard/* screen needs one",
    );
  }
  return ctx;
}

// signOut calls the real logout endpoint (revokes server-side, clears
// the cookie — see internal/api/auth_middleware.go's logoutHandler),
// then clears the cached identity and does a full navigation back to
// sign-in. Exported standalone (not part of useAuth) since the topbar's
// sign-out control doesn't need anything else from the context.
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
