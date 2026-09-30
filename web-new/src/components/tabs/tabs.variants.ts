import { cva, type VariantProps } from "class-variance-authority";

// The bar: 40px (44px coarse), 1px bottom rule. Both variants share it (TAB-01).
export const tabsVariants = cva(
  "relative flex h-tabbar min-w-0 items-end gap-2 border-b border-border-default bg-bg-surface px-2 pointer-coarse:h-[var(--target-touch)]",
  {
    variants: { variant: { page: "", panel: "" } },
    defaultVariants: { variant: "page" },
  },
);

export type TabsVariants = VariantProps<typeof tabsVariants>;

// One tab (no preflight: `border-x-0 border-t-0` keep a button's UA border off the other three sides). The 2px underline is the bottom border, drawn over the bar's rule; active is
// underline, weight and ARIA together (G-12). Unavailable ends the chain (G-17).
export const tabClass = [
  "relative -mb-px inline-flex h-full shrink-0 cursor-pointer items-center gap-2 whitespace-nowrap",
  "rounded-t-control border-x-0 border-t-0 border-b-2 border-transparent bg-transparent px-3 text-body-medium text-fg-muted no-underline",
  "transition-colors duration-fast pointer-coarse:min-target-touch focus-ring-inset",
  "hover:bg-bg-subtle hover:text-fg-default active:bg-bg-inset active:text-fg-muted",
  "aria-[current=page]:border-brand aria-[current=page]:bg-transparent aria-[current=page]:text-body-strong aria-[current=page]:text-fg-default",
  "aria-[current=page]:hover:bg-transparent aria-[current=page]:active:bg-bg-inset aria-[current=page]:active:text-fg-default",
  "data-[state=active]:border-brand data-[state=active]:bg-transparent data-[state=active]:text-body-strong data-[state=active]:text-fg-default",
  "data-[state=active]:hover:bg-transparent data-[state=active]:active:bg-bg-inset data-[state=active]:active:text-fg-default",
  "aria-disabled:cursor-not-allowed aria-disabled:bg-transparent aria-disabled:text-fg-disabled",
  "aria-disabled:hover:bg-transparent aria-disabled:hover:text-fg-disabled aria-disabled:active:bg-transparent aria-disabled:active:text-fg-disabled",
  "contrast-more:aria-[current=page]:border-b-[length:var(--focus-w)] contrast-more:data-[state=active]:border-b-[length:var(--focus-w)]",
  "contrast-more-on:aria-[current=page]:border-b-[length:var(--focus-w)] contrast-more-on:data-[state=active]:border-b-[length:var(--focus-w)]",
  "forced-colors:aria-[current=page]:border-[CanvasText] forced-colors:data-[state=active]:border-[CanvasText]",
  "forced-colors:focus-visible:outline-[Highlight]",
].join(" ");
