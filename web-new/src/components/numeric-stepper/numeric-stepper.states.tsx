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
// The specimen's `.x-select-stp .k-input` rule pins the input edge to --border-control, hiding the red
// error edge and the disabled edge colour; scaffold only, the component keeps both (HANDOFFS, spec conflict).
const SPECIMEN_EDGE = "[&_[data-slot=text-input]]:border-border-control!";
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
    label: "error",
    mask: ["svg.lucide"],
    render: () => (
      <Cell error="Enter a whole number from 1 to 90.">
        {stepper({
          defaultValue: 500,
          invalid: true,
          className: SPECIMEN_EDGE,
        })}
      </Cell>
    ),
  },
  {
    id: "disabled",
    label: "disabled",
    mask: ["svg.lucide"],
    render: () => (
      <Cell>{stepper({ disabled: true, className: SPECIMEN_EDGE })}</Cell>
    ),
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
