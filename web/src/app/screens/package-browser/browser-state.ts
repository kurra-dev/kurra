export interface PackageBrowserSelection {
  ecosystem?: string;
  /** Picks the package published to a hosted registry over a mirror's of the same name. */
  hosted?: boolean;
  name?: string;
  version?: string;
  path?: string;
  /** Which registry's copy, when two registries cached the same version and path. */
  storage_key?: string;
}

/** unselected: nothing searched or linked. results: a search, no package picked. selected: split view. */
export type BrowserMode = "unselected" | "results" | "selected";

export function hasSelection(selected?: PackageBrowserSelection): boolean {
  return Boolean(selected?.ecosystem && selected?.name);
}

// Typing a query and clicking an ecosystem pill are both "a search" (a pill writes `ecosystem:` into the
// text); a deep link to a package is not, but still opens the split view.
export function hasSearched(query: string): boolean {
  return Boolean(query.trim());
}

/**
 * The search text a deep link to a package starts with when it carries no `q`: that package's ecosystem (and
 * `hosted:true` for a hosted one), until the first edit. "" when there is nothing to seed.
 */
export function seedText(
  query: string,
  selected?: PackageBrowserSelection,
): string {
  if (query || !selected?.ecosystem) return "";
  return selected.hosted
    ? `ecosystem:${selected.ecosystem} hosted:true`
    : `ecosystem:${selected.ecosystem}`;
}

export function browserMode(
  query: string,
  selected?: PackageBrowserSelection,
): BrowserMode {
  if (hasSelection(selected)) return "selected";
  return hasSearched(query) ? "results" : "unselected";
}

/** A mirror's package and a hosted package of the same name are two rows. */
export const rowId = (p: {
  ecosystem: string;
  name: string;
  hosted?: boolean;
}) =>
  p.hosted ? `hosted:${p.ecosystem}:${p.name}` : `${p.ecosystem}:${p.name}`;
