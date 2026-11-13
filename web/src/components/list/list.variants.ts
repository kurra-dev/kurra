import { cva, type VariantProps } from "class-variance-authority";

import { quietRowLinks } from "../link/link.variants";

// Surface, container and windowing of the list root. Row rules live in `listItemVariants`.
export const listVariants = cva(
  `@container/x-list m-0 block w-full min-w-0 list-none rounded-panel border border-border-default bg-bg-surface p-0 ${quietRowLinks}`,
  {
    variants: {
      variant: { "two-line": "", "single-line": "" },
      density: { comfortable: "", compact: "" },
      windowed: {
        true: "max-h-[var(--x-list-max-h,30rem)] overflow-y-auto overscroll-contain",
        false: "overflow-hidden",
      },
    },
    defaultVariants: {
      variant: "two-line",
      density: "comfortable",
      windowed: false,
    },
  },
);

export type ListVariants = VariantProps<typeof listVariants>;

export const listItemVariants = cva(
  [
    "group/li relative grid items-center gap-x-3 border-b border-border-default bg-bg-surface px-4 py-2 text-body",
    "last:border-b-0 [[data-density=compact]_&]:px-3",
    "grid-cols-(--x-cols-wide) @max-cq-md/x-list:grid-cols-(--x-cols-narrow)",
    "transition-colors duration-fast hover:bg-bg-row-hover active:bg-bg-inset",
    "aria-selected:bg-brand-row aria-selected:shadow-[inset_2px_0_0_var(--brand)]",
    "focus-ring-inset forced-colors:aria-selected:[outline:2px_solid_Highlight] forced-colors:aria-selected:-outline-offset-2",
    "data-[flash=in]:bg-flash-bg data-[flash=out]:duration-flash",
    "data-[unavailable]:text-fg-disabled data-[unavailable]:[&_*]:text-fg-disabled!",
  ],
  {
    variants: {
      variant: { "two-line": "min-h-row2", "single-line": "min-h-row py-0" },
    },
    defaultVariants: { variant: "two-line" },
  },
);

export type ListItemVariants = VariantProps<typeof listItemVariants>;
