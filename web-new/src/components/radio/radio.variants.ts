import { cva, type VariantProps } from "class-variance-authority";

export const radioVariants = cva("group/rg flex", {
  variants: {
    orientation: {
      vertical: "flex-col gap-1",
      horizontal: "flex-row gap-4 @max-cq-sm/vp:flex-col @max-cq-sm/vp:gap-1",
    },
  },
  defaultVariants: { orientation: "vertical" },
});

export type RadioVariants = VariantProps<typeof radioVariants>;

export const radioRowClass =
  "group/radio relative inline-flex min-h-control items-start gap-2 py-1 text-body text-fg-default cursor-pointer pointer-coarse:gap-3 data-[disabled]:cursor-not-allowed data-[disabled]:text-fg-disabled data-[unavailable]:cursor-not-allowed data-[unavailable]:text-fg-disabled";

export const radioCircleClass = [
  "focus-ring relative [margin-top:2px] box-border size-4 flex-none rounded-pill border border-border-control bg-bg-surface p-0 transition-colors duration-fast",
  "group-hover/radio:border-fg-muted",
  "data-[state=checked]:border-brand data-[state=checked]:shadow-[inset_0_0_0_1px_var(--brand)] group-hover/radio:data-[state=checked]:border-brand",
  "group-data-[invalid]/rg:border-verdict-block group-data-[invalid]/rg:group-hover/radio:border-verdict-block group-data-[invalid]/rg:data-[state=checked]:shadow-[inset_0_0_0_1px_var(--verdict-block)]",
  "data-[disabled]:border-dashed data-[disabled]:border-border-disabled data-[disabled]:bg-bg-disabled data-[disabled]:group-hover/radio:border-border-disabled",
  "data-[unavailable]:border-dashed data-[unavailable]:border-border-disabled data-[unavailable]:bg-bg-disabled data-[unavailable]:group-hover/radio:border-border-disabled",
  "forced-colors:border-current!",
].join(" ");

export const radioDotClass =
  "absolute inset-0 m-auto block size-2 rounded-pill bg-brand forced-color-adjust-none forced-colors:bg-[CanvasText]";
