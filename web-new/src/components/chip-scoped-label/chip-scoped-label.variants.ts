import { cva, type VariantProps } from "class-variance-authority";

// Neutral tokens only (CHP-01). 6px side padding is 1.5 spacing steps; the specimen draws 6px in
// both densities (see the handoff notes).
export const CHIP_PAD = "px-[calc(var(--spacing)*1.5)]";

export const chipVariants = cva(
  [
    "inline-flex items-center h-5 rounded-control whitespace-nowrap",
    "forced-colors:border-[ButtonBorder]",
  ],
  {
    variants: {
      variant: {
        chip: `gap-1 ${CHIP_PAD} border border-border-default bg-bg-surface text-fg-muted`,
        inherited: `gap-1 ${CHIP_PAD} border border-border-default bg-bg-surface text-fg-muted`,
        scoped:
          "relative items-stretch overflow-hidden border border-border-default bg-bg-surface",
      },
      mono: { true: "text-mono-small", false: "text-small" },
    },
    defaultVariants: { variant: "chip", mono: false },
  },
);
export type ChipVariants = VariantProps<typeof chipVariants>;

export const scopedKey = `inline-flex items-center ${CHIP_PAD} border-r border-border-default bg-bg-subtle text-fg-default`;
export const scopedValue = `inline-flex items-center ${CHIP_PAD} bg-bg-surface text-fg-muted`;

// Overflow trigger, count-badge shaped (24px target, 44px coarse).
export const overflowTrigger = [
  "appearance-none border-0 items-center justify-center min-target pointer-coarse:min-target-touch px-[calc(var(--spacing)*1.5)]",
  "rounded-pill bg-bg-subtle text-fg-muted cursor-pointer select-none",
  // Longhands: the `font` shorthand would reset tabular-nums.
  "[font-family:var(--font-sans)] [font-size:12px] [font-weight:500] [line-height:16px] tabular-nums",
  "hover:bg-bg-inset hover:text-fg-default focus-ring",
  "forced-colors:outline forced-colors:outline-1 forced-colors:outline-[ButtonBorder]",
].join(" ");

// CSS tiers (CHP-03): 4 comfortable, 3 compact, 2 under 720, 1 under 360, on `vp` or `x-table`.
// A chip at index i hides in every tier whose limit is at or below i; the narrowest tier wins.
export const HIDE_BY_INDEX: Record<number, string> = {
  1: "@max-cq-xs/vp:hidden @max-cq-xs/x-table:hidden",
  2: "@max-cq-md/vp:hidden @max-cq-md/x-table:hidden",
  3: "compact:hidden @max-cq-md/vp:hidden @max-cq-md/x-table:hidden",
};
export const HIDE_FROM_4 = "hidden";

// The trigger of the tier whose limit it is; every other trigger is display none. `!` keeps a narrower
// tier's hide above a wider tier's show whatever the stylesheet order.
export const TRIGGER_BY_LIMIT: Record<number, string> = {
  4: "inline-flex compact:hidden @max-cq-md/vp:hidden @max-cq-md/x-table:hidden",
  3: "hidden compact:inline-flex @max-cq-md/vp:hidden! @max-cq-md/x-table:hidden!",
  2: "hidden @max-cq-md/vp:inline-flex @max-cq-md/x-table:inline-flex @max-cq-xs/vp:hidden! @max-cq-xs/x-table:hidden!",
  1: "hidden @max-cq-xs/vp:inline-flex @max-cq-xs/x-table:inline-flex",
};
