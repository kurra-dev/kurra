import { cva, type VariantProps } from "class-variance-authority";

// Two columns from the vp threshold cq-md (720); the specimen draws the control column 200 to 340px.
export const settingsRowVariants = cva(
  [
    "relative grid min-h-row2 grid-cols-1 items-start gap-3 border-b border-border-default p-4 last:border-b-0",
    "@cq-md/vp:grid-cols-[minmax(0,1fr)_minmax(200px,340px)] @cq-md/vp:gap-x-6 @cq-md/vp:gap-y-2",
    "data-[dirty]:shadow-[inset_2px_0_0_var(--brand)]",
  ],
  {
    variants: {
      variant: { local: "", inherited: "", overridden: "" },
    },
    defaultVariants: { variant: "local" },
  },
);
export type SettingsRowVariants = VariantProps<typeof settingsRowVariants>;

export const groupClass = "block min-w-0 border-border-default";
export const textColumn = "grid min-w-0 grid-cols-1 gap-1";
export const heading =
  "flex flex-wrap items-center gap-2 text-body-strong text-fg-default";
export const descriptionClass = "m-0 max-w-[68ch] text-body text-fg-muted";
export const controlColumn = "flex min-w-0 flex-wrap items-center gap-2";
// The chip may wrap inside a narrow row instead of overflowing it (200% zoom).
export const chipFit = "h-auto min-h-5 max-w-full min-w-0 whitespace-normal";
export const overriddenChip = "bg-bg-subtle text-fg-default";
export const dirtyText = "text-small text-fg-muted";
export const lockedClass =
  "inline-flex min-h-control items-center gap-2 text-body text-fg-muted";

// Override sits at 44px when stacked or on a coarse pointer (SET-06, D-21).
export const overrideButton =
  "max-w-full whitespace-normal @max-cq-md/vp:min-target-touch pointer-coarse:min-target-touch";
export const resetButton = [
  "h-auto min-h-control max-w-full min-w-0 gap-1 border-0 px-2 text-start whitespace-normal text-brand underline underline-offset-2 pointer-coarse:min-target-touch",
  "not-aria-disabled:not-disabled:hover:bg-transparent not-aria-disabled:not-disabled:hover:text-brand-hover",
  "not-aria-disabled:not-disabled:active:bg-transparent",
].join(" ");
