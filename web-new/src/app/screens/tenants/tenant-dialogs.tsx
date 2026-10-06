import { useRef, useState, type ReactNode } from "react";

import { Chip } from "@/components/chip-scoped-label";
import {
  Combobox,
  ComboboxContent,
  ComboboxField,
  ComboboxInput,
  ComboboxItem,
} from "@/components/combobox";
import {
  CreateEditDialog,
  CreateEditField,
  type CreateEditResult,
  type FormErrors,
} from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { Spinner } from "@/components/loading-indicator";
import { Radio, RadioGroup } from "@/components/radio";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { TextInput } from "@/components/text-input";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import {
  useCreateOrgTenant,
  useGrantTenantAccess,
  useRenameOrgTenant,
} from "../../lib/queries/org-tenants";
import type { Tenant } from "../../lib/types-shell";
import {
  DEFAULT_GRANT_ROLE,
  GRANT_ROLES,
  NAME_MAX,
  deriveSlug,
  isGrantRole,
  validateName,
  type GrantCandidate,
} from "./tenants-model";
import { useTenantsMessages, type TenantsMessages } from "./tenants.messages";

const text = (v: FormDataEntryValue | null) => (typeof v === "string" ? v : "");

const nameProblem = (t: TenantsMessages, p: "required" | "too-long") =>
  p === "required" ? t.nameRequired : t.nameTooLong(NAME_MAX);

export interface AddTenantDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  orgId: string;
  orgName: string;
  /** The new tenant, after the dialog has closed. */
  onCreated: (created: Tenant) => void;
}

/** Add: the name alone. The slug is derived (the server derives nothing), and the new tenant starts empty. */
export function AddTenantDialog({
  open,
  onOpenChange,
  orgId,
  orgName,
  onCreated,
}: AddTenantDialogProps) {
  const t = useTenantsMessages();
  const errorCopy = useApiErrorCopy();
  const create = useCreateOrgTenant(orgId);
  const created = useRef<Tenant | null>(null);

  const validate = (values: FormData): FormErrors => {
    const problem = validateName(text(values.get("name")));
    return problem ? { name: nameProblem(t, problem) } : {};
  };

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    const name = text(values.get("name")).trim();
    try {
      const row = await create.mutateAsync({ name, slug: deriveSlug(name) });
      created.current = row;
      return { ok: true, message: t.added(row.name) };
    } catch (error) {
      const failed = (reason: string) => (
        <>
          {t.addFailed} {reason}
        </>
      );
      if (error instanceof APIError && error.code === "quota_exceeded")
        return {
          ok: false,
          error: { message: failed(t.limitReachedServer) },
        };
      return {
        ok: false,
        error: { message: failed(errorCopy(error).reason) },
      };
    }
  };

  return (
    <CreateEditDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t.addTitle}
      description={t.addDescription}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      fieldCount={1}
      submitLabel={t.addSubmit}
      validate={validate}
      onSubmit={onSubmit}
      onSuccess={() => {
        if (created.current) onCreated(created.current);
      }}
      size="lg"
    >
      <CreateEditField name="name" required>
        <FieldLabel>{t.nameLabel}</FieldLabel>
        <TextInput name="name" autoComplete="off" inputMode="text" />
        <FieldDescription>{t.nameHelp}</FieldDescription>
      </CreateEditField>
    </CreateEditDialog>
  );
}

export interface RenameTenantDialogProps {
  tenant: Tenant;
  orgId: string;
  orgName: string;
  onClose: () => void;
  onSaved: () => void;
}

/** Rename: the name alone; the slug never changes. */
export function RenameTenantDialog({
  tenant,
  orgId,
  orgName,
  onClose,
  onSaved,
}: RenameTenantDialogProps) {
  const t = useTenantsMessages();
  const errorCopy = useApiErrorCopy();
  const rename = useRenameOrgTenant(orgId);

  const validate = (values: FormData): FormErrors => {
    const name = text(values.get("name"));
    const problem = validateName(name);
    if (problem) return { name: nameProblem(t, problem) };
    if (name.trim() === tenant.name) return { name: t.renameNothing };
    return {};
  };

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    const name = text(values.get("name")).trim();
    try {
      const row = await rename.mutateAsync({ tenantId: tenant.id, name });
      return { ok: true, message: t.renamed(row.name) };
    } catch (error) {
      const reason =
        error instanceof APIError && error.status === 404
          ? t.gone
          : errorCopy(error).reason;
      return {
        ok: false,
        error: {
          message: (
            <>
              {t.renameFailed} {reason}
            </>
          ),
          ...(error instanceof APIError && error.status === 422
            ? { fields: { name: nameProblem(t, "required") } }
            : {}),
        },
      };
    }
  };

  return (
    <CreateEditDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      mode={{ kind: "edit" }}
      title={t.renameTitle(tenant.name)}
      description={t.renameDescription}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      fieldCount={1}
      submitLabel={t.renameSubmit}
      validate={validate}
      onSubmit={onSubmit}
      onSuccess={onSaved}
      size="lg"
    >
      <CreateEditField name="name" required>
        <FieldLabel>{t.nameLabel}</FieldLabel>
        <TextInput
          name="name"
          defaultValue={tenant.name}
          autoComplete="off"
          inputMode="text"
        />
        <FieldDescription>{t.nameHelp}</FieldDescription>
      </CreateEditField>
    </CreateEditDialog>
  );
}

// The design system's sizes: radios for up to 4 options (RAD-01), a select for 5 to 12 (SEL-01), a searchable
// combobox above that (CMB-01).
const SELECT_FROM = 5;
const COMBOBOX_FROM = 12;

function PersonPicker({
  candidates,
  loading,
  value,
  onChange,
}: {
  candidates: readonly GrantCandidate[];
  loading: boolean;
  value: string | null;
  onChange: (email: string | null) => void;
}) {
  const t = useTenantsMessages();
  if (loading) return <Spinner label={t.loadingPeople} />;
  if (candidates.length === 0)
    return <p className="m-0 text-small text-fg-muted">{t.noCandidates}</p>;
  if (candidates.length > COMBOBOX_FROM) {
    return (
      <Combobox
        fieldName={t.personLabel}
        name="person"
        value={value}
        total={candidates.length}
        onValueChange={onChange}
      >
        <ComboboxField>
          <ComboboxInput aria-label={t.personLabel} />
        </ComboboxField>
        <ComboboxContent>
          {candidates.map((c) => (
            <ComboboxItem
              key={c.email}
              value={c.email}
              label={c.email}
              keywords={c.tenants}
            />
          ))}
        </ComboboxContent>
      </Combobox>
    );
  }
  if (candidates.length < SELECT_FROM) {
    return (
      <RadioGroup
        aria-label={t.personLabel}
        name="person"
        value={value}
        onValueChange={onChange}
      >
        {candidates.map((c) => (
          <Radio key={c.email} value={c.email}>
            {c.email}
          </Radio>
        ))}
      </RadioGroup>
    );
  }
  return (
    <Select name="person" value={value} onValueChange={onChange}>
      <SelectTrigger />
      <SelectContent>
        {candidates.map((c) => (
          <SelectItem key={c.email} value={c.email}>
            {c.email}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

export interface GrantAccessDialogProps {
  tenant: Tenant;
  orgId: string;
  orgName: string;
  candidates: readonly GrantCandidate[];
  /** The organization's people are still loading. */
  peopleLoading: boolean;
  onClose: () => void;
  onGranted: () => void;
}

/** Give access: an organization member without an account in the tenant, and their role there (two fields). */
export function GrantAccessDialog({
  tenant,
  orgId,
  orgName,
  candidates,
  peopleLoading,
  onClose,
  onGranted,
}: GrantAccessDialogProps) {
  const t = useTenantsMessages();
  const errorCopy = useApiErrorCopy();
  const grant = useGrantTenantAccess(orgId);
  const [email, setEmail] = useState<string | null>(null);
  const [role, setRole] = useState<string>(DEFAULT_GRANT_ROLE);

  const validate = (): FormErrors => {
    const errors: Record<string, ReactNode> = {};
    if (!email) errors.person = t.personRequired;
    if (!isGrantRole(role)) errors.role = t.roleRequired;
    return errors;
  };

  const onSubmit = async (): Promise<CreateEditResult> => {
    if (!email)
      return {
        ok: false,
        error: { message: `${t.grantFailed} ${t.personRequired}` },
      };
    try {
      await grant.mutateAsync({ tenantId: tenant.id, email, role });
      return {
        ok: true,
        message: t.granted(email, t.roleName(role), tenant.name),
      };
    } catch (error) {
      const failed = (reason: string) => (
        <>
          {t.grantFailed} {reason}
        </>
      );
      if (error instanceof APIError && error.status === 404)
        return { ok: false, error: { message: failed(t.gone) } };
      if (error instanceof APIError && error.status === 422) {
        const field = error.details?.[0]?.field;
        const fields: Record<string, ReactNode> =
          field === "email"
            ? { person: t.grantBadEmail }
            : field === "role"
              ? { role: t.grantBadRole }
              : {};
        return {
          ok: false,
          error: {
            message: failed(errorCopy(error).reason),
            ...(Object.keys(fields).length ? { fields } : {}),
          },
        };
      }
      return { ok: false, error: { message: failed(errorCopy(error).reason) } };
    }
  };

  return (
    <CreateEditDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.grantTitle(tenant.name)}
      description={t.grantDescription}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      fieldCount={2}
      submitLabel={t.grantSubmit}
      validate={validate}
      onSubmit={onSubmit}
      onSuccess={onGranted}
      size="lg"
    >
      <CreateEditField
        name="person"
        required
        {...(candidates.length > 0 && candidates.length < SELECT_FROM
          ? { variant: "group" }
          : {})}
      >
        <FieldLabel>{t.personLabel}</FieldLabel>
        <PersonPicker
          candidates={candidates}
          loading={peopleLoading}
          value={email}
          onChange={setEmail}
        />
        <FieldDescription>{t.personHelp}</FieldDescription>
      </CreateEditField>
      <CreateEditField name="role" required>
        <FieldLabel>{t.roleLabel}</FieldLabel>
        <Select
          name="role"
          value={role}
          onValueChange={(v) => {
            if (v) setRole(v);
          }}
        >
          <SelectTrigger />
          <SelectContent>
            {GRANT_ROLES.map((r) => (
              <SelectItem key={r} value={r}>
                {t.roleName(r)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <FieldDescription>{t.roleHelp}</FieldDescription>
      </CreateEditField>
    </CreateEditDialog>
  );
}
