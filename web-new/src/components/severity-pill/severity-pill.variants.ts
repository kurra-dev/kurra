import { cva, type VariantProps } from "class-variance-authority";

// A rounded rectangle, not the verdict pill's full round: the shape is the second cue that this is a severity and
// not a verdict (G-10). The border is 1px in the level's own border token; critical adds an inner 1px ring.
export const severityPillVariants = cva(
  "inline-flex h-5 shrink-0 items-center gap-1 rounded-control border border-solid pad-chip whitespace-nowrap text-small-strong forced-colors:bg-transparent",
  {
    variants: {
      level: {
        info: "text-severity-info bg-severity-info-bg border-severity-info-bd",
        low: "text-severity-low bg-severity-low-bg border-severity-low-bd",
        moderate:
          "text-severity-moderate bg-severity-moderate-bg border-severity-moderate-bd",
        high: "text-severity-high bg-severity-high-bg border-severity-high-bd",
        critical:
          "text-severity-critical bg-severity-critical-bg border-severity-critical-bd shadow-[inset_0_0_0_1px_var(--severity-critical-bd)]",
        unknown:
          "text-severity-info bg-severity-info-bg border-dashed border-severity-info-bd",
      },
    },
    defaultVariants: { level: "unknown" },
  },
);

export type SeverityPillVariants = VariantProps<typeof severityPillVariants>;
