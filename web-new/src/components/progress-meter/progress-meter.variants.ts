import { cva, type VariantProps } from "class-variance-authority";

export const rootVariants = cva(
  "@container/x-progress-meter grid w-full min-w-40 gap-2 compact:gap-1",
);

// Label row: one line from cq-sm up, wraps only when it does not fit; stacked below it (part 11).
export const rowVariants = cva(
  "flex flex-wrap items-baseline justify-between gap-2 text-body text-fg-default compact:text-small compact:gap-1 @max-[480px]/x-progress-meter:flex-col @max-[480px]/x-progress-meter:flex-nowrap @max-[480px]/x-progress-meter:items-start @max-[480px]/x-progress-meter:gap-1",
);

export const valueVariants = cva("inline-flex items-baseline gap-2");
export const monoVariants = cva("font-mono tabular-nums");

export const trackVariants = cva(
  "relative box-content h-meter overflow-hidden rounded-pill border border-border-default bg-bg-inset forced-colors:border-[ButtonBorder]",
);

export const fillVariants = cva("absolute rounded-pill", {
  variants: {
    tone: {
      brand: "bg-brand",
      progress: "bg-(--progress-fill)",
      warn: "bg-verdict-quarantine",
      block: "bg-verdict-block",
    },
    mode: {
      // Full-width fill translated from the left (PRG-11); --x-p is the 0..1 ratio.
      determinate:
        "inset-0 [transform:translateX(calc((var(--x-p,0)-1)*100%))] forced-colors:bg-[Highlight]!",
      // Moving segment; static stripes under reduced motion (PRG-12).
      indeterminate:
        "inset-y-0 left-0 w-[30%] animate-[progress-meter-slide_var(--dur-indeterminate)_linear_infinite] motion-reduce:w-full motion-reduce:animate-none motion-reduce:[transform:none] motion-reduce:bg-transparent motion-reduce:bg-[repeating-linear-gradient(90deg,var(--progress-fill)_0_8px,transparent_8px_12px)] forced-colors:bg-[Highlight]! forced-colors:motion-reduce:bg-transparent!",
    },
    animated: {
      true: "transition-transform duration-slow ease-[var(--ease-out)]",
      false: "",
    },
  },
  defaultVariants: { mode: "determinate", animated: false },
});

export const statusVariants = cva(
  "flex min-h-4 items-center gap-2 [font:500_12px/16px_var(--font-sans)]",
  {
    variants: {
      tone: {
        muted: "text-fg-muted",
        warn: "text-verdict-quarantine",
        block: "text-verdict-block",
        allow: "text-verdict-allow",
      },
    },
    defaultVariants: { tone: "muted" },
  },
);

export const loadingBarVariants = cva(
  "block h-meter rounded-pill border border-transparent bg-skeleton-base",
);
// The specimen draws the row bars at meter height too (44px total against 60px loaded, HANDOFFS).
export const loadingTextVariants = loadingBarVariants;

export type FillVariants = VariantProps<typeof fillVariants>;
