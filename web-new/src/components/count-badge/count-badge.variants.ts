import { cva, type VariantProps } from "class-variance-authority";

// Verdict tokens appear only in the attention variant (CNT-04). The neutral fill switches to
// `--bg-inset` on a subtle strip (`data-surface="subtle"`, CC-34).
export const countBadgeVariants = cva(
  [
    "inline-flex shrink-0 items-center justify-center whitespace-nowrap",
    "h-count min-w-count rounded-pill font-sans text-[12px]/[18px] font-medium tabular-nums",
    "pill-border",
  ],
  {
    variants: {
      variant: {
        neutral:
          "bg-bg-subtle [padding-inline:6px] text-fg-muted surface-subtle:bg-bg-inset",
        attention:
          "[gap:3px] bg-verdict-quarantine-bg [padding-inline:5px_6px] text-verdict-quarantine",
      },
    },
    defaultVariants: { variant: "neutral" },
  },
);

export type CountBadgeVariants = VariantProps<typeof countBadgeVariants>;

/** The numeral-less rail dot (exception E-05): 7px, decorative, the state is in the sr text. */
export const dotClasses =
  "inline-flex shrink-0 size-[7px] rounded-pill bg-verdict-quarantine forced-colors:bg-[CanvasText]";
