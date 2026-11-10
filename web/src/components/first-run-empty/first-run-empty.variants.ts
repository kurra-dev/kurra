import { cva } from "class-variance-authority";

// Panel max width is a CC-14 hook: `--x-first-run-panel-w`.
export const rootClass = "w-full max-w-[var(--x-first-run-panel-w,760px)]";

// 49px: 12 + 24 + 12 padding plus the 1px rule, as the specimen draws it (Panel alone gives 48).
export const headerClass = "min-h-[49px] flex-wrap justify-between gap-2";
export const progressClass = "text-small text-fg-muted";
export const headerAsideClass = "flex flex-wrap items-center gap-2";

export const stepsClass = "m-0 grid list-none p-0";

// Step row: badge, body, trailing action; stacks under 480 (`vp`). Min height 72px (5.1).
export const stepClass =
  "grid min-h-[72px] grid-cols-[24px_minmax(0,1fr)_auto] items-start gap-x-4 gap-y-1 border-t border-border-default p-4 first:border-t-0 @max-cq-sm/vp:grid-cols-[24px_minmax(0,1fr)]";

export const badgeVariants = cva(
  "box-border inline-grid size-stepper-node flex-none place-items-center rounded-pill border [font:600_12px/1_var(--font-mono)] forced-colors:border-[CanvasText]",
  {
    variants: {
      status: {
        complete: "border-fg-default text-fg-default",
        current: "border-[length:var(--focus-w)] border-brand text-brand",
        upcoming: "border-dashed border-border-strong text-fg-subtle",
      },
    },
    defaultVariants: { status: "upcoming" },
  },
);

export const bodyClass = "grid min-w-0 gap-[calc(var(--space-1)/2)]";
export const titleVariants = cva("m-0 rounded-sm text-body-strong focus-ring", {
  variants: {
    status: {
      complete: "text-fg-default",
      current: "text-fg-default",
      upcoming: "text-fg-subtle",
    },
  },
  defaultVariants: { status: "upcoming" },
});
export const descriptionVariants = cva("text-small", {
  variants: { status: { on: "text-fg-muted", off: "text-fg-subtle" } },
  defaultVariants: { status: "on" },
});

// Action slot: trailing at 480+, full width under it. Link keeps its natural width.
export const actionClass = "flex @max-cq-sm/vp:col-[1/3] @max-cq-sm/vp:mt-2";
export const buttonFillClass = "@max-cq-sm/vp:w-full";
export const linkClass = "@max-cq-sm/vp:col-2 @max-cq-sm/vp:justify-self-start";

export const clientClass =
  "col-[2/4] mt-2 grid min-w-0 gap-2 @max-cq-sm/vp:col-[1/3]";
export const endpointClass =
  "flex flex-wrap items-center gap-2 text-small text-fg-muted";
export const tabBarClass =
  "flex min-w-0 items-end border-b border-border-default";
export const tabListClass =
  // Scrolls sideways only: the padding holds the tab's underline (it hangs 1px below) and focus ring, so nothing scrolls up and down.
  "h-10 min-w-0 flex-initial gap-1 overflow-x-auto overflow-y-hidden border-b-0 bg-transparent px-0 pt-1 pb-px";
export const codeClass = "min-w-0 [&_[data-slot=code-block-body]]:max-h-40";

export const skeletonRowClass =
  "grid min-h-[72px] grid-cols-[24px_minmax(0,1fr)_auto] items-start gap-x-4 gap-y-1 border-t border-border-default p-4 first:border-t-0 @max-cq-sm/vp:grid-cols-[24px_minmax(0,1fr)]";
export const skeletonBodyClass = "grid gap-2";
export const moreClass =
  "h-9 min-w-0 gap-2 pointer-coarse:min-target-touch rounded-t-control rounded-b-none border-0 px-3 text-fg-muted";
