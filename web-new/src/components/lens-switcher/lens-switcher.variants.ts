// Track on --bg-subtle; segment height is the control height less the 2px track inset on both sides.
export const trackClass =
  "inline-flex rounded-control bg-bg-subtle [gap:2px] [padding:2px]";

export const segmentClass = [
  "box-border inline-flex h-[calc(var(--control-h)-4px)] cursor-pointer appearance-none items-center text-start gap-2 whitespace-nowrap rounded-sm border border-transparent bg-transparent px-3 compact:px-2",
  "text-body-medium text-fg-muted focus-ring",
  "transition-colors duration-fast motion-reduce:transition-none",
  "hover:text-fg-default hover:not-aria-checked:not-aria-disabled:bg-bg-inset",
  "aria-checked:border-border-default aria-checked:bg-bg-surface aria-checked:text-fg-default aria-checked:text-body-strong contrast-more:aria-checked:border-border-strong",
  "active:not-aria-disabled:bg-bg-inset",
  "aria-disabled:cursor-not-allowed aria-disabled:border-dashed aria-disabled:border-border-disabled aria-disabled:bg-transparent aria-disabled:text-fg-disabled",
  "forced-colors:aria-checked:border-[Highlight] forced-colors:aria-disabled:text-[GrayText]",
  "@max-cq-sm/vp:w-(--control-h) @max-cq-sm/vp:justify-center @max-cq-sm/vp:px-0 @max-cq-sm/vp:compact:px-0",
].join(" ");

// A hidden semibold copy in the same grid cell reserves the selected width (G-83).
export const labelClass =
  "inline-grid [&>span]:[grid-area:1/1] [&>span]:whitespace-nowrap after:pointer-events-none after:invisible after:h-0 after:select-none after:whitespace-nowrap after:font-semibold after:leading-[0] after:content-[attr(data-t)] after:[grid-area:1/1] @max-cq-sm/vp:sr-only";
