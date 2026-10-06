// Mirrors internal/githubauth.isSafeRedirectPath and web/src/routes/index.tsx's safeNextPath: an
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

// The two consoles a person can be sent back to after sign-in. Anything else (an API path, a registry
// path, another site's address) is refused even though it is same-origin: a sign-in page has no business
// sending someone there.
const CONSOLE_PREFIXES = ["/dashboard-new", "/dashboard"] as const;
const SIGN_IN_ROUTE = "/dashboard-new/sign-in";

function inConsole(path: string): boolean {
  return CONSOLE_PREFIXES.some(
    (prefix) =>
      path === prefix ||
      path.startsWith(`${prefix}/`) ||
      path.startsWith(`${prefix}?`) ||
      path.startsWith(`${prefix}#`),
  );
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
 * `safeNextPath` narrowed to where sign-in may return to: a page of this console (/dashboard-new/...) or the
 * classic one (/dashboard/...), with no dot segments, and never the sign-in page itself (a loop). Returns the
 * sanitized value or undefined.
 */
export function consoleNextPath(raw: unknown): string | undefined {
  const path = safeNextPath(raw);
  if (path === undefined || !inConsole(path)) return undefined;
  const pathname = path.split(/[?#]/, 1)[0] ?? "";
  if (hasDotSegment(pathname)) return undefined;
  const lower = pathname.toLowerCase().replace(/\/+$/, "");
  if (lower === SIGN_IN_ROUTE) return undefined;
  return path;
}
