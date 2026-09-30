import { cva, type VariantProps } from "class-variance-authority";

// Structure is the 1px border only (CRD-03). Selected swaps to a 2px border and takes 1px off the
// padding so the box never moves (G-83).
const base = [
  "flex w-full min-w-0 items-center gap-3 min-h-card p-4 text-start no-underline",
  "[[data-density=compact]_&]:p-3",
  "border border-border-default rounded-panel bg-bg-surface text-fg-default cursor-pointer",
  "transition-colors duration-fast motion-reduce:transition-none focus-ring",
  "hover:border-border-strong hover:bg-bg-row-hover active:border-border-default active:bg-bg-inset",
  "data-[selected]:border-2 data-[selected]:border-brand data-[selected]:bg-brand-tint",
  "data-[selected]:p-[calc(var(--space-4)-1px)] [[data-density=compact]_&]:data-[selected]:p-[calc(var(--space-3)-1px)]",
  "data-[selected]:hover:border-brand data-[selected]:hover:bg-brand-tint data-[selected]:active:border-brand data-[selected]:active:bg-brand-tint",
  "data-[disabled]:cursor-not-allowed data-[disabled]:border-dashed data-[disabled]:border-border-strong",
  "data-[disabled]:bg-bg-disabled data-[disabled]:text-fg-disabled",
  "data-[disabled]:hover:bg-bg-disabled data-[disabled]:active:border-border-strong data-[disabled]:active:bg-bg-disabled",
].join(" ");

export const cardVariants = cva(base, {
  variants: { variant: { link: "", choice: "" } },
  defaultVariants: { variant: "link" },
});

export type CardVariants = VariantProps<typeof cardVariants>;

// The specimen keeps the tile neutral in a selected card (contract cross-note says brand; specimen wins).
export const cardLeadingClass =
  "contents in-data-[selected]:[&_[data-slot=ecosystem-tile-mark]]:bg-bg-subtle in-data-[selected]:[&_[data-slot=ecosystem-tile-mark]]:text-fg-muted";

export const cardGroupClass = "block w-full min-w-0 @container/x-card-grid";

// Columns follow the group's own width (CRD-05); `--x-card-grid-cols` is read-only.
export const cardGridClass = [
  "grid justify-start gap-3",
  "[--x-card-grid-cols:1] @min-[480px]/x-card-grid:[--x-card-grid-cols:2]",
  "@min-[800px]/x-card-grid:[--x-card-grid-cols:3] @min-[1120px]/x-card-grid:[--x-card-grid-cols:4]",
  "grid-cols-[repeat(var(--x-card-grid-cols),minmax(0,360px))]",
  "@max-[479px]/x-card-grid:grid-cols-[minmax(0,1fr)]",
].join(" ");

export const cardTitleClass = "text-body-strong";
export const cardDescriptionClass =
  "text-small text-fg-muted in-data-[disabled]:text-fg-disabled";
