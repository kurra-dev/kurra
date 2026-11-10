// Offset of rail and targets (ANC-04): --topbar-h plus --space-4, --space-4 alone without a top bar.
export const anchorTargetClass =
  "focus-ring scroll-mt-[calc(var(--topbar-h,0px)+var(--space-4))]";

export const anchorRailWide =
  "w-anchor self-start top-[calc(var(--topbar-h,0px)+var(--space-4))] max-h-[calc(100dvh-var(--topbar-h,0px)-var(--space-8))]";

export const anchorRoot = "flex min-w-0 flex-col";

export const anchorLabel =
  "text-overline uppercase tracking-[0.06em] text-fg-subtle pb-2 ps-3";

// Padding equals the ring so it is never clipped by the scroll box; the negative margin nets it out (G-95).
export const anchorScroll =
  "min-h-0 min-w-0 overflow-y-auto -m-[var(--focus-w)] p-[var(--focus-w)]";

export const anchorScrollPlain = "min-h-0 min-w-0 overflow-y-auto px-2 pb-2";

export const anchorList =
  "m-0 list-none border-l border-l-border-default p-0 [&_li]:m-0 [&_li]:p-0";

const current =
  "aria-[current=location]:text-fg-default aria-[current=location]:font-semibold aria-[current=location]:border-l-brand";
const contrast =
  "contrast-more:aria-[current=location]:border-l-[3px] contrast-more:aria-[current=location]:ps-[calc(var(--space-3)-1px)]";
const forced =
  "forced-colors:aria-[current=location]:border-l-[Highlight] forced-colors:aria-[current=location]:font-semibold";

export const anchorLink = [
  // A long label wraps rather than truncating, so the whole heading stays readable.
  "flex min-h-menu-link w-full items-center py-1 leading-snug [overflow-wrap:anywhere] ms-[-1px] [margin-block-end:2px] px-3 pointer-coarse:[margin-block-end:8px]",
  "rounded-r-control border-l-2 border-l-transparent text-crumb text-fg-muted",
  "hover:bg-bg-subtle hover:text-fg-default hover:no-underline focus-visible:no-underline forced-colors:no-underline",
  "focus-visible:outline-offset-0",
  current,
  contrast,
  forced,
].join(" ");

export const anchorTriggerBox =
  "flex h-control w-full items-center gap-2 border-0 bg-transparent px-3 text-body-medium text-fg-default focus-ring focus-visible:outline-offset-0 rounded-panel pointer-coarse:min-target-touch cursor-pointer";

export const anchorNarrow =
  "rounded-panel border border-border-default bg-bg-surface";
