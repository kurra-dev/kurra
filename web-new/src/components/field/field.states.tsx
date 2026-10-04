import { useState } from "react";

import { Checkbox } from "@/components/checkbox";
import { Icon } from "@/components/icon";
import { Radio, RadioGroup } from "@/components/radio";
import { TextInput } from "@/components/text-input";
import { defineStates } from "@/gallery/types";

import {
  Field,
  FieldDescription,
  FieldFormScope,
  FieldLabel,
  FieldScope,
  useFieldContext,
} from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];

// Scaffolding: the panel is the surface; the control is the real TextInput reading the Field (CC-26).
const panel =
  "box-border w-full min-w-0 rounded-panel border border-border-default bg-bg-surface p-4";

function StandInInput({
  placeholder,
  defaultValue,
  visualTarget,
}: {
  placeholder?: string;
  defaultValue?: string;
  visualTarget?: boolean;
}) {
  return (
    <TextInput
      placeholder={placeholder}
      defaultValue={defaultValue}
      data-visual-target={visualTarget ? "" : undefined}
    />
  );
}

// The specimen draws the validating spinner absolutely inside a 32px box; the real text-input suffix slot makes
// the box 34px (see text-input HANDOFFS), so this one state stays a native stand-in.
function SpecimenSpinnerInput() {
  const ctx = useFieldContext();
  return (
    <span className="relative block">
      <input
        id={ctx?.controlId}
        defaultValue="https://registry.npmjs.org"
        aria-busy={ctx?.validating ? true : undefined}
        aria-describedby={ctx?.describedBy}
        className="box-border min-h-control w-full rounded-control border border-border-strong bg-bg-surface px-pad pr-8 text-input text-fg-default"
      />
      <span className="absolute inset-y-0 right-3 my-auto flex h-4 items-center text-fg-muted">
        <Icon name="spinner" size={16} />
      </span>
    </span>
  );
}

const nameError = "Names can't contain spaces. Try ci-token.";

const specimenStates = defineStates([
  {
    id: "default-with-help",
    label: "default with help",
    widths: [360, 840, 1280],
    render: () => (
      <div className={panel}>
        <Field>
          <FieldLabel>Upstream URL</FieldLabel>
          <StandInInput defaultValue="https://registry.npmjs.org" />
          <FieldDescription>
            Registry base URL, for example https://registry.npmjs.org
          </FieldDescription>
        </Field>
      </div>
    ),
  },
  {
    id: "optional",
    label: "optional",
    widths: [360, 840, 1280],
    render: () => (
      <div className={panel}>
        <Field optional>
          <FieldLabel>Message</FieldLabel>
          <StandInInput placeholder="Why are you inviting this person" />
          <FieldDescription>Included in the invitation email.</FieldDescription>
        </Field>
      </div>
    ),
  },
  {
    id: "hover",
    label: "hover",
    interaction: "hover",
    widths: [360, 840, 1280],
    render: () => (
      <div className={panel}>
        <Field>
          <FieldLabel>Token name</FieldLabel>
          <StandInInput defaultValue="ci-token" visualTarget />
        </Field>
      </div>
    ),
  },
  {
    id: "focus",
    label: "focus",
    interaction: "focus",
    widths: [360, 840, 1280],
    render: () => (
      <div className={panel}>
        <Field>
          <FieldLabel>Token name</FieldLabel>
          <StandInInput defaultValue="ci-token" visualTarget />
        </Field>
      </div>
    ),
  },
  {
    id: "error-replaces-help",
    label: "error (replaces help)",
    mask: MASK,
    widths: [360, 840, 1280],
    render: () => (
      <div className={panel}>
        <FieldFormScope submitted busy={false}>
          <Field error={nameError}>
            <FieldLabel>Token name</FieldLabel>
            <StandInInput defaultValue="ci token" />
            <FieldDescription>Lowercase letters and hyphens.</FieldDescription>
          </Field>
        </FieldFormScope>
      </div>
    ),
  },
  {
    id: "validating-async",
    label: "validating (async)",
    mask: MASK,
    widths: [360, 840, 1280],
    render: () => (
      <div className={panel}>
        <Field
          status="validating"
          validatingMessage="Checking connection to registry.npmjs.org"
        >
          <FieldLabel>Upstream URL</FieldLabel>
          <SpecimenSpinnerInput />
          <FieldDescription>Registry base URL.</FieldDescription>
        </Field>
      </div>
    ),
  },
  {
    id: "disabled-for-permission",
    label: "disabled for permission",
    widths: [360, 840, 1280],
    // A disabled control is exempt from contrast (G-17).
    axeDisable: ["color-contrast"],
    render: () => (
      <div className={panel}>
        <Field disabled>
          <FieldLabel>Upstream URL</FieldLabel>
          <StandInInput defaultValue="https://registry.npmjs.org" />
          <FieldDescription>Requires upstreams:write</FieldDescription>
        </Field>
      </div>
    ),
  },
  {
    id: "read-only",
    label: "read-only",
    mask: MASK,
    widths: [360, 840, 1280],
    render: () => (
      <div className={panel}>
        <Field readOnly>
          <FieldLabel>Tenant</FieldLabel>
          <ReadOnlyValue />
        </Field>
      </div>
    ),
  },
]);

// Stand-in for a read-only control: value as text, copy button (control-owned).
function ReadOnlyValue() {
  const ctx = useFieldContext();
  return (
    <span className="flex min-h-control items-center gap-2 text-mono text-fg-default">
      <output id={ctx?.controlId}>platform-team</output>
      <button
        type="button"
        aria-label="Copy tenant name"
        className="inline-flex size-control items-center justify-center rounded-control border-0 bg-transparent p-0 text-fg-muted hover:bg-bg-subtle hover:text-fg-default"
      >
        <Icon name="copy" size={16} />
      </button>
    </span>
  );
}

// Browser-case fixtures (no specimen cell): typing demo, wrapping, group and check-row.
function Demo() {
  const [value, setValue] = useState("");
  const error = value.includes(" ")
    ? "Names can't contain spaces. Try ci-token."
    : undefined;
  return (
    <div className={panel}>
      <Field error={error}>
        <FieldLabel>Token name</FieldLabel>
        <DemoControl value={value} onChange={setValue} />
        <FieldDescription>Lowercase letters and hyphens.</FieldDescription>
      </Field>
      <button type="button" className="mt-4">
        Next control
      </button>
    </div>
  );
}

function DemoControl({
  value,
  onChange,
}: {
  value: string;
  onChange: (value: string) => void;
}) {
  return <TextInput value={value} onValueChange={onChange} trim={false} />;
}

const help140 =
  "Registry base URL of the upstream, for example https://registry.npmjs.org, used for every pull-through request that this tenant makes.";

const browserStates = defineStates([
  {
    id: "demo",
    label: "typing demo",
    visual: false,
    render: () => <Demo />,
  },
  {
    id: "wrap-help",
    label: "wrapping label and help",
    visual: false,
    render: () => (
      <div className={panel}>
        <Field optional>
          <FieldLabel>Registry credential for private upstream</FieldLabel>
          <StandInInput defaultValue="platform-npm" />
          <FieldDescription>{help140}</FieldDescription>
        </Field>
      </div>
    ),
  },
  {
    id: "wrap-error",
    label: "wrapping error",
    visual: false,
    render: () => (
      <div className={panel}>
        <FieldFormScope submitted busy={false}>
          <Field
            error="platform-npm is already used by another upstream in this tenant. Choose a different name."
            optional
          >
            <FieldLabel>Registry credential for private upstream</FieldLabel>
            <StandInInput defaultValue="platform-npm" />
          </Field>
        </FieldFormScope>
      </div>
    ),
  },
  {
    id: "group",
    label: "group",
    visual: false,
    render: () => (
      <div className={panel}>
        <Field variant="group">
          <FieldLabel>Access scope</FieldLabel>
          <FieldScope>
            <span>Inherited from Organization</span>
          </FieldScope>
          <RadioGroup aria-label="Access scope">
            <Radio value="read">Read</Radio>
            <Radio value="write">Write</Radio>
          </RadioGroup>
          <FieldDescription>Pick one.</FieldDescription>
        </Field>
      </div>
    ),
  },
  {
    id: "check-row",
    label: "check-row",
    visual: false,
    render: () => (
      <div className={panel}>
        <Field variant="check-row">
          <Checkbox aria-label="Require a reason" />
          <FieldLabel>Require a reason</FieldLabel>
          <FieldDescription>
            Ask for a reason when someone sets a manual decision.
          </FieldDescription>
        </Field>
      </div>
    ),
  },
]);

export const states = defineStates([...specimenStates, ...browserStates]);
