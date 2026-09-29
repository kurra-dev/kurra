import { cva } from "class-variance-authority";

// Whole literals so Tailwind sees them (CC-30).
export const dateTimePickerVariants = cva(
  "@container/x-datetime-trigger grid w-full gap-2",
  {
    variants: {
      variant: {
        single: "",
        range: "max-w-[var(--x-dtp-range-max)] [--x-dtp-range-max:440px]",
      },
    },
    defaultVariants: { variant: "single" },
  },
);

export const innerVariants = cva("flex w-full items-stretch gap-2", {
  variants: {
    variant: {
      single: "min-w-44 max-w-[340px]",
      range: "",
    },
  },
});

export const surfaceVariants = cva(
  "[--x-dtp-time-w:72px] w-max max-w-full p-3",
  {
    variants: { sheet: { true: "w-full p-0", false: "" } },
    defaultVariants: { sheet: false },
  },
);

export const bodyVariants = cva("grid gap-4", {
  variants: {
    two: { true: "grid-cols-[auto_1fr]", false: "grid-cols-1" },
    sheet: { true: "px-4", false: "" },
  },
  defaultVariants: { two: false, sheet: false },
});

export const presetsVariants = cva("grid content-start", {
  variants: {
    two: {
      true: "min-w-[120px]",
      false: "w-0 min-w-full grid-flow-col auto-cols-max overflow-x-auto",
    },
  },
  defaultVariants: { two: false },
});

export const fieldsVariants = cva("grid items-end gap-2", {
  variants: { two: { true: "grid-cols-2", false: "grid-cols-1" } },
  defaultVariants: { two: false },
});

export const footerVariants = cva(
  "flex flex-wrap items-center justify-between gap-3 border-t border-border-default pt-3",
);
