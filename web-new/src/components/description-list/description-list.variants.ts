import { cva, type VariantProps } from "class-variance-authority";

// The container wraps the dl so the dl's own grid can answer to it (CC-59).
export const descriptionListContainerClass =
  "block w-full min-w-0 @container/x-description-list";

const base =
  "m-0 grid w-full min-w-0 rounded-panel border border-border-default bg-bg-surface px-4 py-3";

export const descriptionListVariants = cva(base, {
  variants: {
    variant: {
      inline: "",
      stacked: "",
      grid: "grid-cols-3 gap-x-4 gap-y-3 @max-[800px]/x-description-list:grid-cols-2 @max-[480px]/x-description-list:grid-cols-1",
    },
  },
  defaultVariants: { variant: "inline" },
});

export type DescriptionListVariants = VariantProps<
  typeof descriptionListVariants
>;

// Inline: term column 160 (128 compact), clamped to 128 to 192 (DSC-05). Stacked under 480.
const rowBase =
  "grid items-baseline min-h-[36px] py-1 [[data-density=compact]_&]:min-h-8 [--x-description-list-term-w:160px] [[data-density=compact]_&]:[--x-description-list-term-w:128px]";
const inlineCols =
  "grid-cols-[clamp(128px,var(--x-description-list-term-w),192px)_minmax(0,1fr)] gap-x-4";
const stackedRow = "grid-cols-1 gap-y-[calc(var(--space-1)/2)]";
const stackedNarrow =
  "@max-[480px]/x-description-list:not-in-data-[density=compact]:grid-cols-1 " +
  "@max-[480px]/x-description-list:not-in-data-[density=compact]:gap-y-[calc(var(--space-1)/2)] " +
  "@max-[480px]/x-description-list:not-in-data-[density=compact]:py-[calc(var(--space-1)*1.5)]";

export const itemVariants = cva(rowBase, {
  variants: {
    variant: {
      inline: `${inlineCols} ${stackedNarrow}`,
      stacked: stackedRow,
      grid: `${stackedRow} py-0 ${stackedNarrow}`,
    },
  },
  defaultVariants: { variant: "inline" },
});

export const termClass =
  "m-0 text-fg-muted [font:600_12px/16px_var(--font-sans)]";

export const detailsClass =
  "m-0 flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-body text-fg-default wrap-anywhere " +
  "has-[[data-slot=copy-control],[data-slot=button]]:gap-y-2";

export const groupLabelRowClass = "col-span-full block min-w-0 not-first:pt-3";
export const groupLabelClass =
  "m-0 block pb-1 pt-0 text-overline uppercase tracking-[0.06em] text-fg-subtle";

export const emptyClass = "text-fg-subtle";
