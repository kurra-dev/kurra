import { cn } from "@/lib/utils";

// Indent (TRE-14): 20px per level to level 8; under 480 of `vp`, 20px to level 3, 16px for 4 to 6, frozen from 7.
// `--x-tree-level` is the item's 1-based level, set inline.
const indent = [
  "[--x-ind:calc(min(var(--x-tree-level)_-_1,7)*var(--space-5))]",
  "@max-cq-sm/vp:[--x-e:min(var(--x-tree-level)_-_1,5)]",
  "@max-cq-sm/vp:[--x-ind:calc(min(var(--x-e),3)*var(--space-5)+clamp(0,var(--x-e)_-_3,2)*var(--space-4))]",
];

export const rootClass = "@container/x-tree block w-full min-w-[240px]";
export const rootVirtualClass =
  "max-h-[var(--x-tree-max-h,60dvh)] overflow-y-auto overscroll-contain";
export const listClass = "m-0 grid min-w-0 list-none gap-1 p-0";
export const listVirtualClass = "relative m-0 block min-w-0 list-none p-0";
export const itemClass = "group/item grid min-w-0 gap-1 outline-none";
export const itemVirtualClass = "absolute inset-x-0 top-0";

export const rowClass = cn(
  "group/row relative grid min-w-0 cursor-pointer items-center gap-x-1",
  "min-h-row rounded-control border border-transparent py-1 pr-3 pl-[calc(var(--space-2)+var(--x-ind))]",
  "grid-cols-[32px_minmax(0,1fr)_auto] [grid-template-areas:'z_l_t']",
  "pointer-coarse:grid-cols-[var(--target-touch)_minmax(0,1fr)_auto]",
  "bg-transparent text-fg-default transition-colors duration-fast ease-std",
  "hover:bg-bg-subtle data-[selected]:bg-brand-row data-[selected]:shadow-[inset_2px_0_0_var(--brand)] data-[selected]:hover:bg-brand-row",
  "data-[unavailable]:cursor-not-allowed data-[unavailable]:border-dashed data-[unavailable]:border-border-disabled data-[unavailable]:text-fg-disabled data-[unavailable]:hover:bg-transparent",
  "group-focus-visible/item:[outline:var(--focus-w)_solid_var(--brand)] group-focus-visible/item:[outline-offset:calc(-1*var(--focus-w))]",
  "forced-colors:data-[selected]:border-[Highlight] forced-colors:data-[unavailable]:text-[GrayText]",
  "data-[trail]:@max-cq-sm/vp:min-h-row2 data-[trail]:@max-cq-sm/vp:grid-cols-[32px_minmax(0,1fr)] data-[trail]:@max-cq-sm/vp:gap-y-1 data-[trail]:@max-cq-sm/vp:[grid-template-areas:'z_l'_'z_t']",
  "pointer-coarse:data-[trail]:@max-cq-sm/vp:grid-cols-[var(--target-touch)_minmax(0,1fr)]",
  indent,
);

export const zoneClass =
  "grid [grid-area:z] place-items-center self-stretch text-fg-muted group-data-[selected]/row:text-fg-default group-data-[unavailable]/row:text-fg-disabled";
export const chevronClass =
  "transition-transform duration-fast ease-std group-data-[open]/row:rotate-90";
export const dotClass =
  "size-[6px] rounded-pill bg-fg-subtle group-data-[selected]/row:bg-fg-default group-data-[unavailable]/row:bg-fg-disabled";

// The hidden bold copy reserves the selected width (TRE-10, G-83).
const boldCopy =
  "after:pointer-events-none after:invisible after:[grid-area:1/1] after:content-[attr(data-t)] after:font-semibold after:[overflow-wrap:anywhere]";
export const labelClass = cn("grid min-w-0 [grid-area:l] text-mono", boldCopy);
// The clamp cannot sit on the grid item itself: blockification drops -webkit-box.
export const textCellClass = "block min-w-0 [grid-area:1/1]";
export const textClass =
  "line-clamp-2 min-w-0 overflow-hidden [overflow-wrap:anywhere] group-data-[selected]/row:font-semibold";
export const versionClass =
  "text-fg-muted group-data-[unavailable]/row:text-fg-disabled";
export const trailClass =
  "inline-flex items-center gap-2 [grid-area:t] whitespace-nowrap @max-cq-sm/vp:group-data-[trail]/row:justify-self-start";
export const unitClass =
  "text-small text-fg-muted group-data-[unavailable]/row:text-fg-disabled";
export const countClass =
  "group-data-[unavailable]/row:bg-bg-disabled group-data-[unavailable]/row:text-fg-disabled";

const markerBase =
  "absolute inset-y-0 left-2 items-center text-mono-small text-fg-subtle before:content-[attr(data-depth)]";
export const markerClass = (level: number) =>
  cn(markerBase, level >= 9 ? "flex" : "hidden @max-cq-sm/vp:flex");

export const skeletonRowClass = cn(
  "relative flex min-h-row min-w-0 items-center rounded-control border border-transparent py-1 pr-3 pl-[calc(var(--space-2)+var(--x-ind)+36px)]",
  indent,
);
export const messageRowClass = cn(
  "relative flex min-h-row min-w-0 flex-wrap items-center gap-x-2 rounded-control border border-transparent py-1 pr-3 pl-[calc(var(--space-2)+var(--x-ind)+36px)] text-small text-fg-muted",
  indent,
);
export const retryClass =
  "focus-ring inline-flex min-h-target border-0 bg-transparent items-center rounded-control px-1 text-small-strong text-brand hover:underline";
