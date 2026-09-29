// Footer on the panel surface; two rows under 480 (`x-pagination` container, CC-59).
export const paginationRootClass = "@container/x-pagination w-full";

export const paginationNavClass =
  "flex min-h-[var(--row-h)] flex-wrap items-center gap-3 px-3 py-2 " +
  "@max-cq-sm/x-pagination:grid @max-cq-sm/x-pagination:grid-cols-[1fr_auto] " +
  "@max-cq-sm/x-pagination:[grid-template-areas:'rng_size'_'btns_btns']";

export const paginationSizeClass =
  "inline-flex items-center gap-2 text-small text-fg-muted @max-cq-sm/x-pagination:[grid-area:size]";

export const paginationSelectClass =
  "col-start-1 row-start-1 w-full min-w-0 text-body-medium [padding-inline-end:28px]";

// Reserves the widest option so the select never resizes (a native select sizes to its widest option).
export const paginationSizerClass =
  "invisible col-start-1 row-start-1 h-0 w-max overflow-hidden whitespace-nowrap text-body-medium [padding-inline:13px_29px]";

export const paginationRangeClass =
  "min-h-4 flex-1 text-center text-mono-small text-fg-muted " +
  "@max-cq-sm/x-pagination:[grid-area:rng] @max-cq-sm/x-pagination:text-start";

export const paginationButtonsClass =
  "inline-flex gap-2 @max-cq-sm/x-pagination:[grid-area:btns] @max-cq-sm/x-pagination:grid @max-cq-sm/x-pagination:grid-cols-2";

// Sticky is not allow-listed for this component yet; see the handoff notes.
// eslint-disable-next-line kurra/sticky-allowlist
export const paginationStickyClass = "sticky bottom-0 z-sticky bg-bg-surface";
