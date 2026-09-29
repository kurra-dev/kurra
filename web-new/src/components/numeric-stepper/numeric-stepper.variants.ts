import { cva, type VariantProps } from "class-variance-authority";

// One form, no axes (STP spec 4); density and pointer come through --stepper-w and --control-h.
export const numericStepperVariants = cva("grid w-fit min-w-0 gap-2");
export type NumericStepperVariants = VariantProps<
  typeof numericStepperVariants
>;

export const rowVariants = cva(
  "flex items-center gap-2 @max-cq-xs/vp:flex-col @max-cq-xs/vp:items-start @max-cq-xs/vp:gap-1",
);

// 136 / 120 / 160 wide, the two 8px gaps included; the unit sits outside.
export const controlVariants = cva(
  "flex w-[var(--stepper-w)] flex-none items-center gap-2",
);

export const stepButtonVariants = cva("size-control min-w-0 flex-none px-0");

export const inputSlotVariants = cva("min-w-0 flex-1");

export const inputBoxVariants = cva("min-w-0 max-w-none");

export const inputVariants = cva("px-0 text-center font-mono!");

export const unitVariants = cva("text-body text-fg-muted");

export const hintVariants = cva("text-small text-fg-muted");
