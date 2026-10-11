/** The URL's query params. `level` picks whose policy is shown; absent means this tenant. */
export interface PoliciesSearch {
  level?: "organization";
}

/** Route `validateSearch`: unknown or malformed values are dropped, never thrown on (a stale link still opens). */
export function validatePoliciesSearch(
  search: Record<string, unknown>,
): PoliciesSearch {
  return search.level === "organization" ? { level: "organization" } : {};
}
