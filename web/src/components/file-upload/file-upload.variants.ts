import { cva, type VariantProps } from "class-variance-authority";

export const fileUploadVariants = cva(
  "group/fu @container/x-file-upload grid w-full min-w-0 max-w-form gap-2",
  {
    variants: { variant: { zone: "", compact: "" } },
    defaultVariants: { variant: "zone" },
  },
);

export const zoneVariants = cva(
  "relative cursor-pointer text-fg-default focus-ring-within " +
    "aria-disabled:cursor-not-allowed aria-disabled:border-border-disabled aria-disabled:bg-bg-disabled aria-disabled:text-fg-disabled " +
    "forced-colors:[forced-color-adjust:none] forced-colors:border-[ButtonText] forced-colors:aria-disabled:border-[GrayText] forced-colors:aria-disabled:text-[GrayText]",
  {
    variants: {
      variant: {
        zone:
          "grid min-h-dropzone w-full max-w-form place-items-center gap-2 rounded-panel border border-dashed border-border-strong bg-bg-surface p-4 text-center " +
          "not-aria-disabled:hover:border-fg-muted " +
          "group-data-[dragging]/fu:border-solid group-data-[dragging]/fu:border-brand group-data-[dragging]/fu:bg-brand-tint " +
          "group-data-[dragging]/fu:forced-colors:border-[Highlight]",
        compact: "grid justify-items-start gap-2",
      },
    },
    defaultVariants: { variant: "zone" },
  },
);

export type FileUploadVariants = VariantProps<typeof fileUploadVariants>;
