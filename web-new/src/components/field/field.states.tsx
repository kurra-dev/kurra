import { useState, type ReactNode } from "react";

import { Icon } from "@/components/icon";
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

// Scaffolding: the panel is the surface, and the input stands in for text-input (built elsewhere).
const panel =
  "box-border w-full min-w-0 rounded-panel border border-border-default bg-bg-surface p-4";
const inputCls =
  "box-border min-h-control w-full rounded-control border border-border-strong bg-bg-surface px-pad text-input text-fg-default placeholder:text-fg-subtle hover:border-fg-muted focus:border-brand focus:outline-(length:--focus-w) focus:outline-brand focus:outline-offset-1 aria-[invalid=true]:border-verdict-block disabled:cursor-not-allowed disabled:border-dashed disabled:border-border-disabled disabled:bg-bg-disabled disabled:text-fg-disabled";

// Stand-in control: reads the field context like the real controls do (CC-26).
function StandInInput({
  placeholder,
  defaultValue,
  visualTarget,
  suffix,
}: {
  placeholder?: string;
  defaultValue?: string;
  visualTarget?: boolean;
  suffix?: ReactNode;
}) {
  const ctx = useFieldContext();
  const input = (
    <input
      id={ctx?.controlId}
      className={suffix ? `${inputCls} pr-8` : inputCls}
      placeholder={placeholder}
      defaultValue={defaultValue}
      disabled={ctx?.disabled}
      readOnly={ctx?.readOnly}
      aria-invalid={ctx?.invalid ? true : undefined}
      aria-required={ctx?.required ? true : undefined}
      aria-describedby={ctx?.describedBy}
      aria-busy={ctx?.validating ? true : undefined}
      data-visual-target={visualTarget ? "" : undefined}
    />
  );
  if (!suffix) return input;
  return (
    <span className="relative block">
      {input}
      {suffix}
    </span>
  );
}

const spinner = (
  <span className="absolute inset-y-0 right-3 my-auto h-4 text-fg-muted">
    <Icon
      name="spinner"
      size={16}
      className="animate-spin motion-reduce:animate-none"
    />
  </span>
);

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
          <StandInInput
            defaultValue="https://registry.npmjs.org"
            suffix={spinner}
          />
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
  const ctx = useFieldContext();
  return (
    <input
      id={ctx?.controlId}
      className={inputCls}
      value={value}
      onChange={(event) => onChange(event.target.value)}
      aria-invalid={ctx?.invalid ? true : undefined}
      aria-describedby={ctx?.describedBy}
    />
  );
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
          <label>
            <input type="radio" name="scope" /> Read
          </label>
          <label>
            <input type="radio" name="scope" /> Write
          </label>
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
          <input type="checkbox" id="cr" />
          <FieldLabel htmlFor="cr">Require review</FieldLabel>
          <FieldDescription>Two approvals before merge.</FieldDescription>
        </Field>
      </div>
    ),
  },
]);

export const states = defineStates([...specimenStates, ...browserStates]);
