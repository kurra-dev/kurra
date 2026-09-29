import { cva } from "class-variance-authority";

export const codeInputVariants = cva(
  "@container/x-code-input grid w-full min-w-0 max-w-form gap-1",
  {
    variants: { variant: { single: "", multi: "" } },
    defaultVariants: { variant: "single" },
  },
);

/** Monospace type on the control; 16px on coarse pointers (no iOS zoom). */
export const codeInputTypeClass =
  "text-mono ligatures-none pointer-coarse:text-input-mono";

export const codeInputMultiClass =
  "whitespace-pre overflow-auto [overflow-wrap:normal] [@media(max-height:639px)]:[--x-code-input-min-rows:6] min-h-[calc(var(--x-textarea-min-rows)*1lh+2*var(--space-2)+2px)]";

// The input is 2px shorter than the control (the box border) and centered, as the specimen draws it.
export const codeInputSingleClass =
  "h-[calc(var(--control-h)-2px)] self-center";
