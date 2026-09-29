import { cva } from "class-variance-authority";

// `variant` is behavior only: same visuals, mirrored as data-variant (TGI section 5.1).
export const tagInputVariants = cva(
  "@container/x-tag-input grid w-full min-w-field max-w-form gap-1",
  {
    variants: { variant: { free: "", validated: "" } },
    defaultVariants: { variant: "free" },
  },
);

export const tagInputBox = [
  "flex min-h-control w-full min-w-0 max-h-40 flex-wrap items-center gap-2 overflow-y-auto p-1",
  "rounded-control border border-border-strong bg-bg-surface text-fg-default",
  "transition-colors duration-fast ease-std",
  "not-data-[readonly]:not-data-[disabled]:hover:border-fg-muted",
  "has-[input:focus-visible]:border-brand focus-ring-within has-[input:focus-visible]:outline-offset-1!",
  "data-[readonly]:border-border-default data-[readonly]:bg-bg-subtle",
  "data-[disabled]:cursor-not-allowed data-[disabled]:border-dashed data-[disabled]:border-border-disabled data-[disabled]:bg-bg-disabled data-[disabled]:text-fg-disabled",
  "data-[invalid]:border-verdict-block",
].join(" ");

export const tagInputControl =
  "h-6 min-w-24 px-2 @max-cq-xs/x-tag-input:basis-full";

// Chips wrap, never truncate (TGI-04); the specimen draws the edge and fill on the chip.
export const tagInputChip = [
  "h-auto min-h-[var(--target-min)] min-w-0 max-w-full shrink whitespace-normal [overflow-wrap:anywhere]",
  "border border-border-default bg-bg-surface pad-chip [padding-inline-end:0]",
  "[&_[data-slot=tag-label]]:min-w-0 [&_[data-slot=tag-remove]]:-my-px [&_[data-slot=tag-remove]]:shrink-0",
].join(" ");
