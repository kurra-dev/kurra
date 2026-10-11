import { cva, type VariantProps } from "class-variance-authority";

// Glyph forms only; the labelled form takes the button variants. State colours win over hover.
export const copyControlVariants = cva(
  "focus-ring relative inline-flex shrink-0 [&>[data-slot=button-label]]:flex border-0 bg-transparent p-0 cursor-pointer items-center justify-center rounded-control text-fg-muted transition-colors duration-fast ease-std motion-reduce:transition-none " +
    "hover:bg-bg-subtle hover:text-fg-default active:bg-bg-inset " +
    "data-[state=copied]:text-verdict-allow data-[state=copied]:hover:text-verdict-allow " +
    "data-[state=failed]:text-verdict-block data-[state=failed]:hover:text-verdict-block " +
    "size-6 min-target pointer-coarse:min-target-touch",
  {
    variants: {
      variant: { inline: "ms-2", standalone: "" },
    },
    defaultVariants: { variant: "inline" },
  },
);

export const labelledStateClass =
  "shrink-0 [&>[data-slot=button-label]]:flex data-[state=copied]:text-verdict-allow not-aria-disabled:not-disabled:data-[state=copied]:hover:text-verdict-allow " +
  "data-[state=failed]:text-verdict-block not-aria-disabled:not-disabled:data-[state=failed]:hover:text-verdict-block " +
  "@max-cq-xs/vp:min-w-0 @max-cq-xs/vp:size-control @max-cq-xs/vp:px-0 @max-cq-xs/vp:[&>[data-slot=button-label]]:hidden";

export type CopyControlVariants = VariantProps<typeof copyControlVariants>;
