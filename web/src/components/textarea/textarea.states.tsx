import { useId, type ReactNode } from "react";

import { InlineValidation } from "@/components/inline-validation";
import { defineStates } from "@/gallery/types";

import {
  Textarea,
  TextareaControl,
  TextareaCounter,
  TextareaInternal,
} from "./textarea";

// mask: the specimen draws the warning glyph with its stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];

// Scaffolding: the field (label, help, error) belongs to `field`. Re-drawn with utilities to match the specimen.
function Field({
  label,
  optional,
  help,
  children,
}: {
  label: string;
  optional?: string;
  help?: string;
  children: (ids: { id: string; describedBy: string | undefined }) => ReactNode;
}) {
  const id = useId();
  const helpId = `${id}-help`;
  return (
    <div className="grid w-full min-w-0 max-w-form gap-1">
      <label htmlFor={id} className="text-body-strong text-fg-default">
        {label}
        {optional ? (
          <>
            {" "}
            <i className="font-normal not-italic text-fg-muted">{optional}</i>
          </>
        ) : null}
      </label>
      {children({ id, describedBy: help ? helpId : undefined })}
      {help ? (
        <p id={helpId} className="m-0 text-small text-fg-muted">
          {help}
        </p>
      ) : null}
    </div>
  );
}

export const states = defineStates([
  {
    id: "default",
    label: "default",
    widths: [360, 840, 1280],
    render: () => (
      <Field
        label="Reason"
        optional="(optional)"
        help="Saved in the Activity log."
      >
        {({ id, describedBy }) => (
          <TextareaInternal
            id={id}
            aria-describedby={describedBy}
            placeholder="Allowed for internal build tooling"
          />
        )}
      </Field>
    ),
  },
  {
    id: "focus-filled",
    label: "focus, filled",
    widths: [360, 840, 1280],
    interaction: "focus",
    render: () => (
      <Field label="Reason">
        {({ id }) => (
          <TextareaInternal
            id={id}
            data-visual-target
            defaultValue="left-pad 1.3.0 was unpublished upstream in 2016 and is not used by any tenant."
          />
        )}
      </Field>
    ),
  },
  {
    id: "near-limit",
    label: "near limit",
    widths: [360, 840, 1280],
    render: () => (
      <Field label="Reason">
        {({ id }) => (
          <TextareaInternal
            id={id}
            limit={500}
            countOverride={412}
            defaultValue="Blocked because of the maintainer change on lodash-es."
          />
        )}
      </Field>
    ),
  },
  {
    id: "at-limit",
    label: "at limit",
    widths: [360, 840, 1280],
    mask: MASK,
    render: () => (
      <Field label="Reason">
        {({ id }) => (
          <TextareaInternal
            id={id}
            limit={500}
            countOverride={500}
            defaultValue="Blocked because of the maintainer change."
          />
        )}
      </Field>
    ),
  },
  {
    id: "over-limit-error",
    label: "over limit (error)",
    widths: [360, 840, 1280],
    mask: MASK,
    // The specimen puts the error line between the control and the counter; the counter is a Textarea part
    // today, so the two are composed directly here (spec feedback in the handoff notes). The field's error line has a
    // 6px glyph gap in the specimen; inline-validation uses 8px.
    render: () => (
      <Field label="Reason">
        {({ id }) => (
          <>
            <TextareaControl
              id={id}
              invalid
              aria-describedby={`${id}-err`}
              defaultValue="Blocked because of the maintainer change."
            />
            <InlineValidation id={`${id}-err`} className="gap-[6px]">
              Reason is 12 characters too long. Shorten it to 500 characters.
            </InlineValidation>
            <TextareaCounter state="over" text="512 / 500" />
          </>
        )}
      </Field>
    ),
  },
  {
    id: "read-only",
    label: "read-only",
    widths: [360, 840, 1280],
    render: () => (
      <Field label="Reason">
        {({ id }) => (
          <TextareaInternal
            id={id}
            readOnly
            defaultValue="Allowed for internal build tooling."
          />
        )}
      </Field>
    ),
  },
  {
    id: "disabled",
    label: "disabled",
    widths: [360, 840, 1280],
    render: () => (
      <Field label="Reason">
        {({ id }) => <TextareaInternal id={id} disabled />}
      </Field>
    ),
  },
  // Browser-case fixtures (no specimen cell): rows, limit counter, unavailable.
  {
    id: "playground",
    label: "playground",
    visual: false,
    render: () => <Textarea aria-label="Reason" limit={500} />,
  },
  {
    id: "playground-plain",
    label: "playground, no limit",
    visual: false,
    render: () => <Textarea aria-label="Reason" />,
  },
  {
    id: "playground-loading",
    label: "playground, loading",
    visual: false,
    render: () => <Textarea aria-label="Reason" loading />,
  },
  {
    id: "playground-unavailable",
    label: "playground, unavailable",
    visual: false,
    render: () => (
      <Textarea
        aria-label="Reason"
        defaultValue="Allowed for internal build tooling."
        unavailable={{ reason: "Requires compliance:write" }}
      />
    ),
  },
]);
