import { cva, type VariantProps } from "class-variance-authority";

export const sliderVariants = cva(
  "@container/x-slider grid w-full max-w-80 gap-2",
  {
    variants: { variant: { continuous: "", stepped: "" } },
    defaultVariants: { variant: "continuous" },
  },
);
export type SliderVariants = VariantProps<typeof sliderVariants>;

export const headerVariants = cva(
  "flex items-baseline justify-between @max-cq-xs/vp:flex-col",
);
export const labelVariants = cva("text-body-strong text-fg-default");
export const valueVariants = cva(
  "min-w-14 text-right text-mono text-fg-default @max-cq-xs/vp:text-left",
);

export const controlVariants = cva(
  "group/sld relative flex min-h-slider-hit w-full cursor-pointer touch-none items-center select-none data-[disabled]:cursor-not-allowed",
);

export const trackVariants = cva(
  "relative h-slider-track grow rounded-pill border border-border-control bg-bg-subtle group-data-[disabled]/sld:border-dashed group-data-[disabled]/sld:border-border-disabled group-data-[disabled]/sld:bg-bg-disabled",
);

export const rangeVariants = cva(
  "absolute inset-y-0 rounded-pill bg-brand group-data-[disabled]/sld:bg-fg-disabled",
);

export const tickVariants = cva(
  "absolute inset-y-0 w-px bg-border-default forced-colors:bg-[ButtonBorder]",
);

export const thumbVariants = cva(
  "box-border block size-slider-thumb shrink-0 rounded-pill border-2 border-brand bg-bg-surface outline-none not-data-[dragging]:hover:border-brand-hover data-[dragging]:size-slider-thumb-drag data-[dragging]:shadow-none group-data-[disabled]/sld:border-fg-disabled group-data-[disabled]/sld:hover:border-fg-disabled",
);

export const endsVariants = cva(
  "flex justify-between text-mono-small text-fg-muted",
);
