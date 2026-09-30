import { parsePackageQuery } from "../../lib/search-query";
import type { PackageSearchParams } from "../../lib/types-packages";

export interface PackageBrowserSelection {
  ecosystem?: string;
  name?: string;
  version?: string;
  path?: string;
}

/** unselected: nothing searched or linked. results: a search, no package picked. selected: split view. */
export type BrowserMode = "unselected" | "results" | "selected";

export function hasSelection(selected?: PackageBrowserSelection): boolean {
  return Boolean(selected?.ecosystem && selected?.name);
}

// Typing a query and clicking an ecosystem pill are both "a search"; a deep link to a package is not,
// but still opens the split view.
export function hasSearched(
  query: string,
  pills: ReadonlySet<string>,
): boolean {
  return Boolean(query.trim()) || pills.size > 0;
}

export function browserMode(
  query: string,
  pills: ReadonlySet<string>,
  selected?: PackageBrowserSelection,
): BrowserMode {
  if (hasSelection(selected)) return "selected";
  return hasSearched(query, pills) ? "results" : "unselected";
}

/** Active pills win over a typed `ecosystem:` qualifier; every other qualifier is kept. */
export function buildFilter(
  query: string,
  pills: ReadonlySet<string>,
): PackageSearchParams {
  const parsed = parsePackageQuery(query);
  return {
    ...parsed,
    ecosystem: pills.size > 0 ? [...pills].sort().join(",") : parsed.ecosystem,
  };
}

export const rowId = (p: { ecosystem: string; name: string }) =>
  `${p.ecosystem}:${p.name}`;
