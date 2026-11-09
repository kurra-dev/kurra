import { cva, type VariantProps } from "class-variance-authority";

/** Root block: the responsive rules live on the inner element (CC-59). */
export const segmentedControlVariants = cva("block w-full min-w-0", {
  variants: { variant: { text: "", icon: "" } },
  defaultVariants: { variant: "text" },
});
export type SegmentedControlVariants = VariantProps<
  typeof segmentedControlVariants
>;

export const innerClass = "flex min-w-0";

// Under 480 (vp) a group of 4 or fewer shares the row; the count badge moves into the name.
export const groupVariants = cva(
  "inline-flex h-control max-w-full overflow-hidden rounded-control border border-border-control bg-bg-surface",
  {
    variants: {
      shape: {
        few: "@max-cq-sm/vp:w-full",
        many: "@max-cq-sm/vp:hidden",
        icon: "",
      },
    },
    defaultVariants: { shape: "few" },
  },
);

export const segmentClass = [
  "relative inline-flex min-w-btn items-center justify-center gap-pill-header border-0 border-s border-border-default bg-transparent px-3 compact:px-2",
  // End segments match the group's inner radius so the selected outline follows its corners; of-type because in a form
  // Radix puts a hidden input after each segment.
  "first-of-type:rounded-s-[calc(var(--radius-control)-1px)] last-of-type:rounded-e-[calc(var(--radius-control)-1px)]",
  "first:border-s-0 text-body-medium text-fg-muted whitespace-nowrap cursor-pointer",
  "transition-colors duration-fast motion-reduce:transition-none focus-ring-inset",
  "enabled:not-aria-checked:not-aria-disabled:hover:bg-bg-subtle enabled:not-aria-checked:not-aria-disabled:hover:text-fg-default",
  "aria-checked:bg-brand-tint aria-checked:text-fg-default aria-checked:text-body-strong aria-checked:shadow-[inset_0_0_0_1px_var(--brand)]",
  "disabled:bg-bg-disabled disabled:text-fg-disabled disabled:cursor-not-allowed",
  "aria-disabled:bg-bg-disabled aria-disabled:text-fg-disabled aria-disabled:cursor-not-allowed",
  "forced-colors:aria-checked:bg-[Highlight] forced-colors:aria-checked:text-[HighlightText] forced-colors:aria-checked:shadow-none",
].join(" ");

export const fewSegmentClass = "@max-cq-sm/vp:flex-1 @max-[300px]/vp:min-w-min";

export const iconSegmentClass = "min-w-10";

// Hidden semibold copy in the same grid cell reserves the selected width (SEG-05, G-83).
export const labelClass =
  "inline-grid justify-items-center [&>span]:[grid-area:1/1] [&>span]:whitespace-nowrap after:[grid-area:1/1] after:content-[attr(data-text)] after:text-body-strong after:h-0 after:invisible after:pointer-events-none after:select-none after:whitespace-nowrap";

export const countClass = "@max-cq-sm/vp:hidden";
export const collapsedClass = "hidden @max-cq-sm/vp:block";
