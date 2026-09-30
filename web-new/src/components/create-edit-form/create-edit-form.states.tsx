import { useRef, useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { DialogHeader, DialogSurface, DialogTitle } from "@/components/dialog";
import { StickyScope } from "@/components/sticky-regions";
import { defineStates } from "@/gallery/types";

import {
  CreateEditCore,
  CreateEditDialog,
  CreateEditPage,
  type CreateEditResult,
  type NavigationBlocker,
} from "./create-edit-form";
import {
  BlurOnMount,
  GuardOnDirty,
  SubmitOnMount,
  NotesField,
  TenantPanels,
  TokenFields,
  TypeOnMount,
  UpstreamFields,
  validateUpstream,
} from "./create-edit-form.demo";
import type { FormErrors } from "./create-edit-form.logic";

// Specimen cells (`.x-composite-dlg`, `.x-cef-page`) are hand drawn: 16px gutters, a bare summary, a stand-in
// select. The states render the REAL pattern (dialog surface, form-layout, field, inline-alert) and record the
// difference as `knownSpecDefect` with a measured ceiling (see the handoff notes, "Spec feedback").

const WIDTHS = [360, 840, 1280];
const MASK = ["svg.lucide"];

// Scaffold of `.x-composite-dlg`: a dialog drawn in flow, centered, its body not scrolling.
const flow =
  "mx-auto w-[min(var(--dialog-md),100%)] max-h-none overflow-visible [&_[data-slot=dialog-body]]:overflow-visible";

const scope = <Chip>Tenant platform-team</Chip>;

const ok = (): CreateEditResult => ({ ok: true, message: "Saved" });
const noop = () => undefined;

function StaticDialog({
  title,
  label,
  fieldCount,
  submitLabel,
  children,
  mode,
  validate,
  onSubmit = ok,
}: {
  title: string;
  label: string;
  fieldCount: number;
  submitLabel: string;
  children: ReactNode;
  mode?: { kind: "create" } | { kind: "edit" };
  validate?: (values: FormData) => FormErrors;
  onSubmit?: () => CreateEditResult | Promise<CreateEditResult>;
}) {
  return (
    <DialogSurface aria-label={label} className={flow}>
      <DialogHeader scope={scope}>
        <DialogTitle>{title}</DialogTitle>
      </DialogHeader>
      <CreateEditCore
        frame="dialog"
        mode={mode}
        fieldCount={fieldCount}
        scope="Tenant platform-team"
        submitLabel={submitLabel}
        validate={validate}
        onSubmit={onSubmit}
        onCancel={noop}
        onResult={noop}
      >
        {children}
      </CreateEditCore>
    </DialogSurface>
  );
}

const addUpstream = (
  <UpstreamFields
    values={{
      name: "npmjs",
      url: "https://registry.npmjs.org",
      credential: "npmjs-readonly",
    }}
  />
);

const never = () => new Promise<CreateEditResult>(() => undefined);
const conflict = (): CreateEditResult => ({
  ok: false,
  error: {
    message:
      "An upstream named npmjs already exists in platform-team. Choose another name.",
    fields: { name: "Name is taken. Try npmjs-2." },
  },
});

// Static drawings for the browser cases (G-83 boxes, P3 baselines): the same recipe, driven into one state.
function StaticState({
  submit,
  onSubmit,
  invalid,
  children,
}: {
  submit?: boolean;
  onSubmit?: () => CreateEditResult | Promise<CreateEditResult>;
  invalid?: boolean;
  children?: ReactNode;
}) {
  return (
    <StaticDialog
      title="Add upstream"
      label="Add upstream"
      fieldCount={4}
      submitLabel="Add upstream"
      validate={invalid || submit ? validateUpstream : undefined}
      onSubmit={onSubmit}
    >
      {submit ? (
        <UpstreamFields
          values={{ name: "npm public", url: "registry.npmjs.org" }}
        />
      ) : (
        addUpstream
      )}
      {children}
      {submit ? <SubmitOnMount /> : null}
    </StaticDialog>
  );
}

// Live: the real dialog through the overlay stack, opened from its trigger (P11 to P13).
function LiveAddUpstream({ five }: { five?: boolean }) {
  const [calls, setCalls] = useState(0);
  const [open, setOpen] = useState(false);
  const [dirty, setDirty] = useState(false);
  return (
    <div className="grid gap-2">
      <output
        data-status
      >{`open ${open} dirty ${dirty} submits ${calls}`}</output>
      <CreateEditDialog
        open={open}
        onOpenChange={setOpen}
        onDirtyChange={setDirty}
        fieldCount={five ? 5 : 4}
        title="Add upstream"
        scope="Tenant platform-team"
        submitLabel="Add upstream"
        trigger={<Button variant="primary">Add upstream</Button>}
        validate={validateUpstream}
        onSubmit={(values) => {
          setCalls((n) => n + 1);
          // First save hits a name conflict (409), the second succeeds.
          return calls === 0
            ? conflict()
            : {
                ok: true,
                message: `Added upstream ${String(values.get("name"))}`,
              };
        }}
      >
        <UpstreamFields />
        {five ? <NotesField /> : null}
      </CreateEditDialog>
    </div>
  );
}

function LiveDirtyToken() {
  const [open, setOpen] = useState(false);
  return (
    <div className="grid gap-2">
      <output data-status>{`open ${open}`}</output>
      <CreateEditDialog
        open={open}
        onOpenChange={setOpen}
        fieldCount={3}
        title="Create token"
        scope="Tenant platform-team"
        submitLabel="Create token"
        trigger={<Button variant="primary">Create token</Button>}
        onSubmit={() => ({ ok: true, message: "Created token ci-platform" })}
      >
        <TokenFields />
      </CreateEditDialog>
    </div>
  );
}

// A router adapter stand-in: "Go back" asks the blocker; proceeding records the leave.
function LiveTenantPage() {
  const [left, setLeft] = useState("no");
  const [cancelled, setCancelled] = useState(0);
  const blocked = useRef<
    ((proceed: () => void, stay: () => void) => void) | null
  >(null);
  const should = useRef<() => boolean>(() => false);
  const heading = useRef<HTMLHeadingElement | null>(null);
  const blocker: NavigationBlocker = {
    subscribe: (shouldBlock, onBlocked) => {
      should.current = shouldBlock;
      blocked.current = onBlocked;
      return () => {
        blocked.current = null;
      };
    },
  };
  const back = () => {
    if (should.current() && blocked.current)
      blocked.current(
        () => setLeft("yes"),
        () => setLeft("stayed"),
      );
    else setLeft("yes");
  };
  return (
    <StickyScope className="w-full">
      <div className="grid gap-4">
        <h1 ref={heading} tabIndex={-1} className="m-0 text-page">
          Tenant platform-team
        </h1>
        <output data-status>{`left ${left} cancelled ${cancelled}`}</output>
        <Button onClick={back}>Go back</Button>
        <CreateEditPage
          aria-label="Tenant settings"
          fieldCount={7}
          scope="Tenant platform-team"
          submitLabel="Save changes"
          mode={{ kind: "edit" }}
          navigationBlocker={blocker}
          onSubmit={() => ({ ok: true, message: "Saved tenant platform-team" })}
          onCancel={() => setCancelled((n) => n + 1)}
          onSuccess={() => undefined}
          focusAfterSuccess={() => heading.current}
        >
          <TenantPanels />
        </CreateEditPage>
      </div>
    </StickyScope>
  );
}

const visualStates = defineStates([
  {
    id: "dialog-add-upstream",
    label: "dialog form: Add upstream (4 fields)",
    widths: WIDTHS,
    mask: MASK,
    knownSpecDefect: {
      pixels: 54876,
      allowSizeMismatch: true,
      pixelsByCase: {
        dark: { "1280": 41198, "360": 54876, "840": 40806 },
        light: { "1280": 29951, "360": 35811, "840": 29681 },
      },
      reason:
        "Specimen `.x-composite-dlg` is a hand-drawn dialog: 16px gutters and a 16px header (real dialog: 24px, DLG), a `Required` text on every label (real Field marks Optional only), a stand-in select caret, a drawn focus ring on Name (the static drawing has none), and mono text in the URL input only. The real pattern (dialog, form-layout, field, text-input, select) is rendered; the size differs (real 406 x 507 at 840, specimen 396 x 501).",
      specSelector: ".x-composite-dlg",
    },
    render: () => (
      <StaticDialog
        title="Add upstream"
        label="Add upstream"
        fieldCount={4}
        submitLabel="Add upstream"
      >
        {addUpstream}
      </StaticDialog>
    ),
  },
  {
    id: "dialog-three-errors",
    label: "submit with 3 errors: summary, focus on first",
    widths: WIDTHS,
    mask: MASK,
    knownSpecDefect: {
      pixels: 107645,
      allowSizeMismatch: true,
      pixelsByCase: {
        dark: { "1280": 107645, "360": 94567, "840": 105456 },
        light: { "1280": 77020, "360": 71324, "840": 75756 },
      },
      reason:
        "Specimen summary `.x-cef-summary` is a bare tinted box with a red title and a bullet list, and its cell omits the Ecosystem field; the real summary is `inline-alert` (bordered, default-colour title), the real form keeps all four fields, the same 24px dialog gutters as above.",
      specSelector: ".x-cef-summary",
    },
    render: () => (
      <StaticDialog
        title="Add upstream"
        label="Add upstream with errors"
        fieldCount={4}
        submitLabel="Add upstream"
        validate={validateUpstream}
      >
        <UpstreamFields
          values={{ name: "npm public", url: "registry.npmjs.org" }}
        />
        <SubmitOnMount />
      </StaticDialog>
    ),
  },
  {
    id: "dialog-guard",
    label: "dirty dialog: guard strip inside, no second dialog",
    widths: WIDTHS,
    mask: MASK,
    knownSpecDefect: {
      pixels: 80424,
      allowSizeMismatch: true,
      pixelsByCase: {
        dark: { "1280": 80424, "360": 71625, "840": 78605 },
        light: { "1280": 70981, "360": 57704, "840": 69438 },
      },
      reason:
        "Specimen guard is a full-width footer band (`--verdict-quarantine-bg`, warn glyph, 'Discard your changes?', Keep editing then Discard changes danger); the real guard is `form-layout`'s `FormLayoutGuard` (bordered card, 'Discard changes?', description, Discard changes then Keep editing primary), plus the 24px gutters and Required text.",
      specSelector: ".x-cef-guard-row",
    },
    render: () => (
      <StaticDialog
        title="Create token"
        label="Create token"
        fieldCount={3}
        submitLabel="Create token"
      >
        <TokenFields values={{ name: "ci" }} />
        <TypeOnMount name="name" value="ci-platform" />
        <GuardOnDirty />
      </StaticDialog>
    ),
  },
  {
    id: "page-tenant-settings",
    label: "page form: 6 or more fields (Tenant settings), sticky action bar",
    widths: WIDTHS,
    mask: MASK,
    knownSpecDefect: {
      pixels: 256260,
      allowSizeMismatch: true,
      pixelsByCase: {
        dark: { "1280": 256036, "360": 140134, "840": 225007 },
        light: { "1280": 256260, "360": 139791, "840": 225364 },
      },
      reason:
        "Specimen page cell has no scope chip (contract CEF-08 requires one), a bordered radius action bar with 'Discard changes' (contract: a top-bordered bar with Cancel), `.x-cef-pair` 1fr 1fr with 24px gap against form-layout's row, a Panel header 48px and a Required-less label; the real pattern follows the contract.",
      specSelector: ".x-cef-page, .x-cef-bar",
    },
    render: () => (
      // Scaffold: the specimen cell spans the stage (`grid-column: 1 / -1`), the harness cell shrinks to fit.
      <StickyScope className="w-full">
        <CreateEditPage
          aria-label="Tenant settings"
          fieldCount={7}
          scope="Tenant platform-team"
          submitLabel="Save changes"
          mode={{ kind: "edit" }}
          onSubmit={ok}
          onCancel={noop}
          onSuccess={noop}
        >
          <TenantPanels />
          <TypeOnMount name="tenantName" value="platform-team-2" />
        </CreateEditPage>
      </StickyScope>
    ),
  },
]);

// The specimen has four cells; these have none, so they are `visual: false` (browser cases in
// e2e/components/create-edit-form.spec.ts).
const extraStates = defineStates([
  {
    id: "static-pristine",
    label: "static: pristine",
    visual: false,
    render: () => <StaticState />,
  },
  {
    id: "static-dirty",
    label: "static: dirty",
    visual: false,
    render: () => (
      <StaticState>
        <TypeOnMount name="name" value="npmjs" />
      </StaticState>
    ),
  },
  {
    id: "static-field-error",
    label: "static: field error",
    visual: false,
    render: () => (
      <StaticState invalid>
        <TypeOnMount name="name" value="npm public" />
        <BlurOnMount name="name" />
      </StaticState>
    ),
  },
  {
    id: "static-summary",
    label: "static: summary",
    visual: false,
    render: () => <StaticState submit />,
  },
  {
    id: "static-submitting",
    label: "static: submitting",
    visual: false,
    render: () => (
      <StaticState onSubmit={never}>
        <TypeOnMount name="name" value="npmjs" />
        <SubmitOnMount />
      </StaticState>
    ),
  },
  {
    id: "static-server-error",
    label: "static: server error",
    visual: false,
    render: () => (
      <StaticState onSubmit={conflict}>
        <TypeOnMount name="name" value="npmjs" />
        <SubmitOnMount />
      </StaticState>
    ),
  },
  {
    id: "live-add-upstream",
    label: "live: Add upstream from its trigger",
    visual: false,
    render: () => <LiveAddUpstream />,
  },
  {
    id: "live-five-fields",
    label: "live: Add upstream with 5 fields",
    visual: false,
    render: () => <LiveAddUpstream five />,
  },
  {
    id: "live-dirty-token",
    label: "live: Create token, dirty guard",
    visual: false,
    render: () => <LiveDirtyToken />,
  },
  {
    id: "live-tenant-page",
    label: "live: Tenant settings page with a router adapter",
    visual: false,
    render: () => <LiveTenantPage />,
  },
]);

export const states = defineStates([...visualStates, ...extraStates]);
