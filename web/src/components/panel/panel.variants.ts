import { cva } from "class-variance-authority";

// Whole literals so Tailwind sees them (CC-30). No fill on inner parts: the root paints the surface.
export const panelClass =
  "group/panel min-w-panel overflow-clip rounded-panel border border-border-default bg-bg-surface contrast-more:border-border-strong in-data-[slot=drawer-body]:rounded-none in-data-[slot=drawer-body]:border-0";

// Strip: SectionHeader supplies the surface, edge and radius; the spacer and empty group are set here. The vertical
// padding is always there (the bottom one less the 1px edge): one line of content (at most 32px) still centers in the
// minimum height, and when the description wraps under the title (a panel in a narrow column) the title keeps its
// distance from the top edge.
export const headerClass =
  "min-h-panel-header justify-start gap-x-2 rounded-t-none pt-2 pb-[calc(var(--space-2)-1px)] compact:pt-1 compact:pb-[calc(var(--space-1)-1px)] [&>div:empty]:hidden group-data-[state=closed]/panel:border-b-0 contrast-more:border-border-strong";

export const titleClass =
  "m-0 min-w-0 text-fg-default text-sub compact:text-body-strong";

export const toggleClass =
  "focus-ring flex min-h-control min-w-0 cursor-pointer items-center gap-2 rounded-control border-0 bg-transparent p-0 text-left text-inherit [font:inherit]";

export const chevronClass =
  "inline-flex text-fg-subtle transition-transform duration-fast ease-std motion-reduce:transition-none in-data-[state=closed]:-rotate-90";

export const lockClass = "inline-flex shrink-0";

export const descriptionClass = "m-0 text-small text-fg-muted";

// Contents: the actions wrap as flex items of the strip; the spacer pushes them right.
export const actionsClass =
  "contents before:flex-1 [&>[data-panel-collapse=hide-narrow]]:@max-cq-md/vp:hidden [&>[data-panel-collapse=show-narrow]]:hidden [&>[data-panel-collapse=show-narrow]]:@max-cq-md/vp:inline-flex";

export const bodyVariants = cva("min-w-0", {
  variants: {
    variant: {
      padded: "p-4 compact:p-3",
      flush: "",
      locked: "p-4 compact:p-3",
    },
  },
  defaultVariants: { variant: "padded" },
});

export const lockedBodyClass =
  "grid justify-items-start gap-2 text-body text-fg-muted";

export const skeletonBodyClass = "grid gap-2";

export const footerClass =
  "flex min-h-panel-footer items-center gap-2 border-t border-border-default bg-bg-subtle px-4 text-small text-fg-muted compact:px-3 contrast-more:border-border-strong";
