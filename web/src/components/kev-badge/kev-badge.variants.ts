import { cva, type VariantProps } from "class-variance-authority";

// The one filled, inverted-ink badge: every tinted pill (severity, verdict, exploit likelihood) is an estimate or a
// verdict, and this is the catalogue's statement, so it differs in form and not only in hue. Same rounded rectangle as
// the other pills. In forced colours the base class drops the fill like theirs do, and the tokens resolve to
// CanvasText on Canvas, so it reads as a bordered pill there; the flame glyph and the words carry it everywhere.
export const kevBadgeVariants = cva(
  "inline-flex h-5 shrink-0 items-center gap-1 rounded-control border border-solid pad-chip whitespace-nowrap text-small-strong forced-colors:bg-transparent text-kev bg-kev-bg border-kev-bd",
);

export type KevBadgeVariants = VariantProps<typeof kevBadgeVariants>;
