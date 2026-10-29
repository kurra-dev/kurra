import { text } from "../registry-common/list-state";

/** The URL's params, every one optional: the bare route lists every key. */
export interface TenantSigningKeysSearch {
  /** Searches a key's name, key id, fingerprint and the registries it is on. */
  q?: string;
  /** The key open in the drawer (its fingerprint). */
  key?: string;
}

/** Route `validateSearch`: a stale or malformed value is dropped, never thrown on. */
export function validateTenantSigningKeysSearch(
  search: Record<string, unknown>,
): TenantSigningKeysSearch {
  return { q: text(search.q), key: text(search.key) };
}
