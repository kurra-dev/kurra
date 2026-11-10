import { cva, type VariantProps } from "class-variance-authority";

// Behavior only: no visual difference between the variants (contract 5.1).
export const multiSelectVariants = cva("w-full min-w-0", {
  variants: { variant: { form: "", filter: "" } },
  defaultVariants: { variant: "form" },
});

// The container only decides how many chips fit, so a summary (no chips) has none: size containment in a toolbar
// filter left Chrome painting an empty box after client-side navigation, until a resize.
export const chipsContainerClass = "@container/x-multi-select";
export type MultiSelectVariants = VariantProps<typeof multiSelectVariants>;

// The box: ring on the box while the trigger has keyboard focus (R-39). Chips are 24px (tag), so the row grows
// only past the visible limit; a coarse row keeps its height with 44px chips.
export const innerClass = [
  "relative flex min-h-control w-full min-w-0 flex-wrap items-center gap-2 rounded-control border border-border-control bg-bg-surface ps-2 pe-8 [padding-block:3px]",
  "pointer-coarse:py-0 pointer-coarse:min-h-[calc(var(--control-h)+2px)]",
  "transition-colors duration-fast ease-std",
  "surface-subtle:border-border-strong-subtle surface-inset:border-border-strong-subtle",
  "hover:border-fg-muted has-[[role=combobox]:focus-visible]:border-brand focus-ring-within",
  "data-[invalid]:border-verdict-block data-[invalid]:hover:border-verdict-block",
  "data-[disabled]:cursor-not-allowed data-[disabled]:border-dashed data-[disabled]:border-border-disabled data-[disabled]:bg-bg-disabled data-[disabled]:text-fg-disabled data-[disabled]:hover:border-border-disabled",
].join(" ");

// display="summary": one flat line at the control height, whatever is selected.
export const summaryInnerClass =
  "h-control flex-nowrap overflow-hidden [padding-block:0] pointer-coarse:h-[calc(var(--control-h)+2px)]";
export const summaryTriggerClass = "min-w-0 overflow-hidden";

// Covers the box so a press between chips opens the popup; chips sit above it.
export const triggerClass = [
  "absolute inset-0 flex items-center rounded-control border-0 bg-transparent p-0 ps-3 pe-8 text-start text-body text-fg-subtle outline-none cursor-pointer",
  "disabled:cursor-not-allowed aria-disabled:cursor-not-allowed data-[disabled]:text-fg-disabled",
].join(" ");

// The specimen chip (contract 5.3): surface fill, default edge, muted text, 22px. The remove target stays 24px and
// overlaps the chip by 2px each side so the chip box matches.
export const chipClass =
  "relative h-[22px] border border-border-default bg-bg-surface text-fg-muted [&_[data-slot=tag-remove]]:[margin-inline:-2px]";
export const chipsClass = "contents";

export const overflowClass =
  "relative inline-flex h-[var(--target-min)] cursor-pointer items-center rounded-control border-0 bg-transparent pad-chip text-small text-fg-muted hover:bg-bg-subtle hover:text-fg-default focus-ring pointer-coarse:h-[var(--target-touch)] disabled:cursor-not-allowed aria-disabled:cursor-not-allowed";

export const chevronClass =
  "pointer-events-none absolute end-[calc(var(--space-2)+2px)] top-1/2 -mt-2 inline-flex text-fg-muted transition-[rotate] duration-fast motion-reduce:transition-none in-data-[state=open]:rotate-180";

// Width equals the box, at least 240px, at most the popover width (contract 5.2).
export const contentClass =
  "min-w-[min(max(var(--x-anchored-overlay-min-w,0px),240px),var(--popover-max))] max-w-popover";

export const searchWrapClass = "shrink-0 px-1 pt-1 [padding-bottom:6px]";
export const searchClass =
  "h-control w-full min-w-0 rounded-control border border-border-control bg-bg-surface px-pad text-input text-fg-default outline-none placeholder:text-fg-subtle focus-ring [--focus-offset:1px] focus-visible:border-brand hover:border-fg-muted";

export const listClass =
  "min-h-0 shrink overflow-y-auto overscroll-contain text-body text-fg-default max-h-[calc(var(--control-h)*8)]";
export const sheetListClass = "max-h-[calc(var(--control-h)*6)]";

export const optionClass = [
  "relative flex min-h-control min-w-0 cursor-pointer select-none items-center gap-2 rounded-control px-3",
  "data-[highlighted]:bg-bg-subtle data-[highlighted]:before:absolute data-[highlighted]:before:inset-y-[calc(var(--space-1)+2px)] data-[highlighted]:before:start-0 data-[highlighted]:before:w-[2px] data-[highlighted]:before:rounded-pill data-[highlighted]:before:bg-brand data-[highlighted]:before:content-['']",
  "aria-disabled:cursor-not-allowed aria-disabled:text-fg-disabled",
  "forced-colors:data-[highlighted]:outline-solid forced-colors:data-[highlighted]:outline-2 forced-colors:data-[highlighted]:-outline-offset-2",
].join(" ");
export const optionTextClass = "min-w-0 flex-1 truncate";
export const monoClass = "font-mono";

export const groupLabelClass =
  "px-3 pb-1 pt-2 text-overline uppercase text-fg-subtle [letter-spacing:0.06em]";

export const statusRowClass =
  "flex min-h-control items-center gap-2 px-3 text-small text-fg-muted";
export const errorRowClass =
  "flex min-h-control items-center gap-2 px-3 text-small text-verdict-block";

export const footerClass =
  "mt-1 items-center justify-between border-t border-border-default px-3 pb-1 pt-2 text-small text-fg-muted";
