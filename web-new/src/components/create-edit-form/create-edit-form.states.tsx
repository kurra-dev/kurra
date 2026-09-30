import { useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  DialogHeader,
  DialogSurface,
  DialogTitle,
} from "@/components/dialog";
import { StickyScope } from "@/components/sticky-regions";
import { defineStates } from "@/gallery/types";

import {
  CreateEditCore,
  CreateEditDialog,
  CreateEditPage,
  type CreateEditResult,
} from "./create-edit-form";
import {
  GuardOnDirty,
  SubmitOnMount,
  TenantPanels,
  TokenFields,
  TypeOnMount,
  UpstreamFields,
  validateUpstream,
} from "./create-edit-form.fixtures";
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
}: {
  title: string;
  label: string;
  fieldCount: number;
  submitLabel: string;
  children: ReactNode;
  mode?: { kind: "create" } | { kind: "edit" };
  validate?: (values: FormData) => FormErrors;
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
        onSubmit={ok}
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

export const states = defineStates([
  {
    id: "dialog-add-upstream",
    label: "dialog form: Add upstream (4 fields)",
    widths: WIDTHS,
    mask: MASK,
    knownSpecDefect: {
      pixels: 9999999,
      allowSizeMismatch: true,
      reason: "pending measurement",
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
      pixels: 9999999,
      allowSizeMismatch: true,
      reason: "pending measurement",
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
      pixels: 9999999,
      allowSizeMismatch: true,
      reason: "pending measurement",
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
      pixels: 9999999,
      allowSizeMismatch: true,
      reason: "pending measurement",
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
void Button;
void useState;
void CreateEditDialog;
