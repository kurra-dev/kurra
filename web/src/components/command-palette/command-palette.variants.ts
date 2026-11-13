// Panel skin shared by the live palette and the static states (the states file draws it inside a stage).
export const panelSkin =
  "relative flex min-w-0 flex-col overflow-hidden rounded-dialog border border-border-default bg-bg-raised text-body text-fg-default shadow-dialog w-full max-w-dialog-lg " +
  "@max-cq-sm/vp:max-w-none @max-cq-sm/vp:rounded-t-none @max-cq-sm/vp:border-t-0 " +
  "@max-cq-sm/vp:[[data-short]_&]:h-full @max-cq-sm/vp:[[data-short]_&]:rounded-none @max-cq-sm/vp:[[data-short]_&]:border-b-0";

// Top placement: 15dvh below the top (48px minimum), a full-width sheet under 480 (the overlay root is the `vp` container).
export const panelPlacement =
  "pointer-events-auto absolute inset-x-0 top-[max(48px,15dvh)] mx-auto w-[calc(100%-var(--space-8))] max-h-[calc(100%-2*var(--space-8))] " +
  "@max-cq-sm/vp:top-0 @max-cq-sm/vp:w-full @max-cq-sm/vp:max-h-full";

export const panelMotion =
  "transition-[opacity,translate] duration-slow ease-out starting:-translate-y-2 starting:opacity-0 " +
  "motion-reduce:transition-none motion-reduce:starting:translate-y-0 motion-reduce:starting:opacity-100";

export const inputRow =
  "flex h-12 shrink-0 items-center gap-3 border-b border-border-default px-4 text-fg-muted @max-cq-sm/vp:h-14 has-[input:focus-visible]:shadow-[inset_0_-2px_0_var(--brand)] forced-colors:has-[input:focus-visible]:border-b-[Highlight]";

export const inputClass =
  "min-w-0 flex-1 appearance-none border-0 bg-transparent p-0 text-input-lg text-fg-default outline-none placeholder:text-fg-subtle";

export const listScroller =
  "min-h-0 max-h-[60dvh] flex-1 overflow-y-auto p-2 outline-none focus-ring-inset @max-cq-sm/vp:[[data-short]_&]:max-h-none";

export const groupClass =
  "[&_[cmdk-group-heading]]:px-2 [&_[cmdk-group-heading]]:pt-2 [&_[cmdk-group-heading]]:pb-1 [&_[cmdk-group-heading]]:text-overline [&_[cmdk-group-heading]]:uppercase [&_[cmdk-group-heading]]:tracking-[0.06em] [&_[cmdk-group-heading]]:text-fg-subtle";

export const itemClass =
  "group/item flex min-h-9 min-w-0 cursor-pointer items-center gap-3 rounded-control border-l-2 border-transparent px-2 text-body text-fg-muted pointer-coarse:min-h-row " +
  "not-aria-selected:hover:bg-bg-subtle aria-selected:border-brand aria-selected:bg-brand-row " +
  "aria-disabled:cursor-not-allowed aria-disabled:text-fg-disabled " +
  "contrast-more:aria-selected:outline contrast-more:aria-selected:outline-1 contrast-more:aria-selected:outline-brand " +
  "forced-colors:aria-selected:outline forced-colors:aria-selected:outline-2 forced-colors:aria-selected:outline-[Highlight]";

export const labelClass =
  "min-w-0 flex-1 truncate text-fg-default group-aria-disabled/item:text-fg-disabled";

export const hintClass =
  "whitespace-nowrap text-small text-fg-subtle group-aria-selected/item:text-fg-muted";

export const markClass =
  "rounded-[2px] bg-match-bg text-fg-default underline underline-offset-2";

export const footerClass =
  "flex shrink-0 flex-wrap items-center gap-3 border-t border-border-default px-4 py-2 text-small text-fg-muted";

export const keyHints =
  "flex items-center gap-1 pointer-coarse:hidden @max-cq-sm/vp:hidden";

export const emptyClass = "px-4 py-6 text-center text-body text-fg-muted";
