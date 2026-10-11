import { cva, type VariantProps } from "class-variance-authority";

// The container is never tinted by severity (G-10): only the glyph carries the tone.
export const toastItemVariants = cva(
  "flex w-full max-w-toast min-w-0 items-center rounded-panel border border-border-default bg-bg-raised px-4 py-3 text-body text-fg-default shadow-menu " +
    "transition-[opacity,translate] duration-base ease-out data-[state=closed]:opacity-0 data-[state=closed]:duration-fast " +
    "data-[swipe=move]:translate-x-(--radix-toast-swipe-move-x) data-[swipe=move]:transition-none " +
    "data-[swipe=end]:translate-x-(--radix-toast-swipe-end-x) data-[swipe=end]:opacity-0",
  {
    variants: {
      enter: {
        rise: "starting:translate-y-2 starting:opacity-0 motion-reduce:starting:translate-y-0",
        none: "",
      },
    },
    defaultVariants: { enter: "rise" },
  },
);

export const toastGlyphVariants = cva("flex shrink-0", {
  variants: {
    tone: {
      success: "text-fg-muted",
      info: "text-fg-muted",
      error: "text-verdict-block",
    },
  },
  defaultVariants: { tone: "success" },
});

export const toastRegionClass =
  "pointer-events-auto absolute inset-x-4 bottom-4 z-toast m-0 flex max-w-toast list-none flex-col gap-2 p-0 " +
  "@max-cq-sm/vp:bottom-[calc(var(--space-4)+var(--safe-b)+var(--overlay-bottom-inset,0px))] @max-cq-sm/vp:max-w-none";

export const toastActionClass =
  "h-auto min-h-target min-w-0 px-2 text-brand text-body-strong not-aria-disabled:not-disabled:hover:text-brand-hover pointer-coarse:min-target-touch";

export const toastDismissClass = "size-6 pointer-coarse:min-target-touch";

export type ToastItemVariants = VariantProps<typeof toastItemVariants>;
