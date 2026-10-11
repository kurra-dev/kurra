import type { ReactNode } from "react";

import { Icon } from "@/components/icon";
import { defineStates } from "@/gallery/types";

import { NumberInput } from "./index";

const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

// Scaffolding: label, help and error text belong to `field`.
function Cell({
  label,
  htmlFor,
  children,
}: {
  label: string;
  htmlFor?: string;
  children: ReactNode;
}) {
  return (
    <div className="grid w-full min-w-0 max-w-form gap-1">
      <label htmlFor={htmlFor} className="text-body-strong text-fg-default">
        {label}
      </label>
      {children}
    </div>
  );
}
const help = "m-0 text-small text-fg-muted";

export const states = defineStates([
  {
    id: "plain-default",
    label: "plain, default",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Cell label="Rate limit" htmlFor="x-text-n1">
        <NumberInput
          id="x-text-n1"
          aria-describedby="x-text-n1h"
          defaultValue={600}
          min={1}
          max={10000}
          unit="req/min"
        />
        <p id="x-text-n1h" className={help}>
          1 to 10,000 requests per minute.
        </p>
      </Cell>
    ),
  },
  {
    id: "stepper-focus",
    label: "stepper, focus",
    mask: MASK,
    widths: WIDTHS,
    interaction: "focus",
    render: () => (
      <Cell label="Token lifetime">
        <NumberInput
          aria-label="Token lifetime"
          aria-describedby="x-text-n2h"
          defaultValue={90}
          min={1}
          max={365}
          unit="days"
          stepper
          stepperName="Token lifetime"
          data-visual-target
        />
        <p id="x-text-n2h" className={help}>
          1 to 365 days.
        </p>
      </Cell>
    ),
  },
  {
    id: "stepper-at-max",
    label: "stepper at max",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Cell label="Token lifetime">
        <NumberInput
          aria-label="Token lifetime"
          aria-describedby="x-text-n3h"
          defaultValue={365}
          min={1}
          max={365}
          unit="days"
          stepper
          stepperName="Token lifetime"
        />
        <span id="x-text-n3h" hidden>
          1 to 365 days.
        </span>
      </Cell>
    ),
  },
  {
    id: "formatted-on-blur",
    label: "formatted on blur",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Cell label="Rate limit">
        <NumberInput
          aria-label="Rate limit"
          aria-describedby="x-text-n4h"
          defaultValue={10000}
          min={1}
          max={10000}
          unit="req/min"
        />
        <span id="x-text-n4h" hidden>
          1 to 10,000 requests per minute.
        </span>
      </Cell>
    ),
  },
  {
    id: "error-value-kept",
    label: "error (value kept)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Cell label="Token lifetime">
        <NumberInput
          aria-label="Token lifetime"
          aria-describedby="x-text-n5e"
          defaultValue={400}
          min={1}
          max={365}
          valueChars={6}
          unit="days"
          invalid
        />
        <p
          id="x-text-n5e"
          className="m-0 flex items-start gap-[6px] text-small text-verdict-block"
        >
          <span className="mt-[2px] flex">
            <Icon name="error" size={12} />
          </span>
          Enter a number from 1 to 365.
        </p>
      </Cell>
    ),
  },
  {
    id: "disabled",
    label: "disabled",
    // G-17: a disabled unit is exempt from contrast.
    axeDisable: ["color-contrast"],
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Cell label="Rate limit">
        <NumberInput
          aria-label="Rate limit"
          defaultValue={600}
          unit="req/min"
          disabled
        />
      </Cell>
    ),
  },
  {
    id: "interactive-demo",
    label: "interactive demo",
    visual: false,
    render: () => (
      <Cell label="Cache retention">
        <NumberInput
          aria-label="Cache retention"
          aria-describedby="x-text-n7h"
          defaultValue={30}
          min={1}
          max={365}
          unit="days"
          stepper
          stepperName="Cache retention"
          name="retentionDays"
        />
        <p id="x-text-n7h" className={help}>
          1 to 365 days.
        </p>
      </Cell>
    ),
  },
  {
    id: "rate-limit-demo",
    label: "rate limit demo",
    visual: false,
    render: () => (
      <Cell label="Rate limit">
        <NumberInput
          aria-label="Rate limit"
          aria-describedby="x-text-n8h"
          defaultValue={100000}
          min={1}
          max={100000}
          valueChars={7}
          unit="requests/min"
        />
        <span id="x-text-n8h" hidden>
          1 to 100,000 requests per minute.
        </span>
      </Cell>
    ),
  },
  {
    id: "unavailable-demo",
    label: "unavailable demo",
    visual: false,
    render: () => (
      <Cell label="Token lifetime">
        <NumberInput
          aria-label="Token lifetime"
          aria-describedby="x-text-n9h"
          defaultValue={30}
          min={1}
          max={365}
          unit="days"
          stepper
          stepperName="Token lifetime"
          unavailable={{ reason: "Requires upstreams:write" }}
        />
        <span id="x-text-n9h" hidden>
          1 to 365 days.
        </span>
      </Cell>
    ),
  },
  {
    id: "scroll-demo",
    label: "scroll demo",
    visual: false,
    render: () => (
      <div className="h-[3000px]">
        <Cell label="Token lifetime">
          <NumberInput
            aria-label="Token lifetime"
            aria-describedby="x-text-n10h"
            defaultValue={90}
            min={1}
            max={365}
            unit="days"
          />
          <span id="x-text-n10h" hidden>
            1 to 365 days.
          </span>
        </Cell>
      </div>
    ),
  },
]);
