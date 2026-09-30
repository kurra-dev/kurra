import type { ReactNode } from "react";

import { defineStates } from "@/gallery/types";
import { Icon } from "@/components/icon";

import { NumericStepper } from "./index";

// The specimen forces hover, focus and press on all three parts at once; the harness can drive one element,
// so these scaffold classes reach the parts from the root. Real hover and focus are proved in the browser cases.
const HOVER =
  "[&_button]:bg-bg-subtle [&_[data-slot=text-input]]:border-fg-muted";
const FOCUS =
  "[&_button]:outline-2 [&_button]:outline-solid [&_button]:outline-brand [&_button]:outline-offset-2 [&_[data-slot=text-input]]:outline-2 [&_[data-slot=text-input]]:outline-solid [&_[data-slot=text-input]]:outline-brand [&_[data-slot=text-input]]:outline-offset-1";
const PRESSED = "[&_button]:bg-bg-inset";

// Specimen copy ends its sentences with a period.
const withPeriod = {
  atMinimum: (min: number) => `Minimum is ${min}.`,
  atMaximum: (max: number) => `Maximum is ${max}.`,
};

// The label and the message are the host's (field); drawn here as scaffolding.
function Cell({ error, children }: { error?: ReactNode; children: ReactNode }) {
  return (
    <div className="grid justify-items-start gap-2">
      <span className="text-body-strong text-fg-default">
        Days until expiry
      </span>
      {children}
      {error ? (
        <div className="flex items-center gap-pill-header text-small text-verdict-block">
          <Icon name="error" size={16} />
          {error}
        </div>
      ) : null}
    </div>
  );
}

const stepper = (
  extra: Partial<React.ComponentProps<typeof NumericStepper>> = {},
) => (
  <NumericStepper
    label="Days until expiry"
    min={1}
    max={90}
    defaultValue={30}
    unit="days"
    messages={withPeriod}
    {...extra}
  />
);

export const states = defineStates([
  {
    id: "default",
    label: "default (interactive)",
    mask: ["svg.lucide"],
    render: () => <Cell>{stepper()}</Cell>,
  },
  {
    id: "hover",
    label: "hover",
    mask: ["svg.lucide"],
    render: () => <Cell>{stepper({ className: HOVER })}</Cell>,
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    mask: ["svg.lucide"],
    render: () => <Cell>{stepper({ className: FOCUS })}</Cell>,
  },
  {
    id: "pressed",
    label: "pressed",
    mask: ["svg.lucide"],
    render: () => <Cell>{stepper({ className: PRESSED })}</Cell>,
  },
  {
    id: "at-minimum",
    label: "at minimum",
    mask: ["svg.lucide"],
    render: () => <Cell>{stepper({ defaultValue: 1 })}</Cell>,
  },
  {
    id: "at-maximum",
    label: "at maximum",
    mask: ["svg.lucide"],
    render: () => <Cell>{stepper({ defaultValue: 90 })}</Cell>,
  },
  {
    id: "error",
    knownSpecDefect: {
      pixels: 200,
      reason:
        "The specimen pins the input edge to --border-control (.x-select-stp .k-input overrides its own aria-invalid rule), so it shows no red error edge; the contract and fragment say --verdict-block. The real component draws the red edge.",
      specSelector: ".x-select-stp .k-input",
    },
    label: "error",
    mask: ["svg.lucide"],
    render: () => (
      <Cell error="Enter a whole number from 1 to 90.">
        {stepper({
          defaultValue: 500,
          invalid: true,
        })}
      </Cell>
    ),
  },
  {
    id: "disabled",
    knownSpecDefect: {
      pixels: 150,
      reason:
        "The specimen pins the input edge to --border-control (.x-select-stp .k-input overrides its own [disabled] rule), so it shows no dashed --border-disabled edge as the contract says. The real component draws the dashed edge.",
      specSelector: ".x-select-stp .k-input",
    },
    label: "disabled",
    mask: ["svg.lucide"],
    render: () => <Cell>{stepper({ disabled: true })}</Cell>,
  },
  // Behavior demos with no specimen cell.
  {
    id: "interactive-demo",
    label: "interactive demo",
    visual: false,
    render: () => <Cell>{stepper()}</Cell>,
  },
  {
    id: "unavailable-demo",
    label: "unavailable demo",
    visual: false,
    render: () => (
      <Cell>
        {stepper({ unavailable: { reason: "Requires upstreams:write" } })}
      </Cell>
    ),
  },
]);
