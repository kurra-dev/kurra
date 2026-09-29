import { cva, type VariantProps } from "class-variance-authority";

// Neutral only (TAG-01): no color or tone axis. Off-scale 2px gap and 6px invalid inset follow the specimen.
export const tagVariants = cva(
  [
    "inline-flex shrink-0 items-center [gap:2px] ps-2 h-[var(--target-min)] rounded-control whitespace-nowrap",
    "bg-bg-subtle text-fg-default",
    "pointer-coarse:h-[var(--target-touch)] pointer-coarse:ps-3",
    "focus-ring forced-colors:border forced-colors:border-[ButtonBorder]",
    "data-[invalid]:border data-[invalid]:border-verdict-block data-[invalid]:bg-bg-surface data-[invalid]:[padding-inline-start:6px]",
    "data-[unavailable]:border data-[unavailable]:border-dashed data-[unavailable]:border-fg-disabled data-[unavailable]:bg-bg-disabled data-[unavailable]:text-fg-disabled",
    "data-[disabled]:border data-[disabled]:border-dashed data-[disabled]:border-fg-disabled data-[disabled]:bg-bg-disabled data-[disabled]:text-fg-disabled",
  ],
  {
    variants: {
      variant: { input: "", filter: "" },
      mono: { true: "", false: "" },
    },
    compoundVariants: [
      { mono: true, class: "text-mono-small pointer-coarse:text-mono" },
      {
        variant: "input",
        mono: false,
        class: "text-small pointer-coarse:text-body",
      },
      {
        variant: "filter",
        mono: false,
        class: "text-small-strong pointer-coarse:text-body-medium",
      },
    ],
    defaultVariants: { variant: "input", mono: false },
  },
);
export type TagVariants = VariantProps<typeof tagVariants>;

// The remove button is the shared IconButton at 24 (44 coarse); the tag draws hover and the disabled edge.
export const tagRemove = [
  "size-[var(--target-min)] pointer-coarse:size-[var(--target-touch)]",
  "focus-visible:outline-offset-0",
  "not-aria-disabled:not-disabled:hover:bg-bg-inset not-aria-disabled:not-disabled:active:bg-bg-inset",
  "aria-disabled:border-transparent aria-disabled:bg-transparent disabled:border-transparent disabled:bg-transparent",
].join(" ");
