import { cva } from "class-variance-authority";

export const rootClass = "@container/x-log-viewer w-full min-w-0";

export const toolbarClass =
  "flex flex-wrap items-center gap-2 rounded-t-panel border border-b-0 border-solid border-border-default bg-bg-surface p-2";

export const searchClass = "min-w-0 max-w-[240px] flex-[1_1_140px]";
export const countClass = "text-small-tabular text-fg-muted";

export const frameClass = "relative";

// Dark in both themes (LOG-01): only `--log-*` tokens. Height is a CSS hook (`--log-viewer-h`, min `--log-viewer-min-h`).
export const viewportClass =
  "focus-ring-inset focus-visible:outline-log-accent relative h-[var(--log-viewer-h,360px)] min-h-[var(--log-viewer-min-h,200px)] max-h-[70dvh] [[data-short]_&]:max-h-[60dvh] overflow-auto border border-solid border-border-default bg-log-bg text-log-fg text-mono [overflow-anchor:none]";

export const innerClass = "relative min-w-full";

export const rowVariants = cva(
  "relative grid min-h-5 min-w-full grid-cols-[var(--log-ts-w)_4ch_1fr] gap-x-3 px-3 hover:bg-log-line-hover @max-[480px]/x-log-viewer:grid-cols-[8ch_4ch_1fr] data-[selected]:bg-log-line-sel data-[selected]:shadow-[inset_2px_0_0_var(--log-accent)] forced-colors:data-[selected]:-outline-offset-2 forced-colors:data-[selected]:outline forced-colors:data-[selected]:outline-2 forced-colors:data-[selected]:outline-[Highlight]",
  {
    variants: {
      wrap: {
        true: "whitespace-pre-wrap break-words",
        false: "w-max whitespace-pre",
      },
    },
    defaultVariants: { wrap: false },
  },
);

export const dayClass =
  "min-h-5 select-none border-0 border-b border-solid border-border-strong px-3 text-[12px] text-log-ts";

export const tsClass = "select-none text-[12px] text-log-ts";
export const msFullClass = "@max-[480px]/x-log-viewer:hidden";

export const levelVariants = cva("font-medium", {
  variants: {
    tone: {
      neutral: "text-log-ts",
      info: "text-log-info",
      success: "text-log-ok",
      warning: "text-log-warn",
      error: "text-log-err",
    },
  },
});

export const markClass = "rounded-[2px] bg-log-match-bg px-px text-log-fg";
export const currentClass = "outline outline-1 outline-log-accent";
export const maskedClass = "text-log-ts";

export const chipWrapClass =
  "pointer-events-none absolute inset-x-0 bottom-2 flex justify-end pr-3";
export const chipClass =
  "pointer-events-auto h-control gap-1 rounded-control [&>[data-slot=button-label]]:inline-flex [&>[data-slot=button-label]]:items-center [&>[data-slot=button-label]]:gap-1 border-log-accent bg-log-line-sel px-3 text-log-fg text-small-strong not-aria-disabled:not-disabled:hover:bg-log-line-sel focus-visible:outline-log-accent";

// Under 480: Follow, Wrap and Download move into the overflow menu.
export const narrowHiddenClass = "@max-[480px]/x-log-viewer:hidden";
export const overflowClass = "hidden @max-[480px]/x-log-viewer:inline-flex";

export const loadingClass = "grid content-start gap-2 px-3 py-2";
export const emptyClass = "grid place-items-center text-log-ts";

export const statusClass =
  "flex justify-between gap-2 rounded-b-panel border border-t-0 border-solid border-border-default bg-bg-surface px-3 py-1 text-small text-fg-muted";
export const lineCountClass = "font-mono tabular-nums";
