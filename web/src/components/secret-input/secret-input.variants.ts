import { cva } from "class-variance-authority";

// The entry edge belongs to text-input; created-once and stored own their layout.
export const secretInputVariants = cva(
  "@container/x-secret-input w-full min-w-field max-w-form",
  {
    variants: {
      variant: {
        entry: "",
        "created-once": "grid gap-2",
        stored: "flex flex-wrap items-center gap-3 min-h-control",
      },
    },
    defaultVariants: { variant: "entry" },
  },
);

export const onceValueClass =
  "focus-ring rounded-control border border-solid border-border-strong bg-bg-surface p-3 text-mono text-fg-default [overflow-wrap:anywhere] [font-variant-ligatures:none]";

// Copy sits below the box; full width, label kept, when the viewport container is 480px or narrower.
export const onceCopyClass =
  "@max-cq-sm/vp:w-full @max-cq-xs/vp:w-full @max-cq-xs/vp:px-3 @max-cq-xs/vp:[&>[data-slot=button-label]]:flex";

export const noticeClass =
  "m-0 flex items-start gap-pill-header text-small text-fg-muted [&>svg]:mt-[calc(var(--space-1)/2)] [&>svg]:shrink-0";

export const hintClass =
  "m-0 flex items-center gap-pill-header text-small text-verdict-quarantine";

// Toggle and Clear fill the box height; 24px minimum, 44px under a coarse pointer (G-21).
export const trailingButtonClass = "min-w-6 rounded-control focus-ring-inset";

export const maskClass =
  "text-mono text-fg-default tracking-[0.08em] select-none";

export const setClass =
  "inline-flex items-center gap-1 text-small text-verdict-allow";

// The revealed value reads in mono, without ligatures.
export const revealedClass = "text-mono [font-variant-ligatures:none]";

// The input keeps its own 30px height inside the 32px box (specimen .x-text-in).
export const inputBaseClass = "h-[calc(var(--control-h)-2px)] self-center";
