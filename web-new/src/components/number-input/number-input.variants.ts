import { cva } from "class-variance-authority";

// One form, no axes (NUM section 5.1). The value area is sized by --x-number-input-chars and -floor.
export const numberInputVariants = cva(
  "inline-flex max-w-full items-center gap-2 self-start justify-self-start @max-cq-xs/vp:flex-wrap",
);

export const boxClass = "w-auto min-w-0 max-w-none flex-none";

export const inputClass =
  "w-[calc(max(var(--x-number-input-floor),var(--x-number-input-chars)*9px+2*var(--pad-x)))] flex-none text-end text-body-tabular";

export const unitClass =
  "border-l border-border-default bg-bg-subtle px-3 text-body whitespace-nowrap rounded-r-[calc(var(--radius-control)-1px)]";

export const unitDisabledClass = "bg-transparent text-fg-disabled";

export const stepButtonClass = "size-control min-w-0 flex-none px-0";
