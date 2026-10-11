import { useCallback } from "react";
import { useRouter } from "@tanstack/react-router";

import { APP_BASE } from "../lib/paths";

/** Whether `href` is a page of this app (a router navigation) rather than of the old console. */
export function isAppHref(href: string): boolean {
  try {
    const { pathname, origin } = new URL(href, window.location.origin);
    return (
      origin === window.location.origin &&
      (pathname === APP_BASE || pathname.startsWith(`${APP_BASE}/`))
    );
  } catch {
    return false;
  }
}

/** Navigate to an absolute href: the router for this app's pages, a full navigation for everything else. */
export function useNavigateToHref() {
  // A screen rendered on its own (tests) has no router: it falls back to a full navigation.
  const router = useRouter({ warn: false }) as
    ReturnType<typeof useRouter> | undefined;
  return useCallback(
    (href: string) => {
      if (!router || !isAppHref(href)) {
        window.location.assign(href);
        return;
      }
      const url = new URL(href, window.location.origin);
      const to = url.pathname.slice(APP_BASE.length) || "/";
      void router.navigate({
        to: to as never,
        search: Object.fromEntries(url.searchParams) as never,
      });
    },
    [router],
  );
}
