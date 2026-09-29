import { cva, type VariantProps } from "class-variance-authority";

// A grid keeps the empty action and dismiss tracks, so text width matches with or without them.
const base =
  "grid w-full min-w-0 min-h-12 grid-cols-[auto_minmax(0,1fr)_auto_auto] items-center gap-3 rounded-panel border border-solid px-4 py-3 text-body text-fg-default " +
  "@max-cq-sm/vp:grid-cols-[auto_minmax(0,1fr)_auto]";

export const bannerVariants = cva(base, {
  variants: {
    tone: {
      info: "border-border-default bg-bg-subtle",
      warning:
        "border-[color-mix(in_srgb,var(--verdict-quarantine)_40%,transparent)] bg-verdict-quarantine-bg contrast-more:border-current",
      error:
        "border-[color-mix(in_srgb,var(--verdict-block)_40%,transparent)] bg-verdict-block-bg contrast-more:border-current",
    },
  },
  defaultVariants: { tone: "info" },
});

export const bannerGlyphVariants = cva("col-start-1 row-start-1", {
  variants: {
    tone: {
      info: "text-fg-muted",
      warning: "text-verdict-quarantine",
      error: "text-verdict-block",
    },
  },
  defaultVariants: { tone: "info" },
});

export const bannerSlots = {
  message:
    "col-start-2 row-start-1 grid min-w-0 gap-1 [overflow-wrap:anywhere]",
  action:
    "col-start-3 row-start-1 @max-cq-sm/vp:col-span-3 @max-cq-sm/vp:col-start-1 @max-cq-sm/vp:row-start-2 @max-cq-sm/vp:*:w-full",
  dismiss: "col-start-4 row-start-1 @max-cq-sm/vp:col-start-3",
  lead: "font-semibold after:content-['.']",
} as const;

export type BannerVariants = VariantProps<typeof bannerVariants>;
