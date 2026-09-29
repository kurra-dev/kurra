import { cva, type VariantProps } from "class-variance-authority";

// Static fill on the final layout box (SKL-04). The 1px transparent
// border resolves to a system color in forced colors, box size unchanged (G-08).
export const skeletonVariants = cva(
  "block shrink-0 border border-transparent bg-skeleton-base",
  {
    variants: {
      variant: {
        bar: "h-3 rounded-sm",
        block:
          "h-[var(--x-skeleton-h,var(--control-h))] w-full rounded-control",
        pill: "h-5 w-16 rounded-pill",
        tile: "size-6 rounded-control",
        avatar: "size-5 rounded-pill",
      },
      emphasized: { true: "bg-skeleton-shine", false: "" },
      // Line box around a 12px bar: 20px (md) or 16px (sm). Unset: the bare bar.
      size: {
        sm: "",
        md: "",
      },
    },
    compoundVariants: [
      { variant: "bar", size: "md", class: "my-1" },
      {
        variant: "bar",
        size: "sm",
        class: "my-[calc(var(--space-1)/2)]",
      },
    ],
    defaultVariants: { variant: "bar", emphasized: false },
  },
);

export type SkeletonVariants = VariantProps<typeof skeletonVariants>;

/** Text line widths, in turn, never uniform (contract 3.2). */
export const TEXT_LINE_WIDTHS = [90, 70, 40] as const;
