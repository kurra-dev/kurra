import { cva, type VariantProps } from "class-variance-authority";

const tinted =
  "whitespace-nowrap rounded-pill pill-border forced-colors:bg-transparent";

// Medium weight has no type-style utility yet, so the font shorthand is written out (HANDOFFS).
export const verdictPillVariants = cva("inline-flex shrink-0 items-center", {
  variants: {
    variant: {
      standard: `${tinted} h-5 [gap:5px] [padding-inline:6px_8px] [font:500_12px/16px_var(--font-sans)]`,
      header: `${tinted} h-6 [gap:6px] [padding-inline:8px_10px] [font:500_14px/20px_var(--font-sans)]`,
      attention: `${tinted} h-5 [gap:5px] [padding-inline:6px_8px] [font:500_12px/16px_var(--font-sans)]`,
      glyph: "size-4 justify-center",
    },
    verdict: {
      allowed: "text-verdict-allow",
      quarantined: "text-verdict-quarantine",
      blocked: "text-verdict-block",
      scanning: "text-verdict-scan",
    },
  },
  compoundVariants: [
    ...(["standard", "header", "attention"] as const).flatMap((variant) => [
      { variant, verdict: "allowed" as const, class: "bg-verdict-allow-bg" },
      {
        variant,
        verdict: "quarantined" as const,
        class: "bg-verdict-quarantine-bg",
      },
      { variant, verdict: "blocked" as const, class: "bg-verdict-block-bg" },
      { variant, verdict: "scanning" as const, class: "bg-verdict-scan-bg" },
    ]),
  ],
  defaultVariants: { variant: "standard", verdict: "allowed" },
});

export type VerdictPillVariants = VariantProps<typeof verdictPillVariants>;
