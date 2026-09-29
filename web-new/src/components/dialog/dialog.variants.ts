import { cva, type VariantProps } from "class-variance-authority";

// Classes stay literal so Tailwind sees them. Sheet: under 480 on the overlay root `vp` (CC-62). Short: also
// `data-short`, written by the shell and only read here (R-23).

/** Panel skin, shared with confirm-dialog. Positioning and motion belong to `DialogContent`. */
export const dialogVariants = cva(
  [
    "relative flex min-w-0 flex-col rounded-dialog border border-border-default bg-bg-raised text-body text-fg-default shadow-dialog contrast-more:border-border-strong",
    "w-[calc(100%-var(--space-8))] max-h-[calc(100%-2*var(--space-8))]",
    "@max-cq-sm/vp:w-full @max-cq-sm/vp:max-w-none @max-cq-sm/vp:max-h-[calc(100%-var(--space-8))] @max-cq-sm/vp:rounded-t-sheet @max-cq-sm/vp:rounded-b-none @max-cq-sm/vp:border-b-0",
    "@max-cq-sm/vp:[[data-short]_&]:h-full @max-cq-sm/vp:[[data-short]_&]:max-h-none @max-cq-sm/vp:[[data-short]_&]:rounded-none @max-cq-sm/vp:[[data-short]_&]:border-0",
  ],
  {
    variants: {
      size: {
        sm: "max-w-dialog-sm",
        md: "max-w-dialog-md",
        lg: "max-w-dialog-lg",
      },
    },
    defaultVariants: { size: "md" },
  },
);
export type DialogVariants = VariantProps<typeof dialogVariants>;

/** Centered in the overlay root; a bottom sheet under 480; fills a short phone. */
export const dialogPlacement =
  "pointer-events-auto absolute inset-0 m-auto h-fit @max-cq-sm/vp:top-auto @max-cq-sm/vp:m-0 @max-cq-sm/vp:[[data-short]_&]:top-0 @max-cq-sm/vp:[[data-short]_&]:h-full";

/** Fade plus 8px rise; the sheet slides up. `starting:` runs on mount only (the stack removes the panel at once). */
export const dialogMotion =
  "transition-[opacity,translate] duration-slow ease-out starting:translate-y-2 starting:opacity-0 @max-cq-sm/vp:starting:translate-y-[100dvh] motion-reduce:transition-none motion-reduce:starting:translate-y-0 motion-reduce:starting:opacity-100";

export const headerClass =
  "flex min-h-[56px] items-start gap-3 px-6 py-4 @max-cq-sm/vp:p-4 @max-cq-sm/vp:[[data-short]_&]:min-h-12 @max-cq-sm/vp:[[data-short]_&]:px-4 @max-cq-sm/vp:[[data-short]_&]:py-2";

export const bodyClass =
  "@container/vp grid min-h-0 flex-1 content-start gap-4 overflow-y-auto px-6 pb-6 text-body @max-cq-sm/vp:px-4 @max-cq-sm/vp:pb-4";

export const footerClass =
  "flex min-h-16 items-center justify-end gap-2 border-t border-border-default px-6 py-4 *:shrink-0 " +
  "@max-cq-sm/vp:flex-col @max-cq-sm/vp:items-stretch @max-cq-sm/vp:px-4 @max-cq-sm/vp:pt-4 @max-cq-sm/vp:pb-[calc(var(--space-4)+var(--safe-b))] @max-cq-sm/vp:*:w-full " +
  "@max-cq-sm/vp:[[data-short]_&]:flex-row @max-cq-sm/vp:[[data-short]_&]:py-2 @max-cq-sm/vp:[[data-short]_&]:pb-[calc(var(--space-2)+var(--safe-b))] @max-cq-sm/vp:[[data-short]_&]:*:w-auto @max-cq-sm/vp:[[data-short]_&]:*:h-auto @max-cq-sm/vp:[[data-short]_&]:*:min-h-control";
