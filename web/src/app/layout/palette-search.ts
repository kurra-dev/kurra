import type { CommandPackage } from "@/components/command-palette";

import { APP_BASE } from "../lib/paths";
import { SEARCH_ITEM } from "./nav";

/** The Search page for `q`: this app's /packages?q=. */
export const searchPageHref = (q: string) =>
  `${APP_BASE}${SEARCH_ITEM.path}?q=${encodeURIComponent(q)}`;

/**
 * EXTENSION POINT (package results). The palette shows package rows when this returns a function that
 * resolves CommandPackage[] for a query (CMD-10). The old console's global search calls
 * GET /api/v1/tenants/{tenant}/artifacts?name=...&limit=6, but that response has neither a version nor a
 * verdict, which CommandPackage requires, so no rows are invented: the palette offers "Search packages for
 * ..." (the Search page) instead. Wire the Search page's package query here when it maps a verdict.
 */
export function usePaletteSearchPackages():
  | ((
      query: string,
      options: { signal: AbortSignal },
    ) => Promise<readonly CommandPackage[]>)
  | undefined {
  return undefined;
}
