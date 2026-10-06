import { APP_BASE, LEGACY_APP_BASE } from "./app-base";

// Mirrors internal/githubauth.isSafeRedirectPath: an
// app-relative path only, never something a browser reads as absolute. Returns the SANITIZED value to
// navigate with (or undefined), not a boolean: the caller must use what this returns, not the raw input.
//
// Security-audit finding 6: the WHATWG URL parser (what `window.location.href = ...` uses) strips ASCII
// tab, newline and CR before parsing, so "/\t/evil.com" passes a naive check yet becomes "//evil.com".
// Strip first, validate the stripped string, hand that back.
export function safeNextPath(raw: unknown): string | undefined {
  if (typeof raw !== "string") return undefined;
  const stripped = raw.replace(/[\t\n\r]/g, "");
  if (
    stripped.startsWith("/") &&
    !stripped.startsWith("//") &&
    !stripped.includes("\\")
  ) {
    return stripped;
  }
  return undefined;
}

// Where a person can be sent back to after sign-in: a page of this console. Anything else (an API path, a
// registry path, another site's address) is refused even though it is same-origin: a sign-in page has no
// business sending someone there.
const SIGN_IN_ROUTE = `${APP_BASE}/sign-in`;

function under(path: string, prefix: string): boolean {
  return (
    path === prefix ||
    path.startsWith(`${prefix}/`) ||
    path.startsWith(`${prefix}?`) ||
    path.startsWith(`${prefix}#`)
  );
}

// A return address made before the console moved (a stale cookie or link) reads as the same page at the new base.
function fromLegacyBase(path: string): string {
  return under(path, LEGACY_APP_BASE)
    ? `${APP_BASE}${path.slice(LEGACY_APP_BASE.length)}`
    : path;
}

// Percent-encoded dots and slashes count as what they decode to: a server or proxy may normalize them.
function hasDotSegment(pathname: string): boolean {
  let decoded = pathname;
  for (let i = 0; i < 3; i += 1) {
    try {
      const next = decodeURIComponent(decoded);
      if (next === decoded) break;
      decoded = next;
    } catch {
      return true; // malformed escapes: not a path we produced
    }
  }
  return decoded
    .replace(/\\/g, "/")
    .split("/")
    .some((segment) => segment === ".." || segment === ".");
}

/**
 * `safeNextPath` narrowed to where sign-in may return to: a page of this console (/dashboard/...), with no dot
 * segments, and never the sign-in page itself (a loop). An address under the console's old base
 * (/dashboard-new/...) is accepted and returned at the current base. Returns the sanitized value or undefined.
 */
export function consoleNextPath(raw: unknown): string | undefined {
  const safe = safeNextPath(raw);
  if (safe === undefined) return undefined;
  const path = fromLegacyBase(safe);
  if (!under(path, APP_BASE)) return undefined;
  const pathname = path.split(/[?#]/, 1)[0] ?? "";
  if (hasDotSegment(pathname)) return undefined;
  const lower = pathname.toLowerCase().replace(/\/+$/, "");
  if (lower === SIGN_IN_ROUTE) return undefined;
  return path;
}
