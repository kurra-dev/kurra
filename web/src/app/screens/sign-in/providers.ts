import { useQuery } from "@tanstack/react-query";

import { APP_BASE } from "../../lib/paths";

/** Where the GitHub login endpoint sends the person afterwards: the validated address, else this app's home. */
export function githubLoginHref(next: string | undefined): string {
  return `/oauth/github/login?next=${encodeURIComponent(next ?? `${APP_BASE}/`)}`;
}

// The only single sign-on login path the page follows: a connection id and nothing else.
const SSO_LOGIN_PATH = /^\/sso\/([0-9a-f-]{36})\/login$/;

/** The instance's single sign-on connection, set in the server's config file. */
export interface SsoSignIn {
  /** The connection's display name, when the server gave one. */
  name?: string;
  /** The connection id, taken from the server's login path once it matched. */
  connectionId: string;
}

/** The sign-in methods this page knows how to start. Anything else the server lists is ignored. */
export interface SignInProviders {
  github: boolean;
  sso?: SsoSignIn;
}

/** The single sign-on login path, rebuilt from the validated connection id. */
export function ssoLoginHref(sso: SsoSignIn): string {
  return `/sso/${sso.connectionId}/login`;
}

function parseSso(entry: unknown): SsoSignIn | undefined {
  const e = entry as { id?: unknown; name?: unknown; login_url?: unknown };
  if (e?.id !== "sso" || typeof e.login_url !== "string") return undefined;
  const id = SSO_LOGIN_PATH.exec(e.login_url)?.[1];
  if (!id) return undefined;
  const name = typeof e.name === "string" ? e.name.trim() : "";
  return name ? { connectionId: id, name } : { connectionId: id };
}

export const signInProvidersKey = ["sign-in", "providers"] as const;

/**
 * GET /oauth/providers: public, answers before any session exists. The page builds its own link from the
 * provider id; it never navigates to a path the server sent. The single sign-on entry counts only when its path
 * is exactly `/sso/<connection id>/login`, and the link is rebuilt from that id.
 */
export async function fetchSignInProviders(): Promise<SignInProviders> {
  const res = await fetch("/oauth/providers", { credentials: "include" });
  if (!res.ok) throw new Error(`providers: HTTP ${res.status}`);
  const body: unknown = await res.json();
  const data = (body as { data?: unknown } | null)?.data;
  if (!Array.isArray(data)) throw new Error("providers: unexpected response");
  const sso = data.map(parseSso).find((s) => s !== undefined);
  return {
    github: data.some((p) => (p as { id?: unknown } | null)?.id === "github"),
    ...(sso ? { sso } : {}),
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
