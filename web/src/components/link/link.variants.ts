import { cva, type VariantProps } from "class-variance-authority";

// Underline at rest for inline and standalone; identity and muted get it on hover and focus (LNK-01).
export const linkBase =
  "focus-ring cursor-pointer transition-colors duration-fast ease-std underline-offset-2 aria-disabled:text-fg-muted aria-disabled:underline aria-disabled:decoration-dotted aria-disabled:decoration-auto aria-disabled:hover:decoration-auto aria-disabled:cursor-not-allowed aria-disabled:hover:text-fg-muted";

const quiet =
  "no-underline decoration-[length:var(--link-ul-w)] hover:text-brand-hover hover:underline focus-visible:underline forced-colors:underline";

export const linkVariants = cva(linkBase, {
  variants: {
    variant: {
      inline:
        "text-brand hover:text-brand-hover underline link-underline forced-colors:text-[LinkText]",
      standalone:
        "text-brand hover:text-brand-hover underline link-underline inline-flex items-center min-target pointer-coarse:min-target-touch forced-colors:text-[LinkText]",
      identity: `text-fg-default text-body-strong ${quiet}`,
      muted: `text-fg-muted ${quiet}`,
    },
  },
  defaultVariants: { variant: "inline" },
});

export type LinkVariants = VariantProps<typeof linkVariants>;
export type LinkVariant = NonNullable<LinkVariants["variant"]>;

export const linkTruncate = "inline-block max-w-full truncate align-bottom";

// Inline links inside a table, grid or list row read as the row's name: default text, underline on hover and focus.
export const quietRowLinks =
  "[&_[data-slot=link][data-variant=inline]]:text-fg-default [&_[data-slot=link][data-variant=inline]]:no-underline [&_[data-slot=link][data-variant=inline]:hover]:text-fg-default [&_[data-slot=link][data-variant=inline]:hover]:underline [&_[data-slot=link][data-variant=inline]:focus-visible]:underline";
