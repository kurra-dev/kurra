import { cva } from "class-variance-authority";

/** Root: the container the tier and the diffstat read (CC-59: rules live on the inner element). */
export const rootClass = "@container/x-diff block w-full min-w-0";

export const toolbarClass =
  "mb-2 flex flex-wrap items-center justify-between gap-3";
export const segmentWrapClass =
  "shrink-0 [&>[data-slot=segmented-control]]:w-auto";

export const statClass =
  "inline-flex items-center gap-2 text-mono-small text-fg-muted";
export const statTextClass = "font-mono";
export const squaresClass =
  "inline-flex [column-gap:2px] @max-cq-sm/x-diff:hidden";
export const squareVariants = cva("block size-2 border border-solid", {
  variants: {
    fill: {
      a: "border-fg-muted bg-fg-muted",
      r: "border-fg-muted bg-[repeating-linear-gradient(45deg,var(--fg-muted)_0_1px,transparent_1px_3px)]",
      n: "border-border-strong",
    },
  },
});

export const regionClass =
  "min-w-0 overflow-auto rounded-panel border border-solid border-border-default bg-bg-surface text-mono max-h-[60dvh] focus-ring";
export const tableClass = "w-full min-w-max border-collapse";

const cell = "px-2 py-0 whitespace-pre align-top";
export const cellClass = (h: string) => `${cell} ${h}`;
export const gutterClass =
  "w-[4ch] min-w-[4ch] select-none text-right text-fg-subtle [font-size:12px]";
export const signClass = "w-[2ch] select-none text-center text-fg-default";
export const dividerClass = "border-0 border-s border-border-default";
export const selectedGutterClass =
  "!text-fg-default shadow-[inset_2px_0_0_var(--brand)] forced-colors:[outline:2px_solid_Highlight] forced-colors:[outline-offset:-2px]";
export const addRowClass =
  "[&>td]:bg-diff-add-bg forced-colors:[&>td:first-child]:[border-inline-start:3px_solid_CanvasText]";
export const removeRowClass =
  "[&>td]:bg-diff-remove-bg forced-colors:[&>td:first-child]:[border-inline-start:3px_solid_CanvasText]";
export const hunkRowClass =
  "[&>td]:bg-brand-tint [&>td]:text-fg-muted [&>td]:[font-size:12px] [&>td]:align-middle";
export const foldRowClass =
  "[&>td]:bg-bg-subtle [&>td]:text-center [&>td]:align-middle";
export const startRowClass = "focus-ring-inset";
export const insClass = "bg-diff-add-word text-inherit no-underline";
export const delClass = "bg-diff-remove-word text-inherit no-underline";
export const foldButtonClass =
  "inline h-auto min-w-0 border-0 bg-transparent px-2 py-1 text-small-strong text-brand hover:bg-transparent hover:text-brand hover:underline pointer-coarse:inline-flex pointer-coarse:min-target-touch pointer-coarse:items-center";

export const labelsRowClass =
  "[&>th]:bg-bg-subtle [&>th]:text-fg-muted [&>th]:text-small-strong [&>th]:text-left [&>th]:px-2 [&>th]:h-7";

export const changesClass = "block min-w-0";
export const changeRowClass =
  "grid grid-cols-[1fr_auto_auto] items-center gap-3 border-0 border-t border-border-default px-3 py-2 text-mono";
export const changeVersionClass = "text-mono-small text-fg-muted";

export const messageClass =
  "flex min-h-10 items-center gap-3 px-3 py-2 text-body text-fg-muted";
export const stateBoxClass =
  "rounded-panel border border-solid border-border-default bg-bg-surface";
