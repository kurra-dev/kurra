import { cva, type VariantProps } from "class-variance-authority";

// The row: label leading, switch trailing. Padding and top rule follow the specimen row.
export const switchVariants = cva("cursor-pointer text-body text-fg-default", {
  variants: {
    variant: {
      row: "flex min-w-0 items-center justify-between gap-4 min-h-row border-t border-border-default py-2 first:border-t-0 data-[described]:min-h-row2",
      inline:
        "inline-flex min-w-0 flex-row-reverse items-center gap-2 min-h-target",
    },
    disabled: {
      true: "cursor-not-allowed",
      false: "",
    },
  },
  defaultVariants: { variant: "row", disabled: false },
});

export type SwitchVariants = VariantProps<typeof switchVariants>;

// The button is the hit area (24px, 44px coarse); the track inside it is the drawn 32x20 (28x16, 40x24).
export const hitClasses =
  "group/sw relative m-0 box-border inline-flex shrink-0 items-center justify-center border-0 bg-transparent p-0 min-target pointer-coarse:min-target-touch cursor-[inherit] focus-visible:outline-none";

// Size comes from the switch tokens; the outer box never changes with state (G-83).
export const trackClasses = [
  "relative box-border block w-switch h-switch shrink-0 rounded-pill border border-border-control bg-bg-surface",
  "transition-colors duration-fast ease-std motion-reduce:transition-none",
  "group-focus-visible/sw:[outline:var(--focus-w)_solid_var(--brand)] group-focus-visible/sw:[outline-offset:var(--focus-offset)]",
  "group-hover/sw:border-fg-muted",
  "data-[state=checked]:border-brand data-[state=checked]:bg-brand",
  "group-hover/sw:data-[state=checked]:border-brand-hover group-hover/sw:data-[state=checked]:bg-brand-hover",
  "forced-colors:data-[state=checked]:border-[Highlight] forced-colors:data-[state=checked]:bg-[Highlight]",
  "contrast-more:group-focus-visible/sw:[outline-width:3px]",
  "data-[disabled]:cursor-not-allowed data-[disabled]:border-dashed data-[disabled]:border-border-disabled data-[disabled]:bg-bg-disabled",
  "group-hover/sw:data-[disabled]:border-border-disabled group-hover/sw:data-[disabled]:bg-bg-disabled",
  "data-[disabled]:data-[state=checked]:border-border-disabled data-[disabled]:data-[state=checked]:bg-bg-disabled",
  "forced-colors:data-[disabled]:border-[GrayText] forced-colors:data-[disabled]:bg-[Canvas]",
  "data-[loading]:cursor-progress",
].join(" ");

// Thumb travel is a left change between two positions, centered by inset (G-32, G-87).
export const thumbClasses = [
  "absolute inset-y-0 my-auto grid size-switch-thumb place-items-center rounded-pill bg-fg-muted text-brand",
  "[left:2px] data-[state=checked]:left-[calc(var(--switch-w)-var(--switch-thumb)-4px)]",
  "transition-[left,background-color] duration-fast ease-std motion-reduce:transition-none",
  "data-[state=checked]:bg-on-brand",
  "data-[pending]:data-[state=unchecked]:bg-bg-surface",
  "forced-colors:bg-[ButtonText] forced-colors:data-[state=checked]:bg-[HighlightText] forced-colors:data-[state=checked]:text-[Highlight]",
  "data-[disabled]:bg-fg-disabled data-[disabled]:data-[state=checked]:bg-fg-disabled",
  "forced-colors:data-[disabled]:bg-[GrayText]",
].join(" ");

export const stateTextClasses =
  "grid min-w-6 select-none text-small text-fg-muted";
