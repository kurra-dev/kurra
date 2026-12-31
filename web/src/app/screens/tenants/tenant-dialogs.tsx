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
  useRestoreOrgTenant,
} from "../../lib/queries/org-tenants";
import type { Tenant } from "../../lib/types-shell";
import {
  DEFAULT_GRANT_ROLE,
  GRANT_ROLES,
  NAME_MAX,
  SLUG_MAX,
  isGrantRole,
  validateName,
  validateSlug,
  type GrantCandidate,
  type SlugProblem,
} from "./tenants-model";
import { useTenantsMessages, type TenantsMessages } from "./tenants.messages";

const text = (v: FormDataEntryValue | null) => (typeof v === "string" ? v : "");

const nameProblem = (t: TenantsMessages, p: "required" | "too-long") =>
  p === "required" ? t.nameRequired : t.nameTooLong(NAME_MAX);

const slugProblem = (t: TenantsMessages, p: SlugProblem) =>
  p === "invalid" ? t.slugInvalid : t.slugTooLong(SLUG_MAX);

const NO_ROLE = "none";

/** "Add me as": the person's own account in the tenant, offered only with the roles they may grant. */
function AddMeField({
  roles,
  value,
  onChange,
}: {
  roles: readonly string[];
  value: string;
  onChange: (role: string) => void;
}) {
  const t = useTenantsMessages();
  return (
    <CreateEditField name="creator">
      <FieldLabel>{t.addMeLabel}</FieldLabel>
      <Select
        name="creator"
        value={value}
        onValueChange={(v) => {
          if (v) onChange(v);
        }}
      >
        <SelectTrigger />
        <SelectContent>
          <SelectItem value={NO_ROLE}>{t.addMeNone}</SelectItem>
          {roles.map((r) => (
            <SelectItem key={r} value={r}>
              {t.roleName(r)}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      <FieldDescription>{t.addMeHelp}</FieldDescription>
    </CreateEditField>
  );
}

export interface AddTenantDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  orgId: string;
  orgName: string;
  /** The roles the person may add themselves with; empty hides the field (roles not readable). */
  grantable: readonly string[];
  /** Single sign-on's rules decide tenant access, so nobody can be given access by hand. */
  ssoDecides?: boolean;
  /** The new tenant, after the dialog has closed. */
  onCreated: (created: Tenant) => void;
}

/**
 * Add: the name, an optional slug (the server derives one from the name without it), and the person's own role in it.
 * The new tenant starts empty unless the person chose a role.
 */
export function AddTenantDialog({
  open,
  onOpenChange,
  orgId,
  orgName,
  grantable,
  ssoDecides = false,
  onCreated,
}: AddTenantDialogProps) {
  const t = useTenantsMessages();
  const errorCopy = useApiErrorCopy();
  const create = useCreateOrgTenant(orgId);
  const created = useRef<Tenant | null>(null);
  const [role, setRole] = useState(NO_ROLE);
  const withRole = grantable.length > 0;

  const validate = (values: FormData): FormErrors => {
    const errors: Record<string, ReactNode> = {};
    const problem = validateName(text(values.get("name")));
    if (problem) errors.name = nameProblem(t, problem);
    const slugIssue = validateSlug(text(values.get("slug")));
    if (slugIssue) errors.slug = slugProblem(t, slugIssue);
    return errors;
  };

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    const name = text(values.get("name")).trim();
    const slug = text(values.get("slug")).trim();
    try {
      const row = await create.mutateAsync({
        name,
        ...(slug ? { slug } : {}),
        ...(withRole && role !== NO_ROLE ? { grant_creator: role } : {}),
      });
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
          error: {
            message: failed(
              error.message.includes("member limit")
                ? errorCopy(error).reason
                : t.limitReachedServer,
            ),
          },
        };
      if (error instanceof APIError && error.status === 409) {
        // The server's slug message names the deleted tenant that holds it, when there is one.
        const held = error.details?.find((d) => d.field === "slug")?.message;
        return {
          ok: false,
          error: {
            message: failed(held || t.addSlugTaken),
            ...(slug && held ? { fields: { slug: held } } : {}),
          },
        };
      }
      if (error instanceof APIError && error.status === 422) {
        const field = error.details?.[0]?.field;
        return {
          ok: false,
          error: {
            message: failed(errorCopy(error).reason),
            ...(field === "name"
              ? { fields: { name: nameProblem(t, "required") } }
              : field === "slug"
                ? { fields: { slug: t.slugInvalid } }
                : {}),
          },
        };
      }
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
      description={ssoDecides ? t.addDescriptionSso : t.addDescription}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      fieldCount={withRole ? 3 : 2}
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
      <CreateEditField name="slug">
        <FieldLabel>{t.slugLabel}</FieldLabel>
        <TextInput name="slug" autoComplete="off" inputMode="text" />
        <FieldDescription>{t.slugHelp}</FieldDescription>
      </CreateEditField>
      {withRole ? (
        <AddMeField roles={grantable} value={role} onChange={setRole} />
      ) : null}
    </CreateEditDialog>
  );
}

export interface RestoreTenantDialogProps {
  tenant: Tenant;
  orgId: string;
  orgName: string;
  grantable: readonly string[];
  onClose: () => void;
  onRestored: (restored: Tenant) => void;
}

/** Restore: brings a removed tenant back with no access (tokens stay revoked, members are removed); optionally adds the person. */
export function RestoreTenantDialog({
  tenant,
  orgId,
  orgName,
  grantable,
  onClose,
  onRestored,
}: RestoreTenantDialogProps) {
  const t = useTenantsMessages();
  const errorCopy = useApiErrorCopy();
  const restore = useRestoreOrgTenant(orgId);
  const done = useRef<Tenant | null>(null);
  const [role, setRole] = useState(NO_ROLE);
  const withRole = grantable.length > 0;

  const onSubmit = async (): Promise<CreateEditResult> => {
    try {
      const row = await restore.mutateAsync({
        tenantId: tenant.id,
        ...(withRole && role !== NO_ROLE ? { grantCreator: role } : {}),
      });
      done.current = row;
      return { ok: true, message: t.restored(row.name) };
    } catch (error) {
      const reason =
        error instanceof APIError && error.status === 404
          ? t.restoreGone
          : error instanceof APIError && error.status === 409
            ? t.restorePurging
            : error instanceof APIError && error.code === "quota_exceeded"
              ? t.restoreAtLimit
              : errorCopy(error).reason;
      return {
        ok: false,
        error: {
          message: (
            <>
              {t.restoreFailed} {reason}
            </>
          ),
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
      title={t.restoreTitle(tenant.name)}
      description={t.restoreDescription}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      fieldCount={withRole ? 1 : 0}
      submitLabel={t.restoreSubmit}
      validate={() => ({})}
      onSubmit={onSubmit}
      onSuccess={() => {
        if (done.current) onRestored(done.current);
      }}
      size="lg"
    >
      {withRole ? (
        <AddMeField roles={grantable} value={role} onChange={setRole} />
      ) : null}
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
