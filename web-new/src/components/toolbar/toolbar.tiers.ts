import type { ToolbarTier } from "./toolbar.types";

/** TLB-03 tier data (R-20). The one statement of the table; behavior reads it, never re-derives it. */
export const TOOLBAR_TIERS: readonly ToolbarTier[] = [
  {
    id: "stacked",
    minWidth: 0,
    rows: 2,
    inline: { filters: 0, sort: false, view: true, actions: false },
    filtersButton: "always",
  },
  {
    id: "collapsed",
    minWidth: 480,
    rows: 1,
    inline: { filters: 0, sort: false, view: true, actions: false },
    filtersButton: "always",
  },
  {
    id: "mid",
    minWidth: 720,
    rows: 1,
    inline: { filters: 1, sort: false, view: true, actions: false },
    filtersButton: "when-needed",
  },
  {
    id: "wide",
    minWidth: 1000,
    rows: 1,
    inline: { filters: 2, sort: true, view: true, actions: false },
    filtersButton: "when-needed",
  },
  {
    id: "full",
    minWidth: 1280,
    rows: 1,
    inline: { filters: 4, sort: true, view: true, actions: true },
    filtersButton: "when-needed",
  },
];

/** The widest tier whose `minWidth` is at most `width`; `null` (not measured) gives the widest (CC-63). */
export function resolveToolbarTier(
  width: number | null,
  tiers: readonly ToolbarTier[] = TOOLBAR_TIERS,
): ToolbarTier {
  const last = tiers[tiers.length - 1] as ToolbarTier;
  if (width === null) return last;
  let found = tiers[0] as ToolbarTier;
  for (const tier of tiers) if (width >= tier.minWidth) found = tier;
  return found;
}

/** Dev check for a `tiers` override: ascending widths, starting at 0. */
/* eslint-disable lingui/no-unlocalized-strings -- developer-facing diagnostics, never shown to people using the console */
export function validateTiers(tiers: readonly ToolbarTier[]): string | null {
  if (tiers.length === 0) return "Toolbar `tiers` is empty (TLB-14).";
  if (tiers[0]?.minWidth !== 0)
    return "The first Toolbar tier must start at minWidth 0 (TLB-14).";
  for (let i = 1; i < tiers.length; i += 1) {
    const prev = tiers[i - 1] as ToolbarTier;
    const tier = tiers[i] as ToolbarTier;
    if (tier.minWidth <= prev.minWidth)
      return `Toolbar tiers must ascend by minWidth: "${tier.id}" (${tier.minWidth}) follows "${prev.id}" (${prev.minWidth}) (TLB-14).`;
  }
  return null;
}
