import { cva, type VariantProps } from "class-variance-authority";

// Spacing (FRM-07): gap-4 between fields, gap-4 plus mt-4 (32px) between sections, mb-3 legend to field.
export const formLayoutVariants = cva(
  [
    "flex w-full min-w-0 max-w-form flex-col gap-4",
    // Overlay hosts show the guard step alone; the fields stay mounted and keep their values.
    "in-data-[slot=dialog-content]:data-guarding:[&>:not([data-slot=form-layout-guard])]:hidden",
    "in-data-[slot=drawer-content]:data-guarding:[&>:not([data-slot=form-layout-guard])]:hidden",
    // Elsewhere the guard's own actions stand in for the footer's until it is answered.
    "data-guarding:[&>[data-slot=form-layout-footer]]:hidden",
  ].join(" "),
);

export const formLayoutHeaderVariants = cva(
  "flex min-w-0 flex-wrap items-center justify-between gap-x-4 gap-y-2",
);

export const formLayoutTitleVariants = cva(
  "m-0 min-w-0 text-section text-fg-default",
);

export const formLayoutScopeVariants = cva("flex min-w-0");

export const formLayoutSectionVariants = cva(
  "m-0 flex min-w-0 flex-col gap-4 border-0 p-0 [[data-slot=form-layout-section]+&]:mt-4",
);

export const formLayoutLegendVariants = cva(
  "mb-3 p-0 text-body-strong text-fg-default",
);

export const formLayoutDescriptionVariants = cva(
  "m-0 text-small text-fg-muted",
);

export const formLayoutRowVariants = cva(
  "grid min-w-0 grid-cols-1 gap-4 @cq-md/vp:grid-cols-2 @cq-md/vp:gap-6",
);

export const formLayoutFooterVariants = cva(
  "flex flex-wrap justify-end gap-2 border-t border-border-default pt-4 @max-cq-xs/vp:flex-col @max-cq-xs/vp:*:w-full",
);

// Pinned footer: keeps the divider, pads the safe area (FRM-12) and returns to the flow on a short viewport
// unless it sits in a dialog sheet (fragment part 11).
export const formLayoutStickyFooter =
  "border-border-default pb-safe-4 [[data-short]_&]:not-in-data-[slot=dialog-content]:static!";

export const formLayoutStatusVariants = cva(
  "mr-auto self-center text-small text-fg-muted @max-cq-xs/vp:mr-0",
);

export const formLayoutGuardVariants = cva(
  "grid min-w-0 gap-3 rounded-panel border border-border-default bg-bg-surface p-4",
);

export const formLayoutSummaryListVariants = cva(
  "m-0 grid list-none gap-1 p-0 text-small",
);

export type FormLayoutVariants = VariantProps<typeof formLayoutVariants>;
