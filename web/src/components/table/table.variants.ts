import { cva } from "class-variance-authority";

import { quietRowLinks } from "../link/link.variants";

// Base: bordered panel that clips its corners without becoming a scroller (sticky headers stay page-level).
export const tableVariants = cva(
  `@container/x-table relative w-full min-w-0 overflow-clip rounded-panel border border-border-default bg-bg-surface text-body text-fg-default ${quietRowLinks}`,
  {
    variants: {
      variant: { ledger: "", registry: "" },
      density: { comfortable: "", compact: "" },
    },
    defaultVariants: { variant: "registry" },
  },
);

export const toolbarClasses =
  "flex flex-wrap items-center gap-2 border-b border-border-default bg-bg-surface p-3";

export const headRowClasses =
  "bg-bg-subtle text-fg-muted text-small border-b border-border-default";

export const headClasses = "text-small";

export const sortButtonClasses = [
  "group/sort inline-flex min-h-target min-w-0 whitespace-nowrap cursor-pointer appearance-none items-center gap-1 rounded-sm border-0 bg-transparent [padding-inline:2px]",
  "text-inherit hover:text-fg-default focus-ring",
  "pointer-coarse:min-h-target-touch",
].join(" ");

export const sortArrowClasses =
  // eslint-disable-next-line kurra/no-hover-only -- a hint on the column header button, which is always visible and focusable
  "inline-flex size-3 shrink-0 items-center justify-center opacity-0 group-hover/sort:opacity-100 group-focus-visible/sort:opacity-100 group-data-[sorted]/sort:opacity-100";

export const rowClasses = [
  "group/row border-b border-border-default bg-bg-surface text-body",
  "hover:bg-bg-row-hover aria-selected:bg-brand-row aria-selected:shadow-[inset_2px_0_0_var(--brand)]",
  "focus-ring-inset transition-colors duration-fast",
  "fc-selected data-[selected]:forced-colors:border-s-[Highlight]",
].join(" ");

export const revealClasses = [
  "opacity-0 group-hover/row:opacity-100 group-focus-within/row:opacity-100",
  "group-data-[selected]/row:opacity-100 pointer-coarse:opacity-100",
  "group-data-[selecting]/row:opacity-100",
].join(" ");

export const cellTextClasses = "min-w-0 truncate";
