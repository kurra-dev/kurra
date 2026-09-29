import { cva, type VariantProps } from "class-variance-authority";

// Whole literals so Tailwind sees them (CC-30). Layer, motion and skin come from anchored-overlay.
// The gap under the trigger is --space-2 comfortable, --space-1 compact: the overlay offset is 4px, comfortable adds 4px (POP part 5.2).
// Under 480 (vp) the surface takes the whole available width (POP-04).
export const popoverContentVariants = cva(
  "relative min-w-(--popover-min) max-w-popover max-h-[min(60dvh,var(--x-anchored-overlay-max-h,60dvh))] p-4 compact:p-3 text-body data-[side=bottom]:mt-1 data-[side=top]:mb-1 data-[side=right]:ms-1 data-[side=left]:me-1 compact:data-[side=bottom]:mt-0 compact:data-[side=top]:mb-0 compact:data-[side=right]:ms-0 compact:data-[side=left]:me-0 @max-cq-sm/vp:w-[var(--radix-popover-content-available-width,auto)] @max-cq-sm/vp:max-w-none",
  {
    variants: { variant: { content: "", form: "" } },
    defaultVariants: { variant: "content" },
  },
);
export type PopoverContentVariants = VariantProps<
  typeof popoverContentVariants
>;

export const titleClass = "m-0 mb-2 text-body-strong";
export const titleWithCloseClass = "pe-8";
export const descriptionClass = "m-0 mb-2 text-fg-muted";
export const bodyClass =
  "min-h-0 min-w-0 flex-1 focus-ring-inset overflow-y-auto overflow-x-hidden overscroll-contain wrap-anywhere";
export const footerClass = "mt-3 shrink-0 text-small";
export const closeClass = "absolute end-2 top-2";
export const loadingClass = "grid w-full gap-2";
export const errorClass = "flex items-start gap-2 text-body";
export const errorGlyphClass =
  "flex h-5 shrink-0 items-center text-verdict-block";
