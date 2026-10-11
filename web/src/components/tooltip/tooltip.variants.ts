import { cva, type VariantProps } from "class-variance-authority";

// The tip surface. Token owned: no arrow, no shadow, border only in high contrast (TIP-09).
export const tooltipVariants = cva(
  [
    "w-max max-w-[min(var(--tooltip-max),calc(100vw-var(--overlay-margin)*2))] rounded-control bg-tooltip-bg px-2 py-1 text-left text-tooltip-fg [overflow-wrap:anywhere]",
    "contrast-more:border contrast-more:border-current",
    "forced-colors:border forced-colors:border-[CanvasText] forced-colors:bg-[Canvas] forced-colors:text-[CanvasText]",
  ],
  {
    variants: {
      mono: { true: "text-mono-small", false: "text-small" },
    },
    defaultVariants: { mono: false },
  },
);

export type TooltipVariants = VariantProps<typeof tooltipVariants>;

/** Live surface only: entrance fade, layer and pointer events (the overlay root is pointer-events-none). */
export const tooltipLiveClass =
  "pointer-events-auto animate-in fade-in duration-base ease-out motion-reduce:animate-none";
