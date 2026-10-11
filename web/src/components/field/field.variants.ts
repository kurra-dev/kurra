import { cva, type VariantProps } from "class-variance-authority";

export const fieldVariants = cva("min-w-0 w-full max-w-form", {
  variants: {
    variant: {
      default: "flex flex-col gap-1",
      "check-row":
        "grid grid-cols-[auto_1fr] items-start gap-x-2 gap-y-1 [&>:not([data-slot^=field-])]:col-start-1 [&>:not([data-slot^=field-])]:row-start-1",
      group: "m-0 flex flex-col gap-1 border-0 p-0",
    },
  },
  defaultVariants: { variant: "default" },
});

export type FieldVariants = VariantProps<typeof fieldVariants>;

// Label: flex so the Optional marker wraps with the label (FLD-06).
export const fieldLabelVariants = cva(
  "flex min-w-0 flex-wrap items-baseline break-words gap-x-2 gap-y-1 p-0 text-body-strong text-fg-default",
  {
    variants: {
      variant: {
        default: "",
        "check-row": "col-start-2 row-start-1",
        group: "",
      },
    },
    defaultVariants: { variant: "default" },
  },
);

export const fieldDescriptionVariants = cva(
  "m-0 min-w-0 break-words text-small text-fg-muted",
  {
    variants: {
      checkRow: { true: "col-start-2", false: "" },
    },
    defaultVariants: { checkRow: false },
  },
);
