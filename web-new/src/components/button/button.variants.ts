import { cva, type VariantProps } from "class-variance-authority";

// Hover and active never step the fill of a disabled or unavailable button (CC-30(6)); classes stay literal so Tailwind sees them.

const base =
  "focus-ring relative inline-flex h-control min-w-btn cursor-pointer items-center justify-center gap-2 whitespace-nowrap rounded-control border border-solid px-pad text-body-medium no-underline transition-colors duration-fast ease-std hover:no-underline " +
  "aria-busy:cursor-progress " +
  "aria-disabled:cursor-not-allowed aria-disabled:border-dashed aria-disabled:border-border-disabled aria-disabled:bg-bg-disabled aria-disabled:text-fg-disabled " +
  "disabled:cursor-not-allowed disabled:border-dashed disabled:border-border-disabled disabled:bg-bg-disabled disabled:text-fg-disabled " +
  "forced-colors:aria-disabled:[forced-color-adjust:none] forced-colors:disabled:[forced-color-adjust:none]";

export const buttonVariants = cva(base, {
  variants: {
    variant: {
      primary:
        "border-transparent bg-brand text-on-brand not-aria-disabled:not-disabled:hover:bg-brand-hover not-aria-disabled:not-disabled:active:bg-brand-hover forced-colors:[forced-color-adjust:none] forced-colors:border-[Highlight] not-aria-disabled:not-disabled:forced-colors:hover:bg-[HighlightText] not-aria-disabled:not-disabled:forced-colors:hover:text-[Highlight]",
      secondary:
        "border-border-control bg-bg-surface text-fg-default surface-subtle:border-border-strong-subtle surface-inset:border-border-strong-subtle not-aria-disabled:not-disabled:hover:bg-bg-subtle not-aria-disabled:not-disabled:active:bg-bg-inset not-aria-disabled:not-disabled:forced-colors:hover:border-[Highlight]",
      ghost:
        "border-transparent bg-transparent text-fg-muted not-aria-disabled:not-disabled:hover:bg-bg-subtle not-aria-disabled:not-disabled:hover:text-fg-default not-aria-disabled:not-disabled:active:bg-bg-inset",
      danger:
        "border-verdict-block bg-bg-surface text-verdict-block not-aria-disabled:not-disabled:hover:bg-verdict-block-bg not-aria-disabled:not-disabled:active:bg-verdict-block-bg",
      "danger-solid":
        "border-transparent bg-danger-solid text-on-danger not-aria-disabled:not-disabled:hover:bg-danger-solid-hover not-aria-disabled:not-disabled:active:bg-danger-solid-hover forced-colors:[forced-color-adjust:none] forced-colors:border-[ButtonText]",
    },
  },
  defaultVariants: { variant: "secondary" },
});

export type ButtonVariants = VariantProps<typeof buttonVariants>;
export type ButtonVariant = NonNullable<ButtonVariants["variant"]>;
