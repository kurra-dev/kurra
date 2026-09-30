import { cva, type VariantProps } from "class-variance-authority";

// Hover and active never step the fill of a disabled or unavailable button; classes stay literal so Tailwind sees them.
const base =
  "focus-ring relative inline-flex size-control shrink-0 cursor-pointer items-center justify-center rounded-control border border-solid border-transparent transition-colors duration-fast ease-std " +
  "[&>[data-slot=button-label]]:flex pointer-coarse:[&_svg[data-size='16']]:size-5 " +
  "aria-busy:cursor-progress " +
  "aria-disabled:cursor-not-allowed aria-disabled:border-dashed aria-disabled:border-border-disabled aria-disabled:bg-bg-disabled aria-disabled:text-fg-disabled " +
  "disabled:cursor-not-allowed disabled:border-dashed disabled:border-border-disabled disabled:bg-bg-disabled disabled:text-fg-disabled " +
  "forced-colors:aria-disabled:[forced-color-adjust:none] forced-colors:disabled:[forced-color-adjust:none]";

const ghostLook =
  "bg-transparent text-fg-muted forced-colors:border-[ButtonText] not-aria-disabled:not-disabled:hover:bg-bg-subtle not-aria-disabled:not-disabled:hover:text-fg-default not-aria-disabled:not-disabled:active:bg-bg-inset";

export const iconButtonVariants = cva(base, {
  variants: {
    variant: {
      ghost: ghostLook,
      secondary:
        "border-border-control bg-bg-surface text-fg-default surface-subtle:border-border-strong-subtle surface-inset:border-border-strong-subtle not-aria-disabled:not-disabled:hover:bg-bg-subtle not-aria-disabled:not-disabled:active:bg-bg-inset not-aria-disabled:not-disabled:forced-colors:hover:border-[Highlight]",
      danger:
        "bg-transparent text-fg-muted forced-colors:border-[ButtonText] not-aria-disabled:not-disabled:hover:bg-verdict-block-bg not-aria-disabled:not-disabled:hover:text-verdict-block not-aria-disabled:not-disabled:active:bg-bg-inset",
    },
  },
  defaultVariants: { variant: "ghost" },
});

export type IconButtonVariants = VariantProps<typeof iconButtonVariants>;
export type IconButtonVariant = NonNullable<IconButtonVariants["variant"]>;
