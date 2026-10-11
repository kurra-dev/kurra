import { useState } from "react";

import { Icon } from "@/components/icon";
import { defineStates } from "@/gallery/types";

import { Radio, RadioGroup, RadioGroupLabel } from "./index";

const WIDTHS = [360, 840, 1280];

// Scaffolding: the panel and fieldset frame belong to the surrounding form, not to radio.
const panel =
  "m-0 grid min-w-[240px] gap-3 rounded-panel border border-border-default bg-bg-surface p-4";
const legend = "px-1 text-body-strong text-fg-default";

function Single({
  label,
  ...rest
}: {
  label: string;
  defaultValue?: string;
  invalid?: boolean;
  disabled?: boolean;
  "data-visual-target"?: boolean;
}) {
  const { defaultValue, invalid, disabled, ...target } = rest;
  return (
    <RadioGroup
      aria-label={label}
      defaultValue={defaultValue ?? null}
      invalid={invalid}
    >
      <Radio value="one" disabled={disabled} {...target}>
        {label}
      </Radio>
    </RadioGroup>
  );
}

function Controlled() {
  const [value, setValue] = useState<string | null>(null);
  return (
    <RadioGroup
      aria-label="Delete scope"
      value={value}
      onValueChange={setValue}
      name="deleteScope"
    >
      <Radio value="one">This version only</Radio>
      <Radio value="all">All versions of lodash-es</Radio>
    </RadioGroup>
  );
}

export const states = defineStates([
  {
    id: "default",
    label: "default",
    widths: WIDTHS,
    render: () => <Single label="This version only" />,
  },
  {
    id: "hover",
    label: "hover",
    widths: WIDTHS,
    interaction: "hover",
    render: () => <Single label="This version only" data-visual-target />,
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    widths: WIDTHS,
    interaction: "focus-visible",
    render: () => <Single label="This version only" data-visual-target />,
  },
  {
    id: "selected",
    label: "selected",
    widths: WIDTHS,
    render: () => <Single label="This version only" defaultValue="one" />,
  },
  {
    id: "disabled",
    label: "disabled",
    widths: WIDTHS,
    render: () => <Single label="All versions of lodash-es" disabled />,
  },
  {
    id: "error",
    label: "error",
    widths: WIDTHS,
    // The specimen draws the warning glyph with its stand-in sprite; production uses lucide.
    mask: ["svg.lucide"],
    render: () => (
      <>
        <RadioGroup
          aria-label="Credential type"
          invalid
          aria-describedby="radio-err"
        >
          <Radio value="basic">Basic auth</Radio>
        </RadioGroup>
        <div
          id="radio-err"
          className="flex items-center gap-pill-header text-small text-verdict-block"
        >
          <Icon name="warning" size={16} />
          Choose a credential type.
        </div>
      </>
    ),
  },
  {
    // The specimen groups sit outside its .state cells: no reference, checked in radio.spec.ts.
    id: "groups",
    label: "groups",
    visual: false,
    widths: WIDTHS,
    render: () => (
      <div className="flex flex-wrap items-start gap-4">
        <fieldset className={panel}>
          <legend className={legend} id="radio-scope-legend">
            Delete scope
          </legend>
          <RadioGroup
            aria-labelledby="radio-scope-legend"
            defaultValue="one"
            name="x-rg"
            className="contents"
          >
            <Radio
              value="one"
              description="Removes lodash-es 4.17.22 from the cache."
            >
              This version only
            </Radio>
            <Radio
              value="all"
              caution
              description="Removes 38 cached versions."
            >
              All versions of lodash-es
            </Radio>
          </RadioGroup>
        </fieldset>
        <fieldset className={panel}>
          <legend className={legend} id="radio-cred-legend">
            Credential type
          </legend>
          <RadioGroup
            aria-labelledby="radio-cred-legend"
            orientation="horizontal"
            defaultValue="basic"
            name="x-rh"
            className="gap-4"
          >
            <Radio value="basic">Basic auth</Radio>
            <Radio value="bearer">Bearer token</Radio>
          </RadioGroup>
        </fieldset>
      </div>
    ),
  },
  {
    id: "compound",
    label: "compound",
    visual: false,
    render: () => (
      <RadioGroup name="deleteScope" defaultValue="one">
        <RadioGroupLabel>Delete scope</RadioGroupLabel>
        <Radio
          value="one"
          description="Removes lodash-es 4.17.22 from the cache."
        >
          This version only
        </Radio>
        <Radio value="all" caution description="Removes every cached version.">
          All versions of lodash-es
        </Radio>
      </RadioGroup>
    ),
  },
  {
    id: "unavailable",
    label: "unavailable",
    visual: false,
    render: () => (
      <RadioGroup aria-label="Credential type" defaultValue="basic">
        <Radio value="basic">Basic auth</Radio>
        <Radio
          value="bearer"
          unavailable={{ reason: "Requires credentials:write" }}
        >
          Bearer token
        </Radio>
        <Radio value="oidc">OIDC</Radio>
      </RadioGroup>
    ),
  },
  {
    id: "horizontal",
    label: "horizontal",
    visual: false,
    render: () => (
      <RadioGroup
        aria-label="Credential type"
        orientation="horizontal"
        defaultValue="basic"
      >
        <Radio value="basic">Basic auth</Radio>
        <Radio value="bearer">Bearer token</Radio>
      </RadioGroup>
    ),
  },
  {
    id: "controlled",
    label: "controlled",
    visual: false,
    render: () => <Controlled />,
  },
]);
