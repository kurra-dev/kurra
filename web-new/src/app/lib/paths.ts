import { safeNextPath } from "./next-path";

// Where this app is served (vite.app.config.ts `base`, the router basepath, the Go server's mount).
export const APP_BASE = "/dashboard-new";

// The existing app's sign-in. The new app has no sign-in of its own yet: it hands off to /dashboard/ and
// the session cookie (same origin) carries back.
export const SIGN_IN_PATH = "/dashboard/";

/** The sign-in URL that returns to `requested` (an absolute path, e.g. "/dashboard-new/packages?q=x"). */
export function signInUrl(requested: string): string {
  const next = safeNextPath(requested);
  return next === undefined
    ? SIGN_IN_PATH
    : `${SIGN_IN_PATH}?next=${encodeURIComponent(next)}`;
}

/** Full navigation to sign-in, returning to the current URL afterwards. */
export function goToSignIn(): void {
  const { pathname, search } = window.location;
  window.location.href = signInUrl(pathname + search);
}
