import { useEffect, useRef, useState } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { CopyControl, SecretCopyScope } from "@/components/copy-control";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/dialog";
import {
  Drawer,
  DrawerBody,
  DrawerContent,
  DrawerHeader,
  DrawerTitle,
  DrawerTrigger,
} from "@/components/drawer";
import { Field, FieldLabel } from "@/components/field";
import {
  FormLayout,
  FormLayoutFooter,
  FormLayoutHeader,
  FormLayoutScope,
  FormLayoutTitle,
} from "@/components/form-layout";
import { InlineEdit, InlineEditProvider } from "@/components/inline-edit";
import { defineStates } from "@/gallery/types";
import { TextInput } from "@/components/text-input";
import { useToast } from "@/components/toast";
import {
  Wizard,
  WizardBack,
  WizardContinue,
  WizardFooter,
  WizardStepHeading,
  WizardStepPanel,
  WizardStepper,
  WizardSummary,
  type WizardStepData,
} from "@/components/wizard";

// Scenes: the real hosts composed as in the contract (section 8), used by the states and the tests.

const tenant = <Chip>Tenant platform-team</Chip>;
const cancelPrimary = (label: string, onCancel?: () => void) => (
  <FormLayoutFooter>
    <Button type="button" onClick={onCancel}>
      Cancel
    </Button>
    <Button variant="primary" type="submit">
      {label}
    </Button>
  </FormLayoutFooter>
);

/** Inline: Rename a tenant (1 field). The second edit must wait for the first (FMD-02). */
export function InlineScene() {
  return (
    <InlineEditProvider>
      <div className="grid w-full gap-2">
        <InlineEdit label="tenant name" defaultValue="platform-team" />
        <InlineEdit label="token name" defaultValue="ci-publish" />
      </div>
    </InlineEditProvider>
  );
}

const SECRET = "kur_9f2c41e41a77c0de";

/** Dialog: Create token (2 fields), then the body swaps inline to "Token created" (FMD-03, FMD-07, FMD-09). */
export function DialogScene({ fieldCount = 2 }: { fieldCount?: number }) {
  const [open, setOpen] = useState(false);
  const [created, setCreated] = useState<{
    name: string;
    secret: string;
  } | null>(null);
  const [rows, setRows] = useState(["ci-publish"]);
  const lastName = useRef("");
  const toast = useToast();
  // The secret is cleared whenever the dialog closes (FMD-07).
  const change = (next: boolean) => {
    setOpen(next);
    if (!next) setCreated(null);
  };
  const extra = Array.from(
    { length: Math.max(0, fieldCount - 2) },
    (_, i) => i,
  );
  return (
    <div className="grid gap-3">
      <ul className="m-0 grid list-none gap-1 p-0" aria-label="Tokens">
        {rows.map((r) => (
          <li
            key={r}
            tabIndex={-1}
            data-token-row={r}
            className="text-body text-fg-default"
          >
            {r}
          </li>
        ))}
      </ul>
      <Dialog open={open} onOpenChange={change}>
        <DialogTrigger asChild>
          <Button variant="primary">Create token</Button>
        </DialogTrigger>
        <DialogContent
          scoped
          containsSecret={created !== null}
          onCloseAutoFocus={(event) => {
            const row = document.querySelector<HTMLElement>(
              `[data-token-row="${lastName.current}"]`,
            );
            if (row) {
              event.preventDefault();
              row.focus();
            }
          }}
        >
          {created ? (
            <>
              <DialogHeader scope={tenant}>
                <DialogTitle>Token created</DialogTitle>
                <DialogDescription>
                  Copy the value now. It is shown once and cannot be retrieved
                  later.
                </DialogDescription>
              </DialogHeader>
              <DialogBody>
                <SecretCopyScope>
                  <div className="flex items-center gap-2 text-mono">
                    <span data-secret>{created.secret}</span>
                    <CopyControl
                      secret
                      noun="token"
                      value={created.secret}
                      variant="standalone"
                    />
                  </div>
                </SecretCopyScope>
              </DialogBody>
              <DialogFooter>
                <Button variant="primary" onClick={() => change(false)}>
                  Done
                </Button>
              </DialogFooter>
            </>
          ) : (
            <>
              <DialogHeader scope={tenant}>
                <DialogTitle>Create token</DialogTitle>
              </DialogHeader>
              <DialogBody>
                <FormLayout
                  scoped={false}
                  onSubmit={(e) => {
                    e.preventDefault();
                    const name =
                      new FormData(e.currentTarget).get("name")?.toString() ||
                      "ci-token";
                    lastName.current = name;
                    setRows((prev) => [...prev, name]);
                    setCreated({ name, secret: SECRET });
                    toast.success(`Created token ${name}`);
                  }}
                >
                  <Field>
                    <FieldLabel>Token name</FieldLabel>
                    <TextInput name="name" defaultValue="ci-token" />
                  </Field>
                  <Field>
                    <FieldLabel>Expires in</FieldLabel>
                    <TextInput name="expires" defaultValue="30 days" />
                  </Field>
                  {extra.map((i) => (
                    <Field key={i}>
                      <FieldLabel>{`Setting ${i + 1}`}</FieldLabel>
                      <TextInput name={`setting-${i}`} />
                    </Field>
                  ))}
                  {cancelPrimary("Create token", () => change(false))}
                </FormLayout>
              </DialogBody>
            </>
          )}
        </DialogContent>
      </Dialog>
    </div>
  );
}

/** Drawer: Edit a Policy (6 fields), the list stays usable (inspector variant). */
export function DrawerScene() {
  return (
    <div className="grid gap-3">
      <ul className="m-0 grid list-none gap-1 p-0" aria-label="Policies">
        <li className="text-body text-fg-default">block-critical</li>
        <li className="text-body text-fg-default">quarantine-new</li>
      </ul>
      <Drawer variant="inspector">
        <DrawerTrigger asChild>
          <Button>Edit policy</Button>
        </DrawerTrigger>
        <DrawerContent scoped>
          <DrawerHeader scope={tenant}>
            <DrawerTitle>Edit policy</DrawerTitle>
          </DrawerHeader>
          <DrawerBody>
            <FormLayout scoped={false} onSubmit={(e) => e.preventDefault()}>
              {Array.from({ length: 6 }, (_, i) => (
                <Field key={i}>
                  <FieldLabel>{`Rule ${i + 1}`}</FieldLabel>
                  <TextInput name={`rule-${i}`} />
                </Field>
              ))}
              {cancelPrimary("Save policy")}
            </FormLayout>
          </DrawerBody>
        </DrawerContent>
      </Drawer>
    </div>
  );
}

/** Page: Add upstream (6 fields) with the dirty guard owned by form-layout (FMD-08). */
export function PageScene() {
  const [dirty, setDirty] = useState(false);
  return (
    <FormLayout
      dirty={dirty}
      onSubmit={(e) => {
        e.preventDefault();
        setDirty(false);
      }}
      onInput={() => setDirty(true)}
    >
      <FormLayoutHeader>
        <FormLayoutTitle>Add upstream</FormLayoutTitle>
        <FormLayoutScope>{tenant}</FormLayoutScope>
      </FormLayoutHeader>
      {[
        "Ecosystem",
        "Name",
        "Upstream URL",
        "Credential",
        "Cache rules",
        "Priority",
      ].map((label) => (
        <Field key={label}>
          <FieldLabel>{label}</FieldLabel>
          <TextInput name={label} />
        </Field>
      ))}
      {cancelPrimary("Add upstream")}
    </FormLayout>
  );
}

export const wizardSteps: readonly [
  WizardStepData,
  WizardStepData,
  WizardStepData,
] = [
  { id: "ecosystem", label: "Ecosystem" },
  { id: "connection", label: "Connection" },
  { id: "review", label: "Review" },
];

const stepFromHash = () => {
  const id = window.location.hash.slice(1);
  return wizardSteps.some((s) => s.id === id) || id === "summary"
    ? id
    : wizardSteps[0].id;
};

/** Wizard on a page: the step lives in the URL hash so a reload restores it (FMD-04). */
export function WizardScene() {
  const [step, setStep] = useState(stepFromHash);
  useEffect(() => {
    const on = () => setStep(stepFromHash());
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  return (
    <div data-fixture="wizard" className="w-full">
      <Wizard
        steps={wizardSteps}
        value={step}
        onValueChange={(next) => {
          if (next !== step) window.location.hash = next;
          setStep(next);
        }}
        onContinue={(id) => {
          if (id === "connection") {
            const url =
              document.querySelector<HTMLInputElement>('input[name="url"]');
            if (!url?.value.startsWith("https://")) return { ok: false };
          }
        }}
        finishLabel="Add upstream"
      >
        <WizardStepper />
        <WizardStepPanel value="ecosystem">
          <WizardStepHeading>Ecosystem</WizardStepHeading>
          <Field>
            <FieldLabel>Ecosystem</FieldLabel>
            <TextInput name="ecosystem" defaultValue="npm" />
          </Field>
        </WizardStepPanel>
        <WizardStepPanel value="connection">
          <WizardStepHeading>Connection</WizardStepHeading>
          <Field>
            <FieldLabel>Upstream URL</FieldLabel>
            <TextInput name="url" defaultValue="https://registry.npmjs.org" />
          </Field>
        </WizardStepPanel>
        <WizardStepPanel value="review">
          <WizardStepHeading>Review</WizardStepHeading>
          <p className="m-0 text-body text-fg-default">
            Add npm upstream to Tenant platform-team.
          </p>
        </WizardStepPanel>
        <WizardSummary>
          <WizardStepHeading>Upstream added</WizardStepHeading>
        </WizardSummary>
        <WizardFooter>
          <WizardBack />
          <WizardContinue />
        </WizardFooter>
      </Wizard>
    </div>
  );
}

// The specimen (#c-form-modes) draws hand-made mode cards with no `.state` cells, so no state is compared.
// Every state renders the real hosts and is opened from browser cases with `openState`.
export const states = defineStates([
  {
    id: "inline",
    label: "inline: Rename a tenant, 1 field",
    visual: false,
    render: () => <InlineScene />,
  },
  {
    id: "dialog",
    label: "dialog: Create token, 2 fields, then the created-secret step",
    visual: false,
    render: () => <DialogScene />,
  },
  {
    id: "dialog-six",
    label: "dialog: 6 fields (violation of FMD-01)",
    visual: false,
    render: () => <DialogScene fieldCount={6} />,
  },
  {
    id: "drawer",
    label: "drawer: Edit a Policy, 6 fields, list stays visible",
    visual: false,
    render: () => <DrawerScene />,
  },
  {
    id: "page",
    label: "page: Add upstream, 6 fields",
    visual: false,
    render: () => <PageScene />,
  },
  {
    id: "wizard",
    label: "wizard: Add upstream, 3 dependent steps, step in the URL",
    visual: false,
    render: () => <WizardScene />,
  },
]);
