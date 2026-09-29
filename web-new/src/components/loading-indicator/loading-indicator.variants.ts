import { cva, type VariantProps } from "class-variance-authority";

export const spinnerVariants = cva(
  "inline-grid shrink-0 place-items-center",
  {
    variants: {
      size: { 12: "size-3", 16: "size-4", 20: "size-5" },
      variant: { brand: "text-brand", inherit: "text-current" },
    },
    defaultVariants: { size: 16, variant: "brand" },
  },
);

export const progressVariants = cva(
  "grid w-full min-w-0 gap-2 text-small text-fg-muted",
);

export const trackVariants = cva(
  "relative box-border h-meter w-full min-w-40 overflow-hidden rounded-pill bg-bg-inset contrast-more:border contrast-more:border-border-strong forced-colors:border forced-colors:border-[CanvasText]",
);

export const fillVariants = cva("absolute rounded-pill bg-brand", {
  variants: {
    mode: {
      determinate:
        "inset-0 [transform:translateX(calc((var(--x-p,0)-1)*100%))] forced-colors:bg-[Highlight]",
      indeterminate:
        "inset-y-0 left-0 w-[35%] animate-[loading-indicator-slide_var(--dur-indeterminate)_ease-in-out_infinite] motion-reduce:w-1/2 motion-reduce:animate-none forced-colors:bg-[Highlight]",
    },
    animated: {
      true: "transition-transform duration-base",
      false: "",
    },
  },
  defaultVariants: { mode: "determinate", animated: false },
});

export const refreshVariants = cva(
  "inline-flex items-center gap-2 text-small text-fg-muted",
);

export type SpinnerVariants = VariantProps<typeof spinnerVariants>;
