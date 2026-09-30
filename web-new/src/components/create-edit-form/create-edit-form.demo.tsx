import { useEffect, useRef } from "react";

import { Field, FieldDescription, FieldLabel } from "@/components/field";
import {
  FormLayoutRow,
  useFormGuard,
  useFormSubmit,
} from "@/components/form-layout";
import { Panel, PanelBody, PanelHeader, PanelTitle } from "@/components/panel";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { TextInput } from "@/components/text-input";
import { Textarea } from "@/components/textarea";

import { CreateEditField } from "./create-edit-form";
import { useCreateEditForm } from "./create-edit-form.context";
import type { FormErrors } from "./create-edit-form.logic";

// Realistic console forms shared by the states, the unit tests and the browser cases.

export function UpstreamFields({
  values,
}: {
  values?: {
    ecosystem?: string;
    name?: string;
    url?: string;
    credential?: string;
  };
}) {
  const v = { ecosystem: "npm", name: "", url: "", ...values };
  return (
    <>
      <CreateEditField name="ecosystem" required>
        <FieldLabel>Ecosystem</FieldLabel>
        <Select name="ecosystem" defaultValue={v.ecosystem}>
          <SelectTrigger />
          <SelectContent>
            <SelectItem value="npm">npm</SelectItem>
            <SelectItem value="pypi">PyPI</SelectItem>
            <SelectItem value="maven">Maven</SelectItem>
            <SelectItem value="go">Go</SelectItem>
            <SelectItem value="cargo">Cargo</SelectItem>
          </SelectContent>
        </Select>
      </CreateEditField>
      <CreateEditField name="name" required>
        <FieldLabel>Name</FieldLabel>
        <TextInput
          name="name"
          identifier
          autoComplete="off"
          inputMode="text"
          defaultValue={v.name}
        />
        <FieldDescription>
          Lowercase letters, numbers and hyphens.
        </FieldDescription>
      </CreateEditField>
      <CreateEditField name="url" required>
        <FieldLabel>Upstream URL</FieldLabel>
        <TextInput
          name="url"
          identifier
          autoComplete="off"
          inputMode="url"
          defaultValue={v.url}
        />
      </CreateEditField>
      <CreateEditField name="credential" required>
        <FieldLabel>Credential</FieldLabel>
        <Select name="credential" defaultValue={v.credential}>
          <SelectTrigger placeholder="Select a credential" />
          <SelectContent>
            <SelectItem value="npmjs-readonly">npmjs-readonly</SelectItem>
            <SelectItem value="pypi-readonly">pypi-readonly</SelectItem>
          </SelectContent>
        </Select>
        <FieldDescription>
          Kurra fetches from the upstream with this credential.
        </FieldDescription>
      </CreateEditField>
    </>
  );
}

export function validateUpstream(values: FormData): FormErrors {
  const errors: Record<string, string> = {};
  const name = String(values.get("name") ?? "");
  const url = String(values.get("url") ?? "");
  if (!name) errors.name = "Enter a name. Try npmjs.";
  else if (/\s/.test(name))
    errors.name = "Name can't contain spaces. Try npm-public.";
  if (!url.startsWith("https://"))
    errors.url = "Enter a URL that starts with https://.";
  if (!values.get("credential")) errors.credential = "Choose a credential.";
  return errors;
}

export function TokenFields({
  values,
}: {
  values?: { name?: string; scope?: string; expiry?: string };
}) {
  const v = { name: "", scope: "packages:read", expiry: "90", ...values };
  return (
    <>
      <CreateEditField name="name" required>
        <FieldLabel>Name</FieldLabel>
        <TextInput
          name="name"
          identifier
          autoComplete="off"
          inputMode="text"
          defaultValue={v.name}
        />
      </CreateEditField>
      <CreateEditField name="scope" required>
        <FieldLabel>Scope</FieldLabel>
        <Select name="scope" defaultValue={v.scope}>
          <SelectTrigger />
          <SelectContent>
            <SelectItem value="packages:read">packages:read</SelectItem>
            <SelectItem value="packages:write">packages:write</SelectItem>
          </SelectContent>
        </Select>
      </CreateEditField>
      <CreateEditField name="expiry" optional>
        <FieldLabel>Expiry</FieldLabel>
        <Select name="expiry" defaultValue={v.expiry}>
          <SelectTrigger />
          <SelectContent>
            <SelectItem value="30">30 days</SelectItem>
            <SelectItem value="90">90 days</SelectItem>
            <SelectItem value="365">1 year</SelectItem>
          </SelectContent>
        </Select>
      </CreateEditField>
    </>
  );
}

// Tenant settings: 7 fields, so a page form (CEF-01).
export function TenantPanels() {
  return (
    <>
      <Panel>
        <PanelHeader>
          <PanelTitle>General</PanelTitle>
        </PanelHeader>
        <PanelBody className="grid gap-6">
          <FormLayoutRow>
            <CreateEditField name="tenantName" required>
              <FieldLabel>Tenant name</FieldLabel>
              <TextInput name="tenantName" defaultValue="platform-team" />
            </CreateEditField>
            <CreateEditField name="slug" required>
              <FieldLabel>Slug</FieldLabel>
              <TextInput
                name="slug"
                identifier
                autoComplete="off"
                inputMode="text"
                defaultValue="platform-team"
              />
            </CreateEditField>
          </FormLayoutRow>
          <Field optional>
            <FieldLabel>Description</FieldLabel>
            <Textarea
              name="description"
              defaultValue="Shared registries for the platform engineering team."
            />
          </Field>
        </PanelBody>
      </Panel>
      <Panel>
        <PanelHeader>
          <PanelTitle>Cache</PanelTitle>
        </PanelHeader>
        <PanelBody className="grid gap-6">
          <FormLayoutRow>
            <CreateEditField name="retention" required>
              <FieldLabel>Cache retention (days)</FieldLabel>
              <TextInput
                name="retention"
                identifier
                autoComplete="off"
                inputMode="numeric"
                defaultValue="30"
              />
            </CreateEditField>
            <CreateEditField name="bucket" required>
              <FieldLabel>Storage bucket</FieldLabel>
              <Select name="bucket" defaultValue="managed">
                <SelectTrigger />
                <SelectContent>
                  <SelectItem value="managed">Managed bucket</SelectItem>
                </SelectContent>
              </Select>
            </CreateEditField>
          </FormLayoutRow>
          <FormLayoutRow>
            <CreateEditField name="minAge" required>
              <FieldLabel>Minimum package age (days)</FieldLabel>
              <TextInput
                name="minAge"
                identifier
                autoComplete="off"
                inputMode="numeric"
                defaultValue="7"
              />
            </CreateEditField>
            <CreateEditField name="verdict" required>
              <FieldLabel>Default verdict</FieldLabel>
              <Select name="verdict" defaultValue="allowed">
                <SelectTrigger />
                <SelectContent>
                  <SelectItem value="allowed">Allowed</SelectItem>
                  <SelectItem value="quarantined">Quarantined</SelectItem>
                  <SelectItem value="blocked">Blocked</SelectItem>
                </SelectContent>
              </Select>
            </CreateEditField>
          </FormLayoutRow>
        </PanelBody>
      </Panel>
    </>
  );
}

// Scaffolds that drive a live form into a state a screenshot can show. They run inside the form (children).

/** Submits the form once on mount (a failed submit: summary, focus on the first invalid field). */
export function SubmitOnMount() {
  const submit = useFormSubmit();
  useEffect(() => {
    submit();
  }, [submit]);
  return null;
}

function setNative(input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(
    HTMLInputElement.prototype,
    "value",
  )?.set;
  setter?.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

/** Types into a named control after mount, so the form is really dirty. */
export function TypeOnMount({ name, value }: { name: string; value: string }) {
  const marker = useRef<HTMLSpanElement | null>(null);
  useEffect(() => {
    const form = marker.current?.closest("form");
    const input = form?.elements.namedItem(name);
    if (input instanceof HTMLInputElement) setNative(input, value);
  }, [name, value]);
  return <span ref={marker} hidden />;
}

/** Once the form is dirty, asks to leave (Cancel, Escape, scrim): the guard shows. */
export function GuardOnDirty() {
  const { dirty } = useCreateEditForm();
  const { requestCancel } = useFormGuard();
  const done = useRef(false);
  useEffect(() => {
    if (!dirty || done.current) return;
    done.current = true;
    requestCancel();
  }, [dirty, requestCancel]);
  return null;
}

/** Focuses a named control and then leaves it, so its blur validation has run (a touched field with an error). */
export function BlurOnMount({ name }: { name: string }) {
  const marker = useRef<HTMLSpanElement | null>(null);
  useEffect(() => {
    const form = marker.current?.closest("form");
    const input = form?.elements.namedItem(name);
    if (!(input instanceof HTMLInputElement)) return;
    // A later task: React restores a controlled value until the typed value has been committed.
    const id = window.setTimeout(() => {
      input.focus();
      input.blur();
    }, 50);
    return () => window.clearTimeout(id);
  }, [name]);
  return <span ref={marker} hidden />;
}

export function NotesField() {
  return (
    <CreateEditField name="notes" optional>
      <FieldLabel>Notes</FieldLabel>
      <TextInput name="notes" />
    </CreateEditField>
  );
}
