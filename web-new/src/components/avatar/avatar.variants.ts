import { cva, type VariantProps } from "class-variance-authority";

// Shape and glyph carry the kind, never a hue (AVT-01, AVT-05).
export const avatarVariants = cva(
  "inline-grid shrink-0 place-items-center overflow-hidden border border-border-default bg-bg-subtle text-fg-muted",
  {
    variants: {
      variant: {
        human: "rounded-pill",
        machine: "rounded-control",
        removed: "rounded-pill",
      },
      size: {
        xs: "size-4 [font:600_8px/1_var(--font-sans)]",
        sm: "size-5 [font:600_10px/1_var(--font-sans)]",
        md: "size-6 [font:600_11px/1_var(--font-sans)]",
        lg: "size-8 [font:600_13px/1_var(--font-sans)]",
      },
    },
    compoundVariants: [{ variant: "machine", size: "xs", class: "rounded-sm" }],
    defaultVariants: { variant: "human", size: "sm" },
  },
);
export type AvatarVariants = VariantProps<typeof avatarVariants>;
export type AvatarSize = NonNullable<AvatarVariants["size"]>;

export const GLYPH_CLASS: Record<AvatarSize, string> = {
  xs: "size-2.5",
  sm: "size-3",
  md: "size-3.5",
  lg: "size-4",
};

export const skeletonShape: Record<AvatarSize, string> = {
  xs: "size-4",
  sm: "size-5",
  md: "size-6",
  lg: "size-8",
};

// Stack: 2px surface ring, overlap -6 (20px) or -8 (32px).
export const stackItem = "shadow-[0_0_0_2px_var(--bg-surface)]";
export const OVERLAP: Record<"sm" | "lg", string> = {
  sm: "[&>*+*]:[margin-inline-start:-6px]",
  lg: "[&>*+*]:[margin-inline-start:-8px]",
};

// CSS tiers (AVT-04): 3 avatars, 2 under 360, on `vp` or `x-table`.
export const HIDE_THIRD = "@max-cq-xs/vp:hidden @max-cq-xs/x-table:hidden";
export const OVERFLOW_BY_LIMIT: Record<3 | 2, string> = {
  3: "inline-grid @max-cq-xs/vp:hidden @max-cq-xs/x-table:hidden",
  2: "hidden @max-cq-xs/vp:inline-grid @max-cq-xs/x-table:inline-grid",
};

// Account button: a 44px target around the 32px visual (specimen).
export const avatarButtonClasses =
  "inline-grid min-target-touch shrink-0 cursor-pointer place-items-center rounded-control border-0 bg-transparent p-0 hover:bg-bg-inset focus-ring aria-disabled:cursor-default";
