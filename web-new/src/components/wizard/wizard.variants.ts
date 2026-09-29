/* eslint-disable kurra/sticky-allowlist -- the footer sticks under 720 (contract 11); wizard is not on the allowlist yet, see the handoff notes */
import { cva, type VariantProps } from "class-variance-authority";

// The root is the `x-wizard` container; the panel (inner) carries the rules that depend on its width (CC-59).
export const rootClass = "@container/x-wizard w-full";
export const innerClass =
  "min-w-0 rounded-panel border border-border-default bg-bg-surface p-6 @max-cq-md/x-wizard:p-4";

// Horizontal tier from 720; under it the compact "Step 2 of 3" with a bar takes over.
export const stepperClass =
  "m-0 mb-6 flex list-none items-center gap-0 p-0 @max-cq-md/x-wizard:hidden";

export const stepClass = cva(
  "flex min-w-0 items-center gap-2 text-body-medium text-fg-muted not-first:before:mx-3 not-first:before:block not-first:before:h-px not-first:before:w-8 not-first:before:flex-none not-first:before:bg-border-default",
  {
    variants: {
      tone: {
        default: "",
        complete: "text-fg-default",
        current: "text-body-strong text-fg-default",
      },
    },
    defaultVariants: { tone: "default" },
  },
);
export type StepTone = NonNullable<VariantProps<typeof stepClass>["tone"]>;

export const linkClass =
  "group/step inline-flex cursor-pointer text-inherit no-underline items-center gap-2 rounded-sm bg-transparent p-0 text-left focus-ring pointer-coarse:min-target-touch";

export const labelClass =
  "group-hover/step:underline group-hover/step:underline-offset-2";

export const optionalTagClass = "text-small text-fg-muted";

// 24px in every state (G-83). Current, error: 2px inset border, no box-shadow (G-29).
export const nodeClass = cva(
  "box-border inline-grid size-stepper-node flex-none place-items-center rounded-pill border border-border-strong bg-bg-surface text-small-strong-mono text-fg-muted forced-colors:border-[CanvasText]",
  {
    variants: {
      node: {
        upcoming: "",
        skipped: "",
        complete:
          "border-transparent bg-brand text-on-brand forced-colors:border-[Highlight]",
        current: "border-[length:var(--focus-w)] border-brand text-fg-default",
        error:
          "border-[length:var(--focus-w)] border-verdict-block text-verdict-block",
        locked: "border-border-default bg-bg-subtle text-fg-muted",
      },
    },
    defaultVariants: { node: "upcoming" },
  },
);
export type NodeTone = NonNullable<VariantProps<typeof nodeClass>["node"]>;

export const compactClass = "mb-5 hidden @max-cq-md/x-wizard:block";
export const compactTitleClass = "text-body-strong text-fg-default";
export const barClass =
  "mt-2 h-1 overflow-hidden rounded-pill bg-bg-subtle forced-colors:border forced-colors:border-[ButtonBorder]";
export const fillClass =
  "h-full w-full bg-brand [transform:translateX(calc((var(--x-p,0)-1)*100%))] transition-transform duration-slow ease-std forced-colors:bg-[Highlight]";

export const panelClass = "grid max-w-form gap-4 data-[state=inactive]:hidden";
export const headingClass =
  "m-0 rounded-sm text-section text-fg-default focus-ring";

// Buttons keep their own data-slot, so the part slots sit on wrappers (Button forces its own).
export const footerClass =
  "mt-6 flex max-w-form items-center gap-3 @max-cq-sm/x-wizard:flex-col-reverse @max-cq-sm/x-wizard:items-stretch @max-cq-md/x-wizard:[[data-short]_&]:static @max-cq-md/x-wizard:sticky @max-cq-md/x-wizard:bottom-0 @max-cq-md/x-wizard:z-sticky @max-cq-md/x-wizard:bg-bg-surface @max-cq-md/x-wizard:pb-safe";
export const slotClass = "inline-flex @max-cq-sm/x-wizard:w-full";
export const buttonFillClass = "@max-cq-sm/x-wizard:w-full";
// The first of the trailing group takes the free space; a skip in front of continue hands it over.
export const trailingClass = "ml-auto @max-cq-sm/x-wizard:ml-0";
export const continueClass =
  "not-only:@max-cq-sm/x-wizard:mb-3 [[data-slot=wizard-skip]+&]:ml-0 [[data-slot=wizard-skip]+&]:@max-cq-sm/x-wizard:ml-0";

export const summaryClass = "grid max-w-form gap-4";
