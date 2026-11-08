// The form is at most --form-max wide (FormLayout); the header cluster keeps the title and scope chip on one line.
export const rootClass = "max-w-none";
export const column = "w-full max-w-form min-w-0";
/** With `fill`: as wide as the page gives it, for a page that sets its own width; row descriptions run as wide too. */
export const fillColumn =
  "w-full min-w-0 [&_[data-slot=settings-row-description]]:max-w-none";
export const headerCluster = "flex min-w-0 flex-wrap items-center gap-2";
export const orgValue = "block text-small text-fg-muted";
export const chipFit = "h-auto min-h-5 max-w-full min-w-0 whitespace-normal";
export const comparisonWrap = "min-w-0";
export const cellRemove =
  "block rounded-control bg-diff-remove-bg px-2 py-1 text-fg-default";
export const cellAdd =
  "block rounded-control bg-diff-add-bg px-2 py-1 text-fg-default";
// Room for the label and a wrapped chip, so a row keeps its height inherited or overridden (G-83).
export const reservedChip = "[&_[data-slot=settings-row-heading]]:min-h-12";
// The action bar stacks under container 480 (SIH-09); the form footer's own tier is 360.
export const actionBar =
  "@max-cq-sm/vp:flex-col @max-cq-sm/vp:*:w-full @max-cq-sm/vp:[&>[data-slot=form-layout-status]]:mr-0";
