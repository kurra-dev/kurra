import { cva } from "class-variance-authority";

// Whole literals so Tailwind sees them (CC-30). The header always sits on --bg-surface (G-15).
export const rootClass = "grid gap-2 px-6 pb-4 pt-6 @max-cq-md/vp:p-4";
export const rowClass =
  "flex flex-wrap items-start justify-between gap-4 @max-cq-md/vp:flex-col @max-cq-md/vp:gap-3";
export const idClass =
  "flex min-w-0 flex-[1_1_320px] gap-3 @max-cq-md/vp:w-full @max-cq-md/vp:flex-auto";
export const leadingClass = "flex shrink-0 items-start";
export const textClass = cva("grid min-w-0 flex-1", {
  variants: { loading: { true: "gap-2", false: "gap-1" } },
  defaultVariants: { loading: false },
});
export const titleLineClass = "flex min-w-0 flex-wrap items-center gap-2";
export const actionsClass = "flex flex-none items-center gap-2";

export const titleVariants = cva(
  "m-0 min-w-0 max-w-full overflow-hidden text-ellipsis whitespace-nowrap text-fg-default outline-none @max-cq-md/vp:[line-height:28px]",
  {
    variants: {
      mono: {
        true: "text-page-mono [font-size:22px]",
        false: "text-page @max-cq-md/vp:[font-size:20px]",
      },
    },
    defaultVariants: { mono: false },
  },
);
export const titleSkeletonClass = "block h-8 w-full";
export const titleLoadingClass = "w-[min(100%,220px)]";
export const descriptionSkeletonClass = "h-4 w-[min(100%,420px)]";

export const descriptionClass = "m-0 max-w-[68ch] text-body text-fg-muted";
export const descriptionClampClass = "@max-cq-sm/vp:line-clamp-2";

export const alertClass =
  "flex min-w-0 flex-wrap items-center gap-2 text-body text-fg-default";
export const tabsClass = "min-w-0";

export const condensedClass =
  "-mb-12 box-border flex h-12 items-center justify-between gap-3 rounded-t-panel pl-[max(var(--space-6),env(safe-area-inset-left))] pr-[max(var(--space-6),env(safe-area-inset-right))] forced-colors:data-stuck:border-b-[CanvasText] @max-cq-sm/vp:pl-[max(var(--space-4),env(safe-area-inset-left))] @max-cq-sm/vp:pr-[max(var(--space-4),env(safe-area-inset-right))]";
export const condensedTitleClass =
  "min-w-0 truncate text-section text-fg-default";

// The specimen sets the trail on a 20px line; breadcrumbs draws a 24px target (see HANDOFFS, Spec feedback).
export const crumbsClass =
  "flex [&_a]:min-h-5 [&_a]:py-0 [&_[data-slot=breadcrumbs-collapse]]:min-h-5 [&_[data-slot=breadcrumbs-parent]_svg]:size-4 [&_li[data-selected]]:before:[font-weight:600]";
