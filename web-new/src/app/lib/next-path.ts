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
