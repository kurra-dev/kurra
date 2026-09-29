import { cva, type VariantProps } from "class-variance-authority";

// The 16px box (CHK-01, CHK-05): the size and the 1px edge never change with state. Class names are
// written out in full so Tailwind can see them. Off-scale 2px values use arbitrary properties (the handoff notes).
const boxBase = [
  "relative m-0 box-border block size-4 shrink-0 appearance-none rounded-sm border p-0",
  "border-border-control bg-bg-surface text-on-brand",
  "surface-subtle:border-border-strong-subtle surface-inset:border-border-strong-subtle",
  "transition-colors duration-fast ease-std",
  "data-[state=checked]:border-brand data-[state=checked]:bg-brand",
  "data-[state=indeterminate]:border-brand data-[state=indeterminate]:bg-brand",
  "forced-colors:data-[state=checked]:border-[Highlight] forced-colors:data-[state=checked]:bg-[Highlight]",
  "forced-colors:data-[state=indeterminate]:border-[Highlight] forced-colors:data-[state=indeterminate]:bg-[Highlight]",
].join(" ");

// Status axis: precedence is resolved by twMerge inside cva (later wins), not by CSS order.
const idle = [
  "cursor-pointer focus-ring hover:border-fg-muted active:border-fg-default",
  "hover:data-[state=checked]:border-brand-hover hover:data-[state=checked]:bg-brand-hover",
  "active:data-[state=checked]:border-brand-hover active:data-[state=checked]:bg-brand-hover",
  "hover:data-[state=indeterminate]:border-brand-hover hover:data-[state=indeterminate]:bg-brand-hover",
  "active:data-[state=indeterminate]:border-brand-hover active:data-[state=indeterminate]:bg-brand-hover",
].join(" ");

const readonly = [
  "cursor-default focus-ring border-border-strong-subtle bg-bg-subtle text-bg-surface",
  "data-[state=checked]:border-fg-muted data-[state=checked]:bg-fg-muted",
  "data-[state=indeterminate]:border-fg-muted data-[state=indeterminate]:bg-fg-muted",
].join(" ");

const disabled = [
  "cursor-not-allowed border-dashed border-border-disabled bg-bg-disabled text-fg-disabled",
  "surface-subtle:border-border-disabled surface-inset:border-border-disabled",
  "data-[state=checked]:border-border-disabled data-[state=checked]:bg-bg-disabled",
  "data-[state=indeterminate]:border-border-disabled data-[state=indeterminate]:bg-bg-disabled",
  "forced-colors:data-[state=checked]:border-[GrayText] forced-colors:data-[state=checked]:bg-[Canvas]",
  "forced-colors:data-[state=indeterminate]:border-[GrayText] forced-colors:data-[state=indeterminate]:bg-[Canvas]",
].join(" ");

const invalid = [
  "border-verdict-block hover:border-verdict-block",
  "data-[state=checked]:border-verdict-block hover:data-[state=checked]:border-verdict-block",
  "data-[state=indeterminate]:border-verdict-block hover:data-[state=indeterminate]:border-verdict-block",
].join(" ");

export const checkboxVariants = cva(boxBase, {
  variants: {
    variant: {
      form: "",
      selection:
        "border-border-strong-subtle surface-subtle:border-border-strong-subtle",
    },
    status: { idle, readonly, disabled, static: "" },
    invalid: {
      true: invalid,
      false: "",
    },
  },
  compoundVariants: [
    {
      variant: "selection",
      status: "idle",
      class:
        "hover:border-border-strong-subtle active:border-border-strong-subtle",
    },
  ],
  defaultVariants: { variant: "form", status: "idle", invalid: false },
});

export type CheckboxVariants = VariantProps<typeof checkboxVariants>;

/** The wipe (CHK-06): clip-path reveal inside the box, centered by inset, never transform. */
export const markClasses = [
  "pointer-events-none absolute inset-0 grid place-items-center",
  "[clip-path:inset(0_100%_0_0)] transition-[clip-path] duration-fast ease-std",
  "data-[state=checked]:[clip-path:inset(0)] data-[state=indeterminate]:[clip-path:inset(0)]",
  "forced-colors:text-[HighlightText]",
].join(" ");

/** Selection hit area (CHK-02): 24px, 44px coarse, from a pseudo-element centered by inset. */
export const hitClasses =
  "after:absolute after:[inset:-5px] pointer-coarse:after:[inset:-15px]";

/** Form row: the label row is the hit area and the box centers on the first text line (CHK-04). */
export const rowClasses = [
  "grid min-h-target min-w-0 cursor-pointer select-none grid-cols-[16px_minmax(0,1fr)] items-start gap-x-2",
  "text-body text-fg-default [padding-block:2px]",
  "pointer-coarse:min-h-target-touch pointer-coarse:py-3",
  "data-[disabled]:cursor-not-allowed data-[disabled]:text-fg-disabled",
].join(" ");

export const revealClasses = [
  "opacity-0 group-hover/row:opacity-100 group-focus-within/row:opacity-100 focus-visible:opacity-100",
  "data-[state=checked]:opacity-100 data-[state=indeterminate]:opacity-100",
  "pointer-coarse:opacity-100 @max-cq-md/vp:opacity-100",
].join(" ");
