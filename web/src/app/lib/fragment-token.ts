import { useCallback, useState } from "react";
import { useRouter } from "@tanstack/react-router";

/** The `token` parameter of a URL fragment such as `#token=abc`; empty when there is none. */
export function readFragmentToken(hash: string): string {
  return new URLSearchParams(hash.replace(/^#/, "")).get("token") ?? "";
}

/**
 * The one-time token the GitHub sign-in puts in the address fragment. A fragment is never sent to the server, a
 * proxy or a referrer, unlike a query string. The token is read once into memory; `strip` replaces the history
 * entry with the same address minus the fragment, so it is not left in the address bar or the history either.
 */
export function useFragmentToken(): { token: string; strip: () => void } {
  const router = useRouter();
  const [token] = useState(() => readFragmentToken(window.location.hash));
  const strip = useCallback(() => {
    const { pathname, search } = window.location;
    router.history.replace(pathname + search);
  }, [router]);
  return { token, strip };
}
