import type { QueryClient } from "@tanstack/react-query";

import { api } from "./api";
import { meQueryKey } from "./auth";
import { APP_BASE, signInUrl } from "./paths";
import type { Me } from "./types";

/** The signed-in identity (cached), or null when there is no session or the call failed. */
export async function ensureMe(queryClient: QueryClient): Promise<Me | null> {
  try {
    return await queryClient.ensureQueryData({
      queryKey: meQueryKey,
      queryFn: api.me,
    });
  } catch {
    return null;
  }
}

/**
 * Full navigation to the existing sign-in, returning to `routerHref` (router-relative: basepath
 * stripped, search included) afterwards. A full navigation, not a router redirect: sign-in is another app.
 */
export function leaveToSignIn(routerHref: string): void {
  window.location.href = signInUrl(APP_BASE + routerHref);
}
