import { cva, type VariantProps } from "class-variance-authority";

// Whole literals so Tailwind sees them (CC-30). The layer class comes from useOverlayLayer, never from here.
export const dropdownMenuItemVariants = cva(
  [
    "relative flex min-w-0 cursor-pointer select-none items-center gap-2 rounded-control px-3 text-body outline-none",
    "min-h-control transition-colors duration-fast ease-std",
    "before:pointer-events-none before:absolute before:[inset-block:6px] before:left-0 before:hidden before:w-0.5 before:rounded-pill before:bg-brand",
    "data-[highlighted]:bg-bg-subtle data-[highlighted]:before:block data-[highlighted]:fc-selected active:bg-bg-inset",
    "data-disabled:text-fg-disabled data-disabled:cursor-not-allowed",
    "data-unavailable:data-[highlighted]:bg-transparent data-unavailable:data-[highlighted]:before:hidden data-unavailable:focus-ring-inset",
  ],
  {
    variants: {
      variant: {
        default: "text-fg-default",
        danger:
          "text-verdict-block data-[highlighted]:bg-verdict-block-bg data-[highlighted]:before:bg-verdict-block",
      },
      // Quiet hover and focus: the fill only, no brand bar; keyboard focus keeps the inset ring.
      highlight: {
        default: "",
        subtle:
          "data-[highlighted]:before:opacity-0 data-[highlighted]:bg-bg-subtle data-[keyboard]:focus-ring-inset **:data-[slot=dropdown-menu-item-icon]:text-fg-muted",
      },
    },
    defaultVariants: { variant: "default", highlight: "default" },
  },
);

export type DropdownMenuItemVariants = VariantProps<
  typeof dropdownMenuItemVariants
>;

export const contentClass = "w-max min-w-44 max-w-80 overflow-y-auto";
export const subContentClass =
  "pointer-events-auto flex w-max min-w-44 max-w-80 flex-col overflow-y-auto rounded-panel border border-border-default bg-bg-raised p-1 text-body text-fg-default shadow-menu outline-none forced-colors:border-[CanvasText] contrast-more:border-border-strong max-h-[60dvh] data-[state=open]:animate-in data-[state=open]:fade-in-0 data-[state=open]:duration-base data-[state=open]:ease-out data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=closed]:duration-fast motion-reduce:data-[state=open]:animate-none motion-reduce:data-[state=closed]:animate-none";

export const labelClass = "min-w-0 flex-1 truncate";
export const slotClass = "flex size-4 shrink-0 items-center justify-center";
export const groupLabelClass = "px-3 py-1 text-overline text-fg-subtle";
export const separatorClass = "my-1 h-px shrink-0 bg-border-default";
export const emptyClass = "px-3 py-2 text-body text-fg-muted";
export const searchClass =
  "mb-1 h-control w-full rounded-control border border-border-strong bg-bg-surface px-3 text-input text-fg-default placeholder:text-fg-subtle focus-ring";

export const rowTriggerClass =
  "inline-flex size-control shrink-0 cursor-pointer items-center justify-center rounded-control border border-border-strong bg-bg-surface p-0 text-fg-default transition-colors duration-fast ease-std hover:bg-bg-subtle active:bg-bg-inset focus-ring data-[state=open]:bg-bg-subtle aria-disabled:cursor-not-allowed aria-disabled:border-dashed aria-disabled:border-border-disabled aria-disabled:bg-bg-disabled aria-disabled:text-fg-disabled";

export const sheetListClass = "flex flex-col";
