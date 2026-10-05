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
 * Full navigation to the existing sign-in, returning to `routerHref` (router-relative: basepath
 * stripped, search included) afterwards. A full navigation, not a router redirect: sign-in is another app.
 */
export function leaveToSignIn(routerHref: string): void {
  window.location.href = signInUrl(APP_BASE + routerHref);
}
