import { useEffect, useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/dialog";
import { Field, FieldLabel } from "@/components/field";
import { Radio, RadioGroup } from "@/components/radio";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { StickyScope } from "@/components/sticky-regions";
import { TextInput } from "@/components/text-input";
import { Textarea } from "@/components/textarea";
import { defineStates } from "@/gallery/types";

import {
  FormLayout,
  FormLayoutDescription,
  FormLayoutFooter,
  FormLayoutHeader,
  FormLayoutLegend,
  FormLayoutRow,
  FormLayoutScope,
  FormLayoutSection,
  FormLayoutStatus,
  FormLayoutTitle,
  useFormGuard,
  useFormSubmit,
  type FormLayoutError,
} from "./index";

// The specimen has no `.state` cells (one demo panel), so every state is `visual: false` and the browser
// cases in e2e/components/form-layout.spec.ts diff the demo panel against the specimen.

// Scaffolding: the panel is the surface the specimen draws around the form.
const panel =
  "box-border w-full min-w-0 rounded-panel border border-border-default bg-bg-surface p-4";

const scope = (
  <FormLayoutScope>
    <Chip>Tenant: platform-team</Chip>
  </FormLayoutScope>
);

const cancelPrimary = (label: string, extra?: ReactNode) => (
  <FormLayoutFooter>
    {extra}
    <Button type="button">Cancel</Button>
    <Button variant="primary" type="submit">
      {label}
    </Button>
  </FormLayoutFooter>
);

const ecosystems = (
  <SelectContent>
    <SelectItem value="npm">npm</SelectItem>
    <SelectItem value="pypi">PyPI</SelectItem>
    <SelectItem value="maven">Maven</SelectItem>
  </SelectContent>
);

const ADD_UPSTREAM_ERRORS: FormLayoutError[] = [
  {
    fieldId: "up-url",
    label: "Upstream URL",
    message: "URL must start with https://",
  },
  { fieldId: "up-name", label: "Name", message: "Name is required" },
  { fieldId: "up-cred", label: "Credential", message: "Choose a credential" },
];

// Submits once on mount so the failed-submit state (summary, focus move) is real; then drops focus.
function SubmitOnMount({ blur }: { blur?: boolean }) {
  const submit = useFormSubmit();
  useEffect(() => {
    submit();
    if (!blur) return;
    // The root moves focus in its own effect, after this one.
    const id = window.setTimeout(() => {
      if (document.activeElement instanceof HTMLElement)
        document.activeElement.blur();
    }, 0);
    return () => window.clearTimeout(id);
  }, [submit, blur]);
  return null;
}

function AddUpstream({
  failed,
  two,
  submitting,
  blur = true,
}: {
  failed?: boolean;
  /** Only two errors are listed, so no summary shows (the field messages still do). */
  two?: boolean;
  submitting?: boolean;
  blur?: boolean;
}) {
  return (
    <div className={panel}>
      <FormLayout
        onSubmit={(e) => e.preventDefault()}
        errors={
          failed
            ? two
              ? ADD_UPSTREAM_ERRORS.slice(0, 2)
              : ADD_UPSTREAM_ERRORS
            : []
        }
        submitting={submitting}
      >
        <FormLayoutHeader>
          <FormLayoutTitle>Add upstream</FormLayoutTitle>
          {scope}
        </FormLayoutHeader>
        <FormLayoutSection>
          <FormLayoutLegend>Connection</FormLayoutLegend>
          <Field>
            <FieldLabel>Ecosystem</FieldLabel>
            <Select defaultValue="npm">
              <SelectTrigger />
              {ecosystems}
            </Select>
          </Field>
          <FormLayoutRow>
            <Field
              controlId="up-url"
              error={
                failed ? "Enter a URL that starts with https://." : undefined
              }
            >
              <FieldLabel>Upstream URL</FieldLabel>
              <TextInput
                identifier
                autoComplete="off"
                inputMode="url"
                defaultValue="registry.npmjs.org"
              />
            </Field>
            <Field
              controlId="up-name"
              error={failed ? "Enter a name. Try npmjs." : undefined}
            >
              <FieldLabel>Name</FieldLabel>
              <TextInput
                identifier
                autoComplete="off"
                inputMode="text"
                defaultValue=""
              />
            </Field>
          </FormLayoutRow>
        </FormLayoutSection>
        <FormLayoutSection>
          <FormLayoutLegend>Authentication</FormLayoutLegend>
          <Field
            controlId="up-cred"
            error={
              failed
                ? "Choose a credential. Upstream requests are always authenticated."
                : undefined
            }
          >
            <FieldLabel>Credential</FieldLabel>
            <Select>
              <SelectTrigger placeholder="Choose a credential" />
              <SelectContent>
                <SelectItem value="readonly">npmjs-readonly</SelectItem>
              </SelectContent>
            </Select>
          </Field>
          <Field optional>
            <FieldLabel>Description</FieldLabel>
            <TextInput />
          </Field>
        </FormLayoutSection>
        {cancelPrimary("Add upstream")}
        {failed ? <SubmitOnMount blur={blur} /> : null}
      </FormLayout>
    </div>
  );
}

function Twelve() {
  return (
    <FormLayout onSubmit={(e) => e.preventDefault()} scoped={false}>
      <FormLayoutTitle>Registry settings</FormLayoutTitle>
      {Array.from({ length: 12 }, (_, i) => (
        <Field key={i}>
          <FieldLabel>{`Setting ${i + 1}`}</FieldLabel>
          <TextInput />
        </Field>
      ))}
      {cancelPrimary("Save settings")}
    </FormLayout>
  );
}

function Rows() {
  return (
    <FormLayout onSubmit={(e) => e.preventDefault()} scoped={false}>
      <FormLayoutSection>
        <FormLayoutLegend>Connection</FormLayoutLegend>
        <FormLayoutDescription>Where Kurra pulls from.</FormLayoutDescription>
        <FormLayoutRow>
          <Field>
            <FieldLabel>Host</FieldLabel>
            <TextInput />
          </Field>
          <Field>
            <FieldLabel>Port</FieldLabel>
            <TextInput />
          </Field>
        </FormLayoutRow>
      </FormLayoutSection>
      <FormLayoutSection>
        <FormLayoutLegend>Authentication</FormLayoutLegend>
        <Field>
          <FieldLabel>Name</FieldLabel>
          <TextInput />
        </Field>
        <Field>
          <FieldLabel>Notes</FieldLabel>
          <Textarea />
        </Field>
      </FormLayoutSection>
      {cancelPrimary("Save")}
    </FormLayout>
  );
}

function Status({ children }: { children: ReactNode }) {
  return (
    <output className="text-small text-fg-muted" data-status>
      {children}
    </output>
  );
}

// Interactive page form: typing makes it dirty, Cancel goes through the guard, the status reports the outcome.
function Dirty({ guard }: { guard?: "inline" | "external" }) {
  const [dirty, setDirty] = useState(false);
  const [outcome, setOutcome] = useState("open");
  return (
    <div className={panel}>
      <Status>{`outcome ${outcome}`}</Status>
      <FormLayout
        dirty={dirty}
        guard={guard}
        scoped={false}
        onCancel={() => setOutcome("cancelled")}
        onSubmit={(e) => {
          e.preventDefault();
          setOutcome("submitted");
        }}
        onInput={() => setDirty(true)}
      >
        <FormLayoutTitle>Create token</FormLayoutTitle>
        <Field>
          <FieldLabel>Token name</FieldLabel>
          <TextInput name="name" />
        </Field>
        <FormLayoutFooter>
          <CancelButton />
          <Button variant="primary" type="submit">
            Create token
          </Button>
        </FormLayoutFooter>
        {guard === "external" ? <ExternalReport /> : null}
      </FormLayout>
    </div>
  );
}

function CancelButton() {
  const { requestCancel } = useFormGuard();
  return (
    <Button type="button" onClick={requestCancel}>
      Cancel
    </Button>
  );
}

function ExternalReport() {
  const { guarding } = useFormGuard();
  return <Status>{`guarding ${guarding}`}</Status>;
}

function GuardStep() {
  const [dirty] = useState(true);
  return (
    <div className={panel}>
      <FormLayout dirty={dirty} scoped={false} onCancel={() => undefined}>
        <FormLayoutTitle>Create token</FormLayoutTitle>
        <Field>
          <FieldLabel>Token name</FieldLabel>
          <TextInput defaultValue="ci-token" />
        </Field>
        <FormLayoutFooter>
          <CancelButton />
          <Button variant="primary" type="submit">
            Create token
          </Button>
        </FormLayoutFooter>
        <RequestOnMount />
      </FormLayout>
    </div>
  );
}

function RequestOnMount() {
  const { requestCancel } = useFormGuard();
  useEffect(() => requestCancel(), [requestCancel]);
  return null;
}

// Async submit that never settles (busy) or rejects, chosen by the button.
function Submitting() {
  return (
    <div className={panel}>
      <FormLayout
        scoped={false}
        onSubmit={(e) => {
          e.preventDefault();
          return new Promise<void>(() => undefined);
        }}
      >
        <FormLayoutTitle>Create token</FormLayoutTitle>
        <Field>
          <FieldLabel>Token name</FieldLabel>
          <TextInput name="name" defaultValue="ci-token" />
        </Field>
        <FormLayoutFooter>
          <FormLayoutStatus>Saving</FormLayoutStatus>
          <Button type="button">Cancel</Button>
          <Button variant="primary" type="submit">
            Create token
          </Button>
        </FormLayoutFooter>
      </FormLayout>
    </div>
  );
}

function Grouped() {
  return (
    <div className={panel}>
      <FormLayout scoped={false} onSubmit={(e) => e.preventDefault()}>
        <FormLayoutSection>
          <FormLayoutLegend>Authentication</FormLayoutLegend>
          <RadioGroup aria-label="Credential type" defaultValue="basic">
            <Radio value="basic">Basic auth</Radio>
            <Radio value="bearer">Bearer token</Radio>
          </RadioGroup>
        </FormLayoutSection>
        {cancelPrimary("Save")}
      </FormLayout>
    </div>
  );
}

// A scroll container with a sticky footer (bottom-bar) so the browser cases can prove FRM-12.
function StickyPage() {
  return (
    <StickyScope className="h-64 overflow-y-auto bg-bg-surface">
      <FormLayout
        scoped={false}
        onSubmit={(e) => e.preventDefault()}
        className="px-4 pt-4"
      >
        <FormLayoutTitle>Registry settings</FormLayoutTitle>
        {Array.from({ length: 10 }, (_, i) => (
          <Field key={i}>
            <FieldLabel>{`Setting ${i + 1}`}</FieldLabel>
            <TextInput />
          </Field>
        ))}
        <FormLayoutFooter sticky>
          <Button type="button">Cancel</Button>
          <Button variant="primary" type="submit">
            Save settings
          </Button>
        </FormLayoutFooter>
      </FormLayout>
    </StickyScope>
  );
}

function InDialog() {
  const [open, setOpen] = useState(false);
  const [outcome, setOutcome] = useState("open");
  return (
    <div className="grid gap-2">
      <Status>{`outcome ${outcome}`}</Status>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogTrigger asChild>
          <Button variant="primary">Invite member</Button>
        </DialogTrigger>
        <DialogContent scoped>
          <DialogHeader scope={<Chip>Tenant platform-team</Chip>}>
            <DialogTitle>Invite member</DialogTitle>
          </DialogHeader>
          <DialogBody>
            <FormLayout
              scoped={false}
              onSubmit={(e) => {
                e.preventDefault();
                setOutcome("submitted");
                setOpen(false);
              }}
            >
              <Field>
                <FieldLabel>Email address</FieldLabel>
                <TextInput name="email" />
              </Field>
              <Field>
                <FieldLabel>Message</FieldLabel>
                <Textarea name="message" />
              </Field>
              {cancelPrimary("Send invitation")}
            </FormLayout>
          </DialogBody>
        </DialogContent>
      </Dialog>
    </div>
  );
}

export const states = defineStates([
  {
    id: "add-upstream-errors",
    label: "Add upstream, 3 fields need attention",
    visual: false,
    widths: [360, 840, 1280],
    // Compared by e2e/components/form-layout.spec.ts against the specimen demo panel (no .state cell).
    knownSpecDefect: {
      pixels: 85100,
      pixelsByCase: {
        light: { 360: 54200, 840: 72900, 1280: 85100 },
        dark: { 360: 54200, 840: 72900, 1280: 85100 },
      },
      allowSizeMismatch: true,
      specSelector:
        ".x-actions-sum, .x-actions-fs+.x-actions-fs, .x-actions-two, .x-actions-foot",
      reason:
        "The specimen hand-draws the summary (.x-actions-sum, not inline-alert), spaces sections 16px not 32px (FRM-07), uses 2fr 1fr columns and stacks the footer under 480 (contract: equal columns, under 360).",
    },
    render: () => <AddUpstream failed />,
  },
  {
    id: "add-upstream-two-errors",
    label: "Add upstream, 2 fields need attention (no summary)",
    visual: false,
    widths: [360, 840, 1280],
    knownSpecDefect: {
      pixels: 24200,
      pixelsByCase: {
        light: { 360: 6900, 840: 16900, 1280: 24200 },
        dark: { 360: 6900, 840: 16900, 1280: 24200 },
      },
      allowSizeMismatch: true,
      specSelector:
        ".x-actions-fs+.x-actions-fs, .x-actions-two, .x-actions-foot",
      reason:
        "The specimen spaces sections 16px not 32px (FRM-07), uses 2fr 1fr columns and stacks the footer under 480 (contract: equal columns, under 360); its own summary is hidden in this comparison (scaffold).",
    },
    render: () => <AddUpstream failed two />,
  },
  {
    id: "add-upstream-pristine",
    label: "Add upstream, pristine",
    visual: false,
    widths: [360, 840, 1280],
    render: () => <AddUpstream />,
  },
  {
    id: "add-upstream-focus",
    label: "Add upstream, focus on the first invalid field",
    visual: false,
    render: () => <AddUpstream failed blur={false} />,
  },
  {
    id: "submitting",
    label: "Submitting",
    visual: false,
    render: () => <Submitting />,
  },
  {
    id: "twelve-fields",
    label: "12-field page form",
    visual: false,
    render: () => <Twelve />,
  },
  {
    id: "rows",
    label: "Sections and two-column rows",
    visual: false,
    render: () => <Rows />,
  },
  {
    id: "grouped",
    label: "Radio group in a section",
    visual: false,
    render: () => <Grouped />,
  },
  {
    id: "dirty",
    label: "Dirty page form (inline guard)",
    visual: false,
    render: () => <Dirty />,
  },
  {
    id: "dirty-external",
    label: "Dirty page form (external guard)",
    visual: false,
    render: () => <Dirty guard="external" />,
  },
  {
    id: "guard-step",
    label: "Guard step",
    visual: false,
    render: () => <GuardStep />,
  },
  {
    id: "sticky-footer",
    label: "Sticky footer in a scroll container",
    visual: false,
    render: () => <StickyPage />,
  },
  {
    id: "in-dialog",
    label: "Form in a dialog",
    visual: false,
    render: () => <InDialog />,
  },
]);
