/* eslint-disable kurra/sticky-allowlist -- the strings name the mechanisms, they are not classes */
/** The only surfaces allowed to stay in view while the page scrolls (FAB-04). */
export type FixedSurface = "bulk-bar" | "form-footer" | "toast-region";

export const FIXED_SURFACES: readonly FixedSurface[] = [
  "bulk-bar",
  "form-footer",
  "toast-region",
];

export const FIXED_SURFACE_MECHANISM = {
  "bulk-bar": "sticky",
  "form-footer": "sticky",
  "toast-region": "fixed",
} as const;

/** Combined sticky height as a percent of the viewport (G-81); equals the `--sticky-cap` token. */
export const STICKY_BUDGET_PERCENT = 40 as const;

/** At most one fixed bottom bar at a time (FAB-04). */
export const FIXED_BOTTOM_BAR_LIMIT = 1 as const;
