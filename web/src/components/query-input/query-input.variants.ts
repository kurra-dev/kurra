import { cva, type VariantProps } from "class-variance-authority";

// The root holds the container the hint threshold reads; the box inside is drawn with the text-input edge.
export const queryInputVariants = cva(
  "@container/x-query-input grid w-full gap-1",
  {
    variants: {
      variant: {
        section: "min-w-0 max-w-form",
        filter: "min-w-search max-w-search-max",
      },
    },
    defaultVariants: { variant: "filter" },
  },
);

export type QueryInputVariants = VariantProps<typeof queryInputVariants>;

// Classes on the box, over `textInputVariants()`: top-aligned so the icon and clear button stay on the first row.
export const boxClass =
  "h-auto min-w-0 max-w-none items-start text-fg-default has-[input:read-write]:hover:border-fg-muted";
export const boxSection =
  "min-h-10 pointer-coarse:min-h-control [font-size:16px]!";

// One row is the control height minus the two border pixels.
export const rowFilter = "min-h-[calc(var(--control-h)-2px)]";
export const rowSection =
  "min-h-[calc(var(--space-10)-2px)] pointer-coarse:min-h-[calc(var(--control-h)-2px)]";

export const contentClass =
  "flex min-w-0 flex-1 flex-wrap items-center gap-x-1 gap-y-1 py-1";

export const textClass =
  "flex min-h-6 min-w-0 max-w-full cursor-text items-center whitespace-pre-wrap [overflow-wrap:anywhere] text-fg-default";

// The input holds one run: content-sized between chips, the rest of the row when it is the last.
export const inputBase =
  "h-6 px-0 [&::-webkit-search-cancel-button]:appearance-none [&::-webkit-search-decoration]:appearance-none";
export const inputLast = "min-w-24 flex-1";
export const inputMiddle = "field-sizing-content min-w-1 max-w-full flex-none";
export const inputSection = "[font-size:16px]!";

// Chip: a filter, neutral like other chips (the accent is kept for action, checked, focus and selection); wraps, never truncates.
export const chipClass = [
  "h-auto min-h-[var(--target-min)] min-w-0 max-w-full shrink whitespace-normal [overflow-wrap:anywhere]",
  "border border-border-default bg-bg-subtle pad-chip [padding-inline-end:0]",
  "data-[invalid]:bg-bg-surface",
  "[&_[data-slot=tag-label]]:min-w-0 [&_[data-slot=tag-remove]]:-my-px [&_[data-slot=tag-remove]]:shrink-0",
].join(" ");

// 24px visual, 32px hit area (SRC-13); the box itself is 44px under a coarse pointer (G-21, G-85).
export const clearClass =
  "mx-1 size-6 min-h-0 min-w-0 border-0 after:absolute after:-inset-1 after:content-[''] pointer-coarse:size-[var(--target-touch)] pointer-coarse:after:inset-0";
