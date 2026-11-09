/** Whose policy a page shows: this tenant's, or the organization's. */
export type PolicyLevel = "tenant" | "organization";

/**
 * The Compliance > Policies URL's query params. `level=organization` is only read to send an old link to
 * Organization > Policies, where the organization's policy now lives.
 */
export interface PoliciesSearch {
  level?: "organization";
}

/** Route `validateSearch`: unknown or malformed values are dropped, never thrown on (a stale link still opens). */
export function validatePoliciesSearch(
  search: Record<string, unknown>,
): PoliciesSearch {
  return search.level === "organization" ? { level: "organization" } : {};
}
