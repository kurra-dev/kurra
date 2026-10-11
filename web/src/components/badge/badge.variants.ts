import { cva, type VariantProps } from "class-variance-authority";

// Neutral tokens only (BDG-01). Never truncates (BDG-03). The border is 1px currentColor in high contrast.
export const badgeVariants = cva(
  "inline-flex h-5 min-w-6 items-center gap-1 rounded-control pad-chip whitespace-nowrap text-small-strong text-fg-muted",
  {
    variants: {
      variant: {
        neutral:
          "pill-border bg-bg-subtle surface-subtle:border surface-subtle:border-border-default surface-subtle:bg-bg-surface",
        outline: "border border-border-default bg-bg-surface",
      },
    },
    defaultVariants: { variant: "neutral" },
  },
);

export type BadgeVariants = VariantProps<typeof badgeVariants>;
export type BadgeVariant = NonNullable<BadgeVariants["variant"]>;
