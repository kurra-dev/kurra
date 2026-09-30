import { cva, type VariantProps } from "class-variance-authority";

// Behavior only: no visual difference between the variants (contract 5.1).
export const comboboxVariants = cva("", {
  variants: { variant: { static: "", remote: "" } },
  defaultVariants: { variant: "static" },
});
export type ComboboxVariants = VariantProps<typeof comboboxVariants>;

// R-39: the ring is drawn on the field because :focus-visible sits on the inner input.
export const fieldClass = [
  "relative flex w-full max-w-[320px] @max-cq-sm/vp:max-w-none min-h-control items-stretch rounded-control border border-border-control bg-bg-surface text-fg-default text-input",
  "transition-colors duration-fast ease-std",
  "hover:border-fg-muted",
  "has-[input:focus-visible]:border-brand focus-ring-within has-[input:focus-visible]:outline-offset-1!",
  "has-[[aria-invalid=true]]:border-verdict-block has-[[aria-invalid=true]]:hover:border-verdict-block",
  "data-[disabled]:cursor-not-allowed data-[disabled]:border-dashed data-[disabled]:bg-bg-disabled data-[disabled]:text-fg-disabled data-[disabled]:hover:border-border-control",
].join(" ");

export const inputClass =
  "min-w-0 flex-1 rounded-control border-0 bg-transparent py-0 px-pad pe-[calc(var(--space-12)+var(--space-2))] text-inherit text-input outline-none placeholder:text-fg-subtle disabled:cursor-not-allowed data-[unavailable]:cursor-not-allowed";

// Reserved slots: the field never changes size (G-83).
export const endsClass =
  "pointer-events-none absolute inset-y-0 end-2 flex items-center gap-1 text-fg-muted";
export const endsInteractiveClass = "pointer-events-auto";

export const clearClass =
  "pointer-events-auto grid size-6 min-target pointer-coarse:min-target-touch shrink-0 cursor-pointer place-items-center rounded-control border-0 bg-transparent p-0 text-fg-muted hover:bg-bg-subtle hover:text-fg-default focus-ring";

export const chevronClass =
  "inline-grid transition-[rotate] duration-fast motion-reduce:transition-none in-data-[state=open]:rotate-180";

// The list skin: same tokens as the anchored-overlay surface, which supplies the box.
export const listClass =
  "min-h-0 shrink overflow-y-auto overscroll-contain text-body text-fg-default max-h-[calc(var(--control-h)*8)] pointer-coarse:max-h-[calc(var(--control-h)*6)]";

// The static list panel (specimen and states): the surface skin without the overlay.
export const panelClass =
  "w-full min-w-60 max-w-popover @max-cq-sm/vp:min-w-0 @max-cq-sm/vp:max-w-none rounded-panel border border-border-default bg-bg-raised p-1 text-body text-fg-default shadow-menu forced-colors:border-[CanvasText]";

export const itemClass = [
  "relative flex min-h-control min-w-0 cursor-pointer select-none items-center gap-2 rounded-control px-3",
  "data-[highlighted]:bg-bg-subtle data-[highlighted]:before:absolute data-[highlighted]:before:inset-y-[calc(var(--space-1)+2px)] data-[highlighted]:before:start-0 data-[highlighted]:before:w-[2px] data-[highlighted]:before:rounded-pill data-[highlighted]:before:bg-brand data-[highlighted]:before:content-['']",
  "data-[selected]:text-body-strong",
  "aria-disabled:cursor-not-allowed aria-disabled:text-fg-disabled",
  "forced-colors:data-[highlighted]:outline-solid forced-colors:data-[highlighted]:outline-2 forced-colors:data-[highlighted]:-outline-offset-2",
].join(" ");

export const itemTextClass = "min-w-0 flex-1 truncate";
export const monoClass = "font-mono";
export const secondaryClass = "shrink-0 text-small text-fg-muted";
export const markClass =
  "rounded-[2px] bg-match-bg font-semibold text-fg-default";

export const groupClass =
  "[&_[cmdk-group-heading]]:px-3 [&_[cmdk-group-heading]]:pt-2 [&_[cmdk-group-heading]]:pb-1 [&_[cmdk-group-heading]]:text-overline [&_[cmdk-group-heading]]:uppercase [&_[cmdk-group-heading]]:text-fg-subtle [&_[cmdk-group-heading]]:[letter-spacing:0.06em]";
export const headingClass =
  "px-3 pb-1 pt-2 text-overline uppercase text-fg-subtle [letter-spacing:0.06em]";

export const statusRowClass =
  "flex min-h-control items-center gap-2 px-3 text-small text-fg-muted";
export const errorRowClass =
  "flex min-h-control items-center gap-2 px-3 text-small text-verdict-block";
export const retryClass =
  "inline-flex min-h-6 cursor-pointer items-center rounded-control border border-transparent bg-transparent px-pad text-body-medium text-fg-muted hover:bg-bg-subtle hover:text-fg-default focus-ring";

// Width equals the field, at least 240px, at most the popover width (contract 5.2).
export const contentClass =
  "min-w-[min(max(var(--x-anchored-overlay-min-w,0px),240px),var(--popover-max))] max-w-popover";
