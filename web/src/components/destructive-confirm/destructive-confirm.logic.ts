import type { DestructiveImpact } from "./destructive-confirm.types";

/** G-58, DCF-03: more than 1 tenant, more than 100 cached items, a credential used in 24 h, or bulk. */
export function requiresTypedName(impact: DestructiveImpact): boolean {
  return (
    impact.bulk === true ||
    impact.tenants > 1 ||
    impact.cachedItems > 100 ||
    impact.credentialUsedInLast24h
  );
}

/** Exact match after trimming, case sensitive (DCF-03). */
export function matchesTypedName(typed: string, phrase: string): boolean {
  return typed.trim() === phrase.trim();
}
