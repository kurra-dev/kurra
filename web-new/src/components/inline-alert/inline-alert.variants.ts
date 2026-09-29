import { cva, type VariantProps } from "class-variance-authority";

// The tone never rests on color alone: glyph and hidden label carry it (ALT-01).
export const inlineAlertVariants = cva(
  "focus-ring grid w-full min-w-0 grid-cols-[auto_minmax(0,1fr)_auto] items-start gap-3 rounded-panel border px-4 py-3 min-h-[var(--target-touch)] text-body text-fg-default",
  {
    variants: {
      tone: {
        info: "border-border-default bg-bg-subtle",
        success:
          "border-[color-mix(in_srgb,var(--verdict-allow)_40%,transparent)] bg-verdict-allow-bg contrast-more:border-current",
        warning:
          "border-[color-mix(in_srgb,var(--verdict-quarantine)_40%,transparent)] bg-verdict-quarantine-bg contrast-more:border-current",
        error:
          "border-[color-mix(in_srgb,var(--verdict-block)_40%,transparent)] bg-verdict-block-bg contrast-more:border-current",
      },
    },
    defaultVariants: { tone: "info" },
  },
);

export const inlineAlertGlyphVariants = cva("col-start-1 mt-0.5 flex", {
  variants: {
    tone: {
      info: "text-fg-muted",
      success: "text-verdict-allow",
      warning: "text-verdict-quarantine",
      error: "text-verdict-block",
    },
  },
  defaultVariants: { tone: "info" },
});

export type InlineAlertVariants = VariantProps<typeof inlineAlertVariants>;
