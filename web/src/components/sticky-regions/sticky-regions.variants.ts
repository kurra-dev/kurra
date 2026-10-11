import { cva, type VariantProps } from "class-variance-authority";

// Opaque fill, reserved 1px edge, stuck edge plus shadow (STK-07, G-83).
export const stickyRegionVariants = cva(
  [
    "z-sticky border-transparent",
    "data-stuck:border-border-default data-stuck:shadow-sticky",
    "forced-colors:data-stuck:shadow-none",
    "contrast-more:data-stuck:border-border-strong",
  ],
  {
    variants: {
      surface: {
        surface: "bg-bg-surface",
        subtle: "bg-bg-subtle",
      },
      edge: {
        top: "border-b",
        bottom: "border-t pb-safe",
      },
    },
    defaultVariants: { surface: "surface", edge: "top" },
  },
);

export type StickyRegionVariants = VariantProps<typeof stickyRegionVariants>;
