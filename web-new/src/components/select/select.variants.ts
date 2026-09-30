import { cva, type VariantProps } from "class-variance-authority";

// Trigger box, shared by the fine button and the coarse native select. The ring offset is 1px (spec 6).
const trigger = [
  "relative inline-flex items-center h-control w-full min-w-44 max-w-form rounded-control border border-border-control bg-bg-surface",
  "px-pad pe-8 text-input text-fg-default text-start cursor-pointer appearance-none [--focus-offset:1px]",
  "focus-ring focus-visible:border-brand",
  "enabled:not-aria-disabled:not-aria-invalid:hover:border-fg-muted",
  "data-[placeholder]:text-fg-subtle",
  "aria-invalid:border-verdict-block aria-invalid:data-[placeholder]:text-fg-default",
  "disabled:bg-bg-disabled disabled:border-dashed disabled:border-border-disabled disabled:text-fg-disabled disabled:cursor-not-allowed",
  "aria-disabled:bg-bg-disabled aria-disabled:border-dashed aria-disabled:border-border-disabled aria-disabled:text-fg-disabled aria-disabled:cursor-not-allowed",
  "transition-colors duration-fast",
].join(" ");

export const selectVariants = cva(trigger, {
  variants: {
    variant: { form: "", toolbar: "gap-2" },
  },
  defaultVariants: { variant: "form" },
});
export type SelectVariants = VariantProps<typeof selectVariants>;

export const selectPrefixVariants = cva("shrink-0", {
  variants: {
    unavailable: { true: "text-fg-disabled", false: "text-fg-muted" },
  },
  defaultVariants: { unavailable: false },
});

export const selectIconClass =
  "pointer-events-none absolute end-[calc(var(--space-2)+2px)] top-1/2 -mt-2 inline-flex text-fg-muted";

export const selectContentClass = [
  "z-menu bg-bg-raised border border-border-default rounded-panel shadow-menu p-1 max-h-80 min-w-44 w-[var(--radix-select-trigger-width)]",
  "text-body text-fg-default overflow-hidden",
  "transition-[opacity,translate] duration-base ease-out motion-reduce:transition-none",
  "starting:opacity-0 data-[side=bottom]:starting:translate-y-1 data-[side=top]:starting:-translate-y-1",
  "forced-colors:border-[CanvasText]",
].join(" ");

export const selectItemClass = [
  "flex items-center justify-between gap-2 min-h-control px-3 rounded-control cursor-pointer select-none outline-none",
  "data-[highlighted]:bg-bg-subtle data-[state=checked]:text-body-strong",
  "data-[disabled]:text-fg-disabled data-[disabled]:cursor-not-allowed",
  "forced-colors:data-[highlighted]:outline forced-colors:data-[highlighted]:outline-2 forced-colors:data-[highlighted]:-outline-offset-2",
].join(" ");

// A hidden bold copy of the text reserves the semibold width so selecting never reflows (G-83).
export const selectItemTextClass =
  "min-w-0 flex-1 truncate after:block after:h-0 after:overflow-hidden after:invisible after:text-body-strong after:content-[attr(data-text)]";

export const selectGroupLabelClass =
  "flex min-h-6 items-center px-3 text-small text-fg-subtle";
