import { cva } from "class-variance-authority";

import { quietRowLinks } from "../link/link.variants";

// The border and the surface live on the grid element (the specimen frames the grid, not the strip).
export const dataGridVariants = cva(
  `@container/x-data-grid relative grid w-full min-w-0 gap-2 text-body text-fg-default ${quietRowLinks}`,
  {
    variants: {
      variant: { selection: "", matrix: "", editable: "" },
      density: { comfortable: "", compact: "" },
    },
    defaultVariants: { variant: "selection", density: "comfortable" },
  },
);

export const toolbarClasses = "flex flex-wrap items-center gap-2";

export const statusClasses = "text-small text-fg-muted py-2";

export const sortButtonClasses = [
  "group/sort inline-flex min-h-target min-w-0 whitespace-nowrap cursor-pointer appearance-none items-center gap-1 rounded-sm border-0 bg-transparent [padding-inline:2px]",
  "text-inherit hover:text-fg-default focus-ring",
  "pointer-coarse:min-h-target-touch",
].join(" ");

export const sortArrowClasses =
  // eslint-disable-next-line kurra/no-hover-only -- a hint on the column header button, which is always visible and focusable
  "inline-flex size-3 shrink-0 items-center justify-center opacity-0 group-hover/sort:opacity-100 group-focus-visible/sort:opacity-100 group-data-[sorted]/sort:opacity-100";
