import { cva } from "class-variance-authority";

const root =
  "grid w-full min-w-0 content-center justify-items-center gap-2 rounded-panel border border-solid border-border-default bg-bg-surface text-center text-fg-subtle " +
  "in-data-[short]:min-h-0 in-data-[short]:p-4";

export const emptyStateVariants = cva(root, {
  variants: {
    size: {
      md: "min-h-[calc(var(--space-12)*5)] px-4 py-12 [--x-empty-state-text-max:360px] @max-cq-sm/vp:py-8",
      sm: "px-4 py-6 [--x-empty-state-text-max:280px]",
    },
  },
  defaultVariants: { size: "md" },
});

export const emptyStateGlyph = cva("", {
  variants: {
    size: {
      md: "mb-1 in-data-[short]:mb-0 in-data-[short]:size-5",
      sm: "",
    },
  },
  defaultVariants: { size: "md" },
});

export const emptyStateActions = cva(
  "flex flex-wrap items-center justify-center gap-4",
  {
    variants: { size: { md: "mt-2", sm: "mt-1" } },
    defaultVariants: { size: "md" },
  },
);
