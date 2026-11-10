import { cva } from "class-variance-authority";

// Whole literals so Tailwind sees them (CC-30).
export const rootVariants = cva(
  "flex w-full flex-wrap items-center justify-between gap-x-4 gap-y-2",
  {
    variants: {
      variant: {
        plain: "pt-6 pb-3 compact:pt-4 compact:pb-2",
        strip:
          "min-h-12 rounded-t-panel border-b border-border-default bg-bg-subtle px-4 py-2 compact:min-h-10 compact:px-3 compact:py-1",
      },
    },
    defaultVariants: { variant: "plain" },
  },
);

export const groupClass = "flex min-w-0 items-center gap-2";

export const titleVariants = cva(
  "m-0 flex min-w-0 items-center gap-2 text-fg-default",
  {
    variants: {
      variant: { plain: "text-section", strip: "text-sub" },
    },
    defaultVariants: { variant: "plain" },
  },
);
export const titleTextClass =
  "min-w-0 overflow-hidden text-ellipsis whitespace-nowrap";

export const toggleVariants = cva(
  "focus-ring flex min-h-control min-w-0 cursor-pointer items-center gap-2 rounded-control border-0 bg-transparent p-0 text-left text-inherit [font:inherit]",
  {
    variants: {
      variant: {
        plain: "hover:bg-bg-subtle",
        strip: "hover:bg-bg-inset",
      },
    },
    defaultVariants: { variant: "plain" },
  },
);

export const countClass =
  "surface-subtle:border surface-subtle:border-border-default surface-subtle:bg-bg-surface surface-subtle:h-5 surface-subtle:leading-[18px]";
export const countSkeletonClass = "h-count w-6 rounded-sm";

export const actionsClass =
  "flex flex-none items-center gap-2 @max-cq-md/vp:flex-[1_0_100%]";

export const descriptionClass =
  // A full row of its own, under the title; the padding, not a max width, keeps lines to 68ch, since a capped box fits beside a short title.
  "m-0 w-full basis-full pe-[max(0px,calc(100%-68ch))] text-body text-fg-muted compact:text-small";
