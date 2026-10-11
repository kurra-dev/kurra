import type { ReactNode } from "react";

import { defineStates } from "@/gallery/types";

import { InlineValidation } from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];

// Scaffolding: the card, label, text input and help slot belong to field and text-input.
const card =
  "grid w-full min-w-0 gap-2 rounded-panel border border-border-default bg-bg-surface p-4";
const fld =
  "grid w-full max-w-[320px] text-body-strong text-fg-default [&>span]:mb-1";
const input =
  "box-border min-h-control w-full rounded-control border border-border-strong bg-bg-surface px-pad text-body text-fg-default aria-[invalid=true]:border-verdict-block";
const mono = "font-mono tabular-nums";

function Card({
  label,
  value,
  invalid,
  busy,
  describedBy,
  maxWidth,
  children,
}: {
  label: string;
  value: string;
  invalid?: boolean;
  busy?: boolean;
  describedBy?: string;
  maxWidth?: number;
  children: ReactNode;
}) {
  return (
    <div className={card} style={maxWidth ? { maxWidth } : undefined}>
      <label className={fld}>
        <span>{label}</span>
        <input
          className={input}
          defaultValue={value}
          aria-invalid={invalid ? true : undefined}
          aria-busy={busy ? true : undefined}
          aria-describedby={describedBy}
        />
      </label>
      {children}
    </div>
  );
}

const slot = "mt-1";
const nameMsg = (
  <>
    Names can&apos;t contain spaces. Try <span className={mono}>ci-token</span>.
  </>
);

export const states = defineStates([
  {
    id: "default-with-help",
    label: "default with help (no message)",
    render: () => (
      <Card label="Token name" value="ci-token">
        <div className="mt-1 text-small text-fg-muted">
          Lowercase letters, numbers and hyphens.
        </div>
      </Card>
    ),
  },
  {
    id: "error-after-blur",
    label: "error after blur",
    mask: MASK,
    render: () => (
      <Card label="Token name" value="ci token" invalid describedBy="m-err">
        <InlineValidation id="m-err" tone="error" className={slot}>
          {nameMsg}
        </InlineValidation>
      </Card>
    ),
  },
  {
    id: "error-focused",
    label: "error, focused (live validation after the first error)",
    mask: MASK,
    render: () => (
      <Card label="Token name" value="ci token" invalid describedBy="m-errf">
        <InlineValidation id="m-errf" tone="error" className={slot}>
          {nameMsg}
        </InlineValidation>
      </Card>
    ),
  },
  {
    id: "warning",
    label: "warning (allowed, risky)",
    mask: MASK,
    render: () => (
      <Card label="Expiry" value="Never" describedBy="m-warn">
        <InlineValidation id="m-warn" tone="warning" className={slot}>
          Tokens that never expire are hard to audit. Choose 90 days if you can.
        </InlineValidation>
      </Card>
    ),
  },
  {
    id: "pending",
    label: "pending (async check on blur)",
    mask: MASK,
    render: () => (
      <Card
        label="Upstream URL"
        value="https://registry.npmjs.org"
        busy
        describedBy="m-pend"
      >
        <InlineValidation id="m-pend" tone="neutral" loading className={slot}>
          Checking <span className={mono}>registry.npmjs.org</span>
        </InlineValidation>
      </Card>
    ),
  },
  {
    id: "success",
    label: "success (async only)",
    mask: MASK,
    render: () => (
      <Card
        label="Upstream URL"
        value="https://registry.npmjs.org"
        describedBy="m-ok"
      >
        <InlineValidation id="m-ok" tone="success" className={slot}>
          <span className={mono}>registry.npmjs.org</span> is reachable.
        </InlineValidation>
      </Card>
    ),
  },
  {
    id: "long-message-wraps",
    label: "long message wraps, never truncates",
    mask: MASK,
    render: () => (
      <Card
        label="Name"
        value="platform-npm"
        invalid
        describedBy="m-long"
        maxWidth={240}
      >
        <InlineValidation id="m-long" tone="error" className={slot}>
          <span className={mono}>platform-npm</span> is already used by another
          upstream in this tenant. Choose a different name.
        </InlineValidation>
      </Card>
    ),
  },
]);
