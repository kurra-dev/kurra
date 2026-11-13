import { cva, type VariantProps } from "class-variance-authority";

const base =
  "focus-ring relative inline-flex h-control min-w-btn cursor-pointer items-center justify-center gap-2 whitespace-nowrap rounded-control border border-solid px-pad text-body-medium transition-colors duration-fast ease-std " +
  "aria-busy:cursor-progress " +
  "aria-disabled:cursor-not-allowed aria-disabled:border-dashed aria-disabled:border-border-disabled aria-disabled:bg-bg-disabled aria-disabled:text-fg-disabled " +
  "disabled:cursor-not-allowed disabled:border-dashed disabled:border-border-disabled disabled:bg-bg-disabled disabled:text-fg-disabled " +
  "forced-colors:aria-disabled:[forced-color-adjust:none] forced-colors:disabled:[forced-color-adjust:none]";

// Unpressed is the secondary look; pressed is a brand border, the light brand row fill and the check glyph, never a verdict color (TGB-04).
const off =
  "border-border-control bg-bg-surface text-fg-default surface-subtle:border-border-strong-subtle surface-inset:border-border-strong-subtle " +
  "not-aria-disabled:not-disabled:data-[state=off]:hover:bg-bg-subtle not-aria-disabled:not-disabled:data-[state=off]:active:bg-bg-inset";

const on =
  "not-aria-disabled:not-disabled:data-[state=on]:border-brand not-aria-disabled:not-disabled:data-[state=on]:bg-brand-row not-aria-disabled:not-disabled:data-[state=on]:text-fg-default " +
  "not-aria-disabled:not-disabled:data-[state=on]:hover:bg-brand-row not-aria-disabled:not-disabled:data-[state=on]:active:bg-brand-row " +
  "not-aria-disabled:not-disabled:data-[state=on]:forced-colors:border-[Highlight]";

export const toggleButtonVariants = cva(`${base} ${off} ${on}`, {
  variants: {
    iconOnly: {
      true: "size-control min-w-0 px-0",
      false: "",
    },
  },
  defaultVariants: { iconOnly: false },
});

export type ToggleButtonVariants = VariantProps<typeof toggleButtonVariants>;
