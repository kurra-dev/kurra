import { cva, type VariantProps } from "class-variance-authority";

// The chip (`<kbd>`). Fill comes from `--x-kbd-fill` (set by a host on hover or selected, CC-14).
export const kbdVariants = cva(
  [
    "inline-flex items-center justify-center rounded-sm border cursor-default select-none whitespace-nowrap",
    "min-w-[var(--kbd-h)]",
    "transition-colors duration-fast ease-std",
    "forced-colors:border-[CanvasText] forced-colors:bg-[Canvas] forced-colors:text-[CanvasText]",
  ],
  {
    variants: {
      variant: {
        default:
          "bg-[var(--x-kbd-fill,var(--bg-subtle))] text-fg-subtle border-border-default",
        "on-brand": "bg-transparent text-on-brand border-current",
      },
      size: {
        md: "text-kbd h-kbd px-1",
        lg: "text-kbd-lg h-kbd-lg min-w-[var(--kbd-h-lg)] px-2",
      },
    },
    defaultVariants: { variant: "default", size: "md" },
  },
);

export type KbdVariants = VariantProps<typeof kbdVariants>;

/**
 * `hint` chips exist only for a fine pointer that can hover (R-34, KBD-06), and drop out in
 * narrow hosts without touching the host's label.
 * Contract 5.1 lists `not-hover:hidden` for the second condition; in Tailwind 4.3 that compiles to
 * `:not(:hover)` as well as `@media not (hover: hover)` and would hide the chip until hovered, so the
 * media query is written out.
 */
export const hintBase = "pointer-coarse:hidden [@media(hover:none)]:hidden";
export const hintHide = {
  host: "@max-[240px]/x-kbd-host:hidden",
  page: "@max-cq-sm/vp:hidden",
} as const;
