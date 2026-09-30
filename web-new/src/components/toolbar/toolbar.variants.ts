import { cva } from "class-variance-authority";

// Container on the root (block, no padding or border: content width equals outer width, CC-59).
export const toolbarVariants = cva("@container/x-toolbar block w-full min-w-0");

// The inner element paints the surface (G-94) and owns padding, so the container stays a clean box.
export const innerVariants = cva(
  "grid gap-2 border-b border-border-default bg-bg-surface py-2 contrast-more:border-border-strong",
  {
    variants: {
      density: { comfortable: "px-3", compact: "px-2" },
    },
    defaultVariants: { density: "comfortable" },
  },
);

// A fieldset so `status="loading"` disables every native control at once (dashed edges come from the controls).
export const rowClass =
  "m-0 flex min-w-0 flex-wrap items-center gap-2 border-0 p-0";

// The negative margins cancel the two gaps the spacer would cost, so a full row fits by its controls alone (TLB-14).
export const spacerClass = "-mx-2 min-w-0 grow shrink basis-0";

export const searchItemVariants = cva("min-w-toolbar-search", {
  variants: {
    layout: {
      row: "grow shrink [flex-basis:var(--toolbar-search-min)] max-w-toolbar-search",
      wide: "grow shrink [flex-basis:var(--toolbar-search-min)] max-w-none",
      stacked: "shrink-0 grow basis-full max-w-none",
    },
  },
  defaultVariants: { layout: "row" },
});

export const appliedClass =
  "starting:opacity-0 transition-opacity duration-fast";
