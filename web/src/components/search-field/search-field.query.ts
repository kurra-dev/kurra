/** Trim and collapse whitespace. Never changes the visible text. */
export function normalizeSearchQuery(query: string): string {
  return query.trim().replace(/\s+/g, " ");
}

/** Normalized and lowercased key for case-insensitive package matching (SRC-12). */
export function foldSearchQuery(query: string): string {
  return normalizeSearchQuery(query).toLowerCase();
}
