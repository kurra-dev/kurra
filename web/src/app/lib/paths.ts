import { APP_BASE } from "./app-base";
import { consoleNextPath } from "./next-path";

export { APP_BASE };

// This app's own sign-in page (routes/sign-in.tsx).
export const SIGN_IN_PATH = `${APP_BASE}/sign-in`;

/** The sign-in URL that returns to `requested` (an absolute path, e.g. "/dashboard/packages?q=x"). */
export function signInUrl(requested: string): string {
  const next = consoleNextPath(requested);
  return next === undefined
    ? SIGN_IN_PATH
    : `${SIGN_IN_PATH}?next=${encodeURIComponent(next)}`;
}

/** Full navigation to sign-in, returning to the current URL afterwards. */
export function goToSignIn(): void {
  const { pathname, search } = window.location;
  window.location.href = signInUrl(pathname + search);
}
