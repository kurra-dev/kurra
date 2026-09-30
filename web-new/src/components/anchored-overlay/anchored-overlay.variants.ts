import { cva } from "class-variance-authority";

// Whole literals so Tailwind sees them (CC-30). The layer class comes from useOverlayLayer, never from here.
const motion =
  "data-[state=open]:animate-in data-[state=open]:fade-in-0 data-[state=open]:duration-base data-[state=open]:ease-out data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=closed]:duration-fast motion-reduce:data-[state=open]:animate-none motion-reduce:data-[state=closed]:animate-none";

/** Motion only: the Tooltip owner has its own skin and takes placement and motion from here. */
export const surfaceMotion = `${motion} data-[side=bottom]:slide-in-from-top-1 data-[side=top]:slide-in-from-bottom-1`;

export const surfaceVariants = cva(
  "pointer-events-auto flex flex-col overflow-hidden border border-border-default bg-bg-raised text-small text-fg-default shadow-menu outline-none forced-colors:border-[CanvasText] contrast-more:border-border-strong",
  {
    variants: {
      variant: {
        list: "rounded-panel p-1",
        content: "rounded-dialog",
      },
      presentation: {
        popper: `max-w-(--x-anchored-overlay-max-w) max-h-(--x-anchored-overlay-max-h) ${surfaceMotion}`,
        sheet:
          "absolute inset-x-0 bottom-(--x-anchored-overlay-vv-inset) w-full [@media(max-height:499px)]:max-h-dvh rounded-b-none rounded-t-sheet border-x-0 border-b-0 data-[state=open]:animate-in data-[state=open]:slide-in-from-bottom data-[state=open]:duration-slow data-[state=open]:ease-out data-[state=closed]:animate-out data-[state=closed]:slide-out-to-bottom data-[state=closed]:duration-fast motion-reduce:data-[state=open]:animate-none motion-reduce:data-[state=closed]:animate-none",
      },
      matchWidth: {
        true: "min-w-(--x-anchored-overlay-min-w)",
        false: "",
      },
    },
    compoundVariants: [
      {
        presentation: "sheet",
        variant: "list",
        class: "max-h-(--sheet-max-h) p-2 pb-safe-2",
      },
      {
        presentation: "sheet",
        variant: "content",
        class: "max-h-[calc(100dvh-var(--space-8))] pb-safe",
      },
    ],
    defaultVariants: {
      variant: "list",
      presentation: "popper",
      matchWidth: false,
    },
  },
);

export const bodyClass = "min-h-0 flex-1 overflow-y-auto overscroll-contain";
export const headerClass = "shrink-0";
export const footerClass = "shrink-0";
export const sheetHeaderClass = "px-4 pt-4 pb-2";
export const sheetFooterClass =
  "flex justify-end gap-2 border-t border-border-default pt-2";
export const titleClass = "m-0 text-sub text-fg-default";
