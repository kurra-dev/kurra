// Shiki's CSS-variable theme resolves to these names; mapped once onto the --syn-* tokens (G-09).
export const rootClass =
  "@container/x-code-block block w-full min-w-0 " +
  "[--syn-foreground:var(--syn-default)] [--syn-background:transparent] " +
  "[--syn-token-keyword:var(--syn-keyword)] [--syn-token-string:var(--syn-string)] " +
  "[--syn-token-string-expression:var(--syn-string)] [--syn-token-constant:var(--syn-number)] " +
  "[--syn-token-parameter:var(--syn-default)] [--syn-token-function:var(--syn-func)] " +
  "[--syn-token-comment:var(--syn-comment)] [--syn-token-punctuation:var(--syn-default)] " +
  "[--syn-token-link:var(--syn-func)]";

export const inlineClass =
  "rounded-sm bg-bg-subtle px-1 [padding-block:2px] text-mono-small text-fg-default";

export const boxClass =
  "relative flex w-full min-w-0 flex-col rounded-control border border-solid border-border-default bg-bg-inset forced-colors:border-[CanvasText]";

export const headerClass =
  "order-first flex items-center justify-between gap-2 border-0 border-b border-solid border-border-default py-1 pe-1 ps-3 text-mono-small text-fg-muted";
export const labelClass = "min-w-0 truncate";
export const actionsClass = "flex shrink-0 items-center gap-2";

const ghost =
  "min-w-0 gap-1 border-0 px-2 text-small-strong font-sans data-[state=on]:bg-bg-subtle data-[state=on]:text-fg-default";
export const wrapButtonClass = `${ghost} bg-transparent text-fg-muted hover:bg-bg-subtle hover:text-fg-default @max-cq-sm/x-code-block:hidden`;
export const copyButtonClass =
  "min-w-0 gap-1 border-0 px-2 text-small-strong data-[state=idle]:text-fg-muted";
export const moreButtonClass =
  "hidden size-control min-w-0 border-0 px-0 @max-cq-sm/x-code-block:inline-flex";

export const bodyClass =
  "max-h-[320px] overflow-auto px-4 py-3 compact:px-3 compact:py-2 text-mono text-syn-default focus-ring-inset forced-colors:text-[CanvasText] [tab-size:2] [counter-reset:cdb-line]";
export const wrapClass = "whitespace-pre-wrap [overflow-wrap:anywhere]";
export const noWrapClass = "whitespace-pre";
export const preClass = "m-0 block font-[inherit]";
export const codeClass = "block font-[inherit]";

export const lineClass = "block min-h-[1lh] [counter-increment:cdb-line]";
export const numberedLineClass =
  "before:me-3 before:inline-block before:w-[3ch] before:select-none before:text-right before:text-fg-subtle before:content-[counter(cdb-line)_/_'']";
export const placeholderClass =
  "text-syn-string underline decoration-dashed underline-offset-[3px]";

export const skeletonClass = "grid gap-2 px-4 py-3 compact:px-3 compact:py-2";
export const errorClass =
  "flex min-h-10 items-center gap-3 px-4 py-3 text-body text-fg-muted";

export const tabListClass =
  "mb-2 h-auto flex-wrap items-center gap-1 border-0 bg-transparent px-0 pointer-coarse:h-auto";
export const tabClass =
  "mb-0 h-control rounded-control border border-solid border-transparent px-3 [font:500_13px/20px_var(--font-mono)]! " +
  "data-[state=active]:border-border-default data-[state=active]:bg-bg-surface data-[state=active]:[font:500_13px/20px_var(--font-mono)]! data-[state=active]:text-fg-default " +
  "focus-ring";
