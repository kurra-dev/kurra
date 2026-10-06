import { redirect } from "@tanstack/react-router";
import type { QueryClient } from "@tanstack/react-query";

import { api, APIError, isUnauthorized } from "./api";
import { meQueryKey } from "./auth";
import { APP_BASE, signInUrl } from "./paths";
import type { Me } from "./types";

/** A direct visit to a page the person lacks the permission for (see requirePermission). */
export class ForbiddenError extends APIError {
  permission: string;
  navId?: string;
  constructor(permission: string, navId?: string) {
    super(403, "forbidden", "forbidden");
    this.name = "ForbiddenError";
    this.permission = permission;
    this.navId = navId;
  }
}

/**
 * The signed-in identity (cached), or null when there is no session (401). Any other failure (the server is down,
 * an unexpected error) throws, so the router shows the matching error page instead of sending a signed-in person
 * to sign in again.
 */
export async function ensureMe(queryClient: QueryClient): Promise<Me | null> {
  try {
    return await queryClient.ensureQueryData({
      queryKey: meQueryKey,
      queryFn: api.me,
    });
  } catch (error) {
    if (isUnauthorized(error)) return null;
    throw error;
  }
}

/**
 * Route guard for a page whose menu item is gated by `permission`: a direct visit without it throws, and the router
 * shows the 403 page. `navId` names the area (a NAV_ITEMS id) so the page can say which one. The server stays the
 * real gate.
 */
export function requirePermission(
  me: Me,
  permission: string,
  navId?: string,
): void {
  if (!me.permissions.includes(permission)) {
    throw new ForbiddenError(permission, navId);
  }
}

/**
 * The sign-in page's guard: someone who already has a session has nothing to do there. They go to `next`
 * (already validated by the caller; a full navigation, since it may be the classic console) or, without one,
 * to the app's home. A failing identity call is not an error here: the page shows its own state.
 */
export async function leaveSignInIfSignedIn(
  queryClient: QueryClient,
  next: string | undefined,
): Promise<void> {
  let me: Me | null = null;
  try {
    me = await ensureMe(queryClient);
  } catch {
    return;
  }
  if (!me) return;
  if (next !== undefined) {
    window.location.replace(next);
    // Never resolves: the page is unloading, so nothing renders meanwhile.
    return new Promise<never>(() => {});
  }
  throw redirect({ to: "/" });
}

/**
 * Full navigation to the sign-in page, returning to `routerHref` (router-relative: basepath stripped, search
 * included) afterwards. A full navigation so no cached identity or half-loaded page survives into sign-in.
 */
export function leaveToSignIn(routerHref: string): void {
  window.location.href = signInUrl(APP_BASE + routerHref);
}
