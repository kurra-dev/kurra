import { cva, type VariantProps } from "class-variance-authority";

// Classes stay literal so Tailwind sees them. The panel spans the viewport under 640 (md) or under 360 (sm, which is
// capped at 360 by DRW-01) on the overlay root `vp` (STACK 13); it then drops its left edge and takes 16 px padding.
// The paddings are custom properties the parts read, so size and short never multiply the parts' class lists.
// Short: `data-short`, written by the shell and only read here (R-23).

/** Panel skin and placement. Motion belongs to `DrawerContent`; the layer class comes from the stack. */
export const drawerVariants = cva(
  [
    "pointer-events-auto absolute right-0 flex min-w-0 flex-col border-s border-border-default bg-bg-raised text-body text-fg-default shadow-dialog outline-none",
    "forced-colors:border-[CanvasText] contrast-more:border-border-strong",
    "[--drawer-px:var(--space-6)] [--drawer-py:var(--space-4)] [--drawer-bpb:var(--space-6)]",
    "[[data-short]_&]:[--drawer-px:var(--space-4)] [[data-short]_&]:[--drawer-py:var(--space-2)] [[data-short]_&]:[--drawer-bpb:var(--space-3)]",
  ],
  {
    variants: {
      variant: {
        modal: "inset-y-0",
        inspector: "top-(--topbar-h) bottom-0",
      },
      size: {
        md: "w-drawer max-w-full @max-[639.98px]/vp:w-full @max-[639.98px]/vp:border-s-0 @max-[639.98px]/vp:pe-(--safe-r) @max-[639.98px]/vp:[--drawer-px:var(--space-4)] @max-[639.98px]/vp:[--drawer-bpb:var(--space-4)]",
        sm: "w-full max-w-drawer-sm @max-[359.98px]/vp:border-s-0 @max-[359.98px]/vp:pe-(--safe-r) @max-[359.98px]/vp:[--drawer-px:var(--space-4)] @max-[359.98px]/vp:[--drawer-bpb:var(--space-4)]",
      },
    },
    defaultVariants: { variant: "modal", size: "md" },
  },
);
export type DrawerVariants = VariantProps<typeof drawerVariants>;

/** Slides in from the right on mount only (the stack removes the panel at once on close). */
export const drawerMotion =
  "transition-[translate] duration-slow ease-out starting:translate-x-[100vw] motion-reduce:transition-none motion-reduce:starting:translate-x-0";

export const headerClass =
  "flex min-h-[56px] items-start gap-3 px-(--drawer-px) py-(--drawer-py) pt-[calc(var(--drawer-py)+var(--safe-t))] [[data-short]_&]:min-h-12";

export const bodyClass =
  "@container/vp grid min-h-0 flex-1 auto-rows-max content-start gap-4 overflow-y-auto px-(--drawer-px) pb-(--drawer-bpb) text-body";

export const footerClass =
  "flex min-h-16 flex-wrap items-center justify-end gap-2 border-t border-border-default px-(--drawer-px) pt-(--drawer-py) pb-[calc(var(--drawer-py)+var(--safe-b))] *:shrink-0";

export const titleClass = "m-0 text-sub text-fg-default wrap-anywhere";
export const descriptionClass = "mt-1 text-small text-fg-muted";
export const metaClass =
  "mt-1 flex flex-wrap items-center gap-2 text-small text-fg-muted";
