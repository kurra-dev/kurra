import { redirect } from "@tanstack/react-router";
import type { QueryClient } from "@tanstack/react-query";

import { APIError, isUnauthorized } from "./api";
import { meOptions } from "./auth";
import { APP_BASE, signInUrl } from "./paths";
import { hasTenant, type Me, type TenantMe } from "./types";

/** The server's error code for a tenant route called by an organization session. */
export const NO_TENANT = "no_tenant";

/** A tenant page reached by a session with no tenant; the server answers the same (403 `no_tenant`). */
export class NoTenantError extends APIError {
  constructor() {
    super(403, NO_TENANT, "no tenant");
    this.name = "NoTenantError";
  }
}

export function isNoTenant(error: unknown): boolean {
  return error instanceof APIError && error.code === NO_TENANT;
}

/**
 * Route guard for every tenant page: a session with no tenant throws, and the router shows the No tenant page.
 * Return it as `{ me }` from `beforeLoad` so the loader and later guards see the narrowed identity.
 */
export function requireTenant(me: Me): TenantMe {
  if (!hasTenant(me)) throw new NoTenantError();
  return me;
}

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
    return await queryClient.ensureQueryData(meOptions);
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
  let me: Me | null;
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
