import { cva, type VariantProps } from "class-variance-authority";

export const inlineValidationVariants = cva(
  "m-0 flex items-start gap-2 text-small",
  {
    variants: {
      tone: {
        error: "text-verdict-block",
        warning: "text-verdict-quarantine",
        success: "text-verdict-allow",
        neutral: "text-fg-muted",
      },
    },
    defaultVariants: { tone: "error" },
  },
);

export type InlineValidationVariants = VariantProps<
  typeof inlineValidationVariants
>;
