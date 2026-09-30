// Layout keys to the nearest `vp`, the dialog body (contract 11).
export const stepClass = "flex min-h-0 min-w-0 flex-1 flex-col";

export const fieldClass = "grid min-w-0 grid-cols-[minmax(0,1fr)] gap-1";
export const fieldLabelClass = "text-body-strong text-fg-default";
export const rowClass = "flex flex-wrap items-center gap-2";
export const valueClass =
  "flex min-h-control min-w-0 flex-[1_1_220px] items-center overflow-hidden whitespace-nowrap rounded-control border border-solid border-border-default bg-bg-inset px-pad text-mono text-fg-default [font-variant-ligatures:none]";
export const prefixClass = "text-fg-muted";
export const inputClass =
  "m-0 min-w-0 flex-1 border-0 bg-transparent p-0 text-mono text-fg-default outline-none [font-variant-ligatures:none] placeholder:text-fg-default placeholder:opacity-100";
export const buttonsClass =
  "flex gap-2 @max-cq-sm/vp:w-full @max-cq-sm/vp:justify-end";
// Reveal and Copy lose their text under 480 and keep a tooltip and an accessible name.
export const iconOnlyClass =
  "@max-cq-sm/vp:min-w-0 @max-cq-sm/vp:size-control @max-cq-sm/vp:px-0 @max-cq-sm/vp:[&>[data-slot=button-label]]:hidden";
export const helpClass = "m-0 text-small text-fg-muted";
export const metaClass = "flex min-w-0 flex-wrap items-center gap-2";
export const snippetsClass = "grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3";
export const snippetPaneClass =
  "mt-3 grid min-w-0 grid-cols-[minmax(0,1fr)] gap-2";
export const snippetNoteClass = "m-0 text-small text-fg-muted";
export const codeClass = "[&_[data-slot=code-block-body]]:max-h-40";
export const reasonClass =
  "me-auto flex items-center gap-pill-header text-small text-fg-muted @max-cq-sm/vp:me-0";
// No preflight: a button keeps its UA border on three sides, and the active tab colours all four.
export const tabResetClass = "border-x-0 border-t-0 border-solid";
// The strip scrolls inside itself under 480 (contract 11) and sits on the dialog surface.
export const tabStripClass = "overflow-x-auto overflow-y-hidden bg-transparent";
