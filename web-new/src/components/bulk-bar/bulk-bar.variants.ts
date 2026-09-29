// Self-painted surface, brand top edge (G-11, G-15). The sticky region supplies position, z and safe padding.
export const bulkBarBase =
  "flex items-center gap-3 border border-solid border-border-default border-t-2 border-t-brand bg-bg-surface px-3 text-fg-default forced-colors:shadow-none";

export const bulkBarHeader = "min-h-row rounded-t-panel";

export const bulkBarBottom =
  "bottom-2! mx-2 mt-auto mb-2 min-h-14 flex-wrap rounded-panel pt-2 pb-safe-2 shadow-menu forced-colors:border-t-2 animate-in fade-in-0 slide-in-from-bottom-2 duration-base ease-out motion-reduce:slide-in-from-bottom-0";

export const bulkBarCount =
  "whitespace-nowrap text-fg-default text-body-strong [&&]:[font-variant-numeric:tabular-nums]";

export const bulkBarLink =
  "focus-ring m-0 cursor-pointer border-0 bg-transparent p-0 text-left text-brand underline underline-offset-2 text-body hover:text-brand-hover";

export const bulkBarLine =
  "order-3 shrink-0 grow basis-full text-body text-fg-muted";
