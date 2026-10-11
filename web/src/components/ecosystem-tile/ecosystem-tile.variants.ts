import { cva, type VariantProps } from "class-variance-authority";

// Root: tile and optional name. The height is reserved per size in every state (G-83).
export const ecosystemTileVariants = cva("inline-flex items-center gap-2", {
  variants: {
    variant: { glyph: "shrink-0", named: "min-w-0" },
    size: { sm: "min-h-5", md: "min-h-6", lg: "min-h-8" },
  },
  defaultVariants: { variant: "named", size: "md" },
});

export type EcosystemTileVariants = VariantProps<typeof ecosystemTileVariants>;

const markBase =
  "inline-grid shrink-0 place-items-center rounded-control transition-colors duration-fast motion-reduce:transition-none";

export const markVariants = cva(markBase, {
  variants: {
    size: { sm: "size-5", md: "size-6", lg: "size-8" },
    tone: {
      default:
        "bg-bg-subtle text-fg-muted in-data-[selected]:bg-brand-tint in-data-[selected]:text-brand",
      disabled: "bg-bg-disabled text-fg-disabled",
    },
  },
  defaultVariants: { size: "md", tone: "default" },
});

/** Glyph edge in px per tile size (ECO-03). */
export const GLYPH_PX = { sm: 12, md: 16, lg: 20 } as const;
export const TILE_PX = { sm: 20, md: 24, lg: 32 } as const;
