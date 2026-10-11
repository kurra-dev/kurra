import { cva, type VariantProps } from "class-variance-authority";

import { cn } from "@/lib/utils";

import { buttonVariants } from "../button";

// Root: own stacking context so a hovered or focused segment lifts over its neighbour (G-23, no numeric z).
export const splitButtonVariants = cva("isolate inline-flex", {
  variants: { variant: { primary: "", secondary: "" } },
  defaultVariants: { variant: "secondary" },
});

export type SplitButtonVariants = VariantProps<typeof splitButtonVariants>;
export type SplitButtonVariant = NonNullable<SplitButtonVariants["variant"]>;

// The button look, then the joined-edge geometry last so it wins the merge (CC-06). Literals stay whole for Tailwind.
const lift = "hover:z-raise focus-visible:z-raise";
const mainEdge = `${lift} rounded-e-none`;
const triggerEdge = `${lift} size-control min-w-0 rounded-s-none px-0 [&>[data-slot=button-label]]:flex`;
const triggerVariant = {
  primary:
    "border-s-on-brand disabled:border-s-on-brand aria-disabled:border-s-on-brand disabled:[border-inline-start-style:solid] aria-disabled:[border-inline-start-style:solid] data-[state=open]:bg-brand-hover forced-colors:border-s-[HighlightText]",
  secondary: "-ms-px data-[state=open]:bg-bg-inset",
} as const;

export function splitButtonMainVariants({
  variant = "secondary",
}: { variant?: SplitButtonVariant } = {}): string {
  return cn(buttonVariants({ variant }), mainEdge);
}

export function splitButtonTriggerVariants({
  variant = "secondary",
}: { variant?: SplitButtonVariant } = {}): string {
  return cn(buttonVariants({ variant }), triggerEdge, triggerVariant[variant]);
}
