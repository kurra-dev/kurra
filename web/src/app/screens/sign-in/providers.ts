import { useQuery } from "@tanstack/react-query";

import { APP_BASE } from "../../lib/paths";

/** Where the GitHub login endpoint sends the person afterwards: the validated address, else this app's home. */
export function githubLoginHref(next: string | undefined): string {
  return `/oauth/github/login?next=${encodeURIComponent(next ?? `${APP_BASE}/`)}`;
}

/** The sign-in methods this page knows how to start. Anything else the server lists is ignored. */
export interface SignInProviders {
  github: boolean;
}

export const signInProvidersKey = ["sign-in", "providers"] as const;

/**
 * GET /oauth/providers: public, answers before any session exists. The page builds its own link from the
 * provider id; it never navigates to a path the server sent.
 */
export async function fetchSignInProviders(): Promise<SignInProviders> {
  const res = await fetch("/oauth/providers", { credentials: "include" });
  if (!res.ok) throw new Error(`providers: HTTP ${res.status}`);
  const body: unknown = await res.json();
  const data = (body as { data?: unknown } | null)?.data;
  if (!Array.isArray(data)) throw new Error("providers: unexpected response");
  return {
    github: data.some((p) => (p as { id?: unknown } | null)?.id === "github"),
  };
}

export function useSignInProviders() {
  return useQuery({
    queryKey: signInProvidersKey,
    queryFn: fetchSignInProviders,
    retry: false,
    staleTime: 0,
  });
}
