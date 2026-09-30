import { cva, type VariantProps } from "class-variance-authority";

// The root holds the container the hint threshold reads (SRC-04); the box inside is the text-input.
export const searchFieldVariants = cva("@container/x-search-field w-full", {
  variants: {
    variant: {
      section: "min-w-0 max-w-form",
      filter: "min-w-search max-w-search-max",
    },
  },
  defaultVariants: { variant: "filter" },
});

export type SearchFieldVariants = VariantProps<typeof searchFieldVariants>;

/** Classes on the text-input box inside the root. */
export const boxClass = "min-w-0 max-w-none gap-2 pl-3 pr-1 text-fg-muted";
export const boxSection = "min-h-10 pointer-coarse:min-h-control";
export const inputBase =
  "h-[calc(var(--control-h)-2px)] self-center px-0 [&::-webkit-search-cancel-button]:appearance-none [&::-webkit-search-decoration]:appearance-none";
export const inputSection = "h-[calc(var(--space-10)-2px)] [font-size:16px]!";

// 24px visual, 32px hit area (44px coarse) that reaches past the visual through a pseudo-element (SRC-13).
export const clearClass =
  "mx-1 size-6 min-h-0 min-w-0 border-0 after:absolute after:-inset-1 after:content-[''] pointer-coarse:after:-inset-[calc(var(--space-3)-var(--space-1)/2)]";

export const triggerClass =
  "focus-ring inline-flex h-control w-[220px] [&>svg:first-child]:text-fg-muted max-w-full min-w-search cursor-pointer items-center gap-2 rounded-control border border-solid border-border-strong bg-bg-surface pl-3 pr-2 text-left text-body text-fg-subtle transition-colors duration-fast ease-std hover:border-fg-muted " +
  "@max-[768px]/vp:size-control @max-[768px]/vp:min-w-0 @max-[768px]/vp:justify-center @max-[768px]/vp:px-0";
