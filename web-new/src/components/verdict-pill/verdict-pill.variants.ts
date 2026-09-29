import { cva, type VariantProps } from "class-variance-authority";

const tinted =
  "whitespace-nowrap rounded-pill pill-border forced-colors:bg-transparent";

export const verdictPillVariants = cva("inline-flex shrink-0 items-center", {
  variants: {
    variant: {
      standard: `${tinted} h-5 gap-pill pad-pill-glyph text-small-strong`,
      header: `${tinted} h-6 gap-pill-header pad-pill-header text-body-medium`,
      attention: `${tinted} h-5 gap-pill pad-pill-glyph text-small-strong`,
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
