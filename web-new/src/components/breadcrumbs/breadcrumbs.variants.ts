// Whole literals so Tailwind sees them (CC-30).
export const rootClass = "block min-w-0 max-w-full";

// Narrow tier: the trail stays in the tree for screen readers (BRC-07).
export const listClass =
  "m-0 flex min-w-0 list-none flex-nowrap items-center p-0 text-crumb text-fg-muted @max-cq-sm/vp:sr-only";

export const itemClass =
  "inline-flex min-w-0 items-center not-first:before:px-2 not-first:before:text-fg-subtle not-first:before:content-['/'_/_'']";

export const linkClass =
  "block min-h-6 max-w-[24ch] overflow-hidden whitespace-nowrap rounded-sm [padding-block:2px] hover:text-fg-default hover:decoration-auto hover:underline not-hover:focus-visible:no-underline decoration-auto contrast-more:underline forced-colors:text-[LinkText]";

export const currentClass =
  "block min-w-0 truncate text-fg-default [font-weight:600]";

export const monoClass = "font-mono tabular-nums";

export const midClass = "inline-flex min-w-0 max-w-full";
export const midHeadClass = "min-w-0 truncate whitespace-pre";
export const midTailClass = "flex-none";

export const parentClass =
  "hidden min-h-6 max-w-[24ch] items-center gap-1 rounded-sm text-crumb @max-cq-sm/vp:inline-flex @max-cq-xs/vp:max-w-[20ch] pointer-coarse:min-target-touch";
export const parentTextClass = "min-w-0 truncate";

export const collapseClass =
  "inline-grid min-h-6 min-w-6 cursor-pointer place-items-center rounded-sm border-0 bg-transparent p-0 text-crumb text-fg-muted [font-weight:600] hover:bg-bg-subtle hover:text-fg-default focus-ring pointer-coarse:min-target-touch";

export const skeletonClass = "inline-block h-[14px] w-[80px] align-baseline";

export const menuClass = "mt-1 w-[200px] rounded-dialog p-1";
export const menuLinkClass =
  "h-8 min-h-0 w-full no-underline max-w-none px-2 text-crumb text-fg-muted data-[highlighted]:text-fg-default pointer-coarse:h-menu-link";
