import { useState, type ReactNode } from "react";

import { TextInput } from "@/components/text-input";
import { defineStates } from "@/gallery/types";
import { cn } from "@/lib/utils";

import { WizardStepItem } from "./wizard-step";
import { useWizardMessages } from "./wizard.messages";
import {
  Wizard,
  WizardBack,
  WizardCancel,
  WizardContinue,
  WizardFooter,
  WizardSkip,
  WizardStepHeading,
  WizardStepPanel,
  WizardStepper,
  WizardSummary,
} from "./wizard";
import { useWizard } from "./wizard.context";
import { stepperClass } from "./wizard.variants";
import type {
  WizardContinueResult,
  WizardStepData,
  WizardStepState,
} from "./wizard.types";

// mask: the specimen draws check, warning, dash and lock with its stand-in sprite; production uses lucide.
// Only glyph interiors are blanked, the node box, ring and colors are compared.
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

// Scaffolding: the specimen draws each state as a one-item list with no connector.
function Cell({
  label,
  number,
  itemLabel,
  state,
  position,
  isCurrent = false,
  href,
}: {
  label: string;
  number: number;
  itemLabel: string;
  state: WizardStepState;
  position: "complete" | "current" | "upcoming";
  isCurrent?: boolean;
  href?: string;
}) {
  const messages = useWizardMessages();
  return (
    <ol aria-label={label} className={cn(stepperClass, "mb-0")}>
      <WizardStepItem
        number={number}
        label={itemLabel}
        state={state}
        position={position}
        isCurrent={isCurrent}
        interactive={
          state === "complete" || state === "skipped" || state === "locked"
        }
        {...(href ? { href } : {})}
        messages={messages}
      />
    </ol>
  );
}

// Scaffolding for form-layout and the field labels the specimen draws by hand.
function Field({
  name,
  value,
  max,
}: {
  name: string;
  value: string;
  max: number;
}) {
  return (
    <label className="grid gap-1 [font:500_13px/20px_var(--font-sans)] text-fg-default">
      {name}
      <TextInput
        aria-label={name}
        defaultValue={value}
        style={{ maxWidth: max }}
      />
    </label>
  );
}

const intent = "m-0 text-body text-fg-muted";

export const onboarding: readonly [
  WizardStepData,
  WizardStepData,
  WizardStepData,
] = [
  { id: "upstream", label: "Add upstream", href: "#" },
  { id: "token", label: "Create token" },
  { id: "client", label: "Point your client" },
];

function Steps({ children }: { children?: ReactNode }) {
  return (
    <>
      <WizardStepPanel value="upstream">
        <WizardStepHeading>Add upstream</WizardStepHeading>
        <p className={intent}>Connect a registry that kurra pulls from.</p>
      </WizardStepPanel>
      <WizardStepPanel value="token">
        <WizardStepHeading>Create token</WizardStepHeading>
        <p className={intent}>
          Create a token for the platform-team Tenant. The value is shown once.
        </p>
        <Field name="Token name" value="ci-token" max={320} />
        <Field name="Expires" value="30 days" max={200} />
      </WizardStepPanel>
      <WizardStepPanel value="client">
        <WizardStepHeading>Point your client</WizardStepHeading>
        <p className={intent}>Use the registry URL in your package manager.</p>
      </WizardStepPanel>
      {children}
    </>
  );
}

const demo = (width?: number) => {
  const body = (
    <Wizard steps={onboarding} defaultValue="token" finishLabel="Finish setup">
      <WizardStepper />
      <Steps />
      <WizardFooter>
        <WizardBack />
        <WizardContinue />
      </WizardFooter>
    </Wizard>
  );
  return <div style={{ width: width ?? "100cqw" }}>{body}</div>;
};

/** The full onboarding flow with a commit hook, a skippable last step and a summary. */
function Flow({
  onContinue,
  initial = "upstream",
}: {
  onContinue?: (
    id: string,
  ) => WizardContinueResult | Promise<WizardContinueResult>;
  initial?: string;
}) {
  const [value, setValue] = useState(initial);
  const steps: readonly [WizardStepData, WizardStepData, WizardStepData] = [
    { id: "upstream", label: "Add upstream", href: "#upstream" },
    { id: "token", label: "Create token", href: "#token" },
    { id: "client", label: "Point your client", optional: true },
  ];
  return (
    <div style={{ width: "100cqw" }}>
      <Wizard
        steps={steps}
        value={value}
        onValueChange={setValue}
        finishLabel="Finish setup"
        {...(onContinue ? { onContinue } : {})}
      >
        <WizardStepper />
        <WizardStepPanel value="upstream">
          <WizardStepHeading>Add upstream</WizardStepHeading>
          <Field name="Upstream name" value="npmjs" max={320} />
        </WizardStepPanel>
        <WizardStepPanel value="token" keepMounted={false}>
          <WizardStepHeading>Create token</WizardStepHeading>
          <Field name="Token name" value="ci-token" max={320} />
        </WizardStepPanel>
        <WizardStepPanel value="client">
          <WizardStepHeading>Point your client</WizardStepHeading>
          <p className={intent}>
            Use the registry URL in your package manager.
          </p>
        </WizardStepPanel>
        <WizardSummary>
          <WizardStepHeading>Setup complete</WizardStepHeading>
        </WizardSummary>
        <WizardFooter>
          <WizardCancel />
          <WizardBack />
          <WizardSkip />
          <WizardContinue />
        </WizardFooter>
        <Where />
      </Wizard>
    </div>
  );
}

function Where() {
  const w = useWizard();
  return <p data-testid="where">{w.current}</p>;
}

export const states = defineStates([
  {
    id: "complete",
    label: "complete",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Cell
        label="complete"
        number={1}
        itemLabel="Add upstream"
        state="complete"
        position="complete"
        href="#"
      />
    ),
  },
  {
    id: "current",
    label: "current",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Cell
        label="current"
        number={1}
        itemLabel="Create token"
        state="current"
        position="current"
        isCurrent
      />
    ),
  },
  {
    id: "upcoming",
    label: "upcoming",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Cell
        label="upcoming"
        number={1}
        itemLabel="Point your client"
        state="upcoming"
        position="upcoming"
      />
    ),
  },
  {
    id: "error",
    label: "error",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Cell
        label="error"
        number={1}
        itemLabel="Create token"
        state="error"
        position="upcoming"
      />
    ),
  },
  {
    id: "locked",
    label: "locked (token shown)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Cell
        label="locked (token shown)"
        number={1}
        itemLabel="Create token"
        state="locked"
        position="complete"
        href="#"
      />
    ),
  },
  {
    id: "skipped",
    label: "skipped (optional)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Cell
        label="skipped (optional)"
        number={1}
        itemLabel="Point your client"
        state="skipped"
        position="complete"
        href="#"
      />
    ),
  },
  // The wizard demo above the state grid has no `.state` cell: compared by the browser suite.
  { id: "demo", label: "wizard demo", visual: false, render: () => demo() },
  ...[719, 720, 479, 480].map((w) => ({
    id: `box-${w}`,
    label: `wizard in a ${w}px box`,
    visual: false as const,
    render: () => demo(w),
  })),
  {
    id: "flow",
    label: "onboarding flow",
    visual: false,
    render: () => <Flow />,
  },
  {
    id: "flow-fails",
    label: "onboarding flow, Continue refuses",
    visual: false,
    render: () => <Flow initial="token" onContinue={() => ({ ok: false })} />,
  },
  {
    id: "flow-slow",
    label: "onboarding flow, slow commit",
    visual: false,
    render: () => (
      <Flow
        onContinue={() =>
          new Promise<WizardContinueResult>((resolve) =>
            setTimeout(
              () => resolve({ ok: true, announcement: "Upstream npmjs added" }),
              900,
            ),
          )
        }
      />
    ),
  },
]);
