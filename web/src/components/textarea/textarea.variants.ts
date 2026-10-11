import { cva } from "class-variance-authority";

// Height in rows: `1lh` follows the type style (14/20, 16/24 on coarse). Under 640px of viewport height the
// row cap lowers to 6 (E-08, the one sanctioned height media query; `dvh` cannot express a row count).
export const textareaVariants = cva(
  [
    "block w-full min-w-60 max-w-form resize-y rounded-control border border-border-strong bg-bg-surface px-pad py-2",
    "text-input text-fg-default placeholder:text-fg-subtle [field-sizing:content]",
    "min-h-[calc(var(--x-textarea-min-rows)*1lh+2*var(--space-2)+4px)]",
    "max-h-[calc(min(var(--x-textarea-max-rows),var(--x-textarea-cap,999))*1lh+2*var(--space-2)+2px)]",
    "[@media(max-height:639px)]:[--x-textarea-cap:6]",
    "transition-colors duration-fast ease-std [&:read-write]:hover:border-fg-muted",
    "focus-visible:border-brand focus-visible:outline-solid focus-visible:outline-(length:--focus-w) focus-visible:outline-brand focus-visible:outline-offset-1",
    "read-only:cursor-default read-only:border-border-default read-only:bg-bg-subtle",
    "data-[unavailable]:border-dashed data-[unavailable]:border-border-disabled data-[unavailable]:bg-bg-disabled data-[unavailable]:text-fg-disabled",
    "disabled:cursor-not-allowed disabled:border-dashed disabled:border-border-disabled disabled:bg-bg-disabled disabled:text-fg-disabled disabled:placeholder:text-fg-disabled",
    "aria-[invalid=true]:border-verdict-block",
  ],
  { variants: {}, defaultVariants: {} },
);

export const counterVariants = cva(
  "m-0 inline-flex items-center gap-1 justify-self-end text-small [&&]:[font-variant-numeric:tabular-nums]",
  {
    variants: {
      state: {
        ok: "text-fg-muted",
        warn: "text-verdict-quarantine",
        over: "text-verdict-block",
      },
    },
    defaultVariants: { state: "ok" },
  },
);
