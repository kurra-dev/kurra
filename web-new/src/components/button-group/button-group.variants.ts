import { cva, type VariantProps } from "class-variance-authority";

// Attached: the group is its own stacking context so the raise below stays local (no numeric z-index, G-23).
// Classes are literal so Tailwind sees them.
const attached =
  "isolate inline-flex " +
  "[&>[data-slot=button]]:min-w-0 [&>[data-slot=button]]:rounded-none " +
  "[&>[data-slot=button]:first-child]:rounded-s-control " +
  "[&>[data-slot=button]:last-child]:rounded-e-control " +
  "[&>[data-slot=button]:not(:first-child)]:-ms-px " +
  "[&>[data-slot=button]:is(:hover,:focus-visible)]:relative " +
  "[&>[data-slot=button]:is(:hover,:focus-visible)]:z-sticky";

const spaced =
  "flex flex-wrap items-center gap-2 @max-cq-xs/vp:flex-col @max-cq-xs/vp:[&>[data-slot=button]]:w-full";

export const buttonGroupVariants = cva("", {
  variants: { variant: { attached, spaced } },
  defaultVariants: { variant: "spaced" },
});

export type ButtonGroupVariants = VariantProps<typeof buttonGroupVariants>;
export type ButtonGroupVariant = NonNullable<ButtonGroupVariants["variant"]>;

export const collapseClass = "inline-flex @cq-sm/vp:hidden";
export const attachedWithCollapse = "@max-cq-sm/vp:hidden";
