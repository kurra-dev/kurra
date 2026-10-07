import { useState, type ReactNode } from "react";

import { Chip } from "@/components/chip-scoped-label";
import {
  Combobox,
  ComboboxContent,
  ComboboxField,
  ComboboxInput,
  ComboboxItem,
} from "@/components/combobox";
import { ConfirmDialog } from "@/components/confirm-dialog";
import {
  CreateEditDialog,
  CreateEditField,
  type CreateEditResult,
  type FormErrors,
} from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";
import { Radio, RadioGroup } from "@/components/radio";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { useToast } from "@/components/toast";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import {
  useGrantOrgRole,
  useRemoveOrgMembership,
} from "../../lib/queries/org-members";
import { ORG_ROLES, type OrgRole } from "../../lib/types-org-members";
import {
  isOrgRole,
  LICENSED_ROLES,
  type GrantCandidate,
  type OrgMemberRow,
} from "./org-members-model";
import {
  useOrgMembersMessages,
  type OrgMembersMessages,
} from "./org-members.messages";

/** A server refusal of a grant or role change, on the field it names when there is one. */
function grantError(
  error: unknown,
  t: OrgMembersMessages,
  failed: (reason: string) => string,
  reasonOf: (error: unknown) => string,
): { message: ReactNode; fields?: FormErrors } {
  if (!(error instanceof APIError)) return { message: failed(reasonOf(error)) };
  const field = error.details?.[0]?.field;
  if (error.status === 409)
    return {
      message: failed(t.lastOwnerServer),
      fields: { role: t.lastOwnerServer },
    };
  if (error.status === 403 && field === "role")
    return {
      message: failed(t.roleNotLicensed),
      fields: { role: t.roleNotLicensed },
    };
  if (error.status === 403) return { message: failed(t.grantForbidden) };
  if (error.status === 422 && field === "user_id")
    return {
      message: failed(t.personNotInOrg),
      fields: { user: t.personNotInOrg },
    };
  return { message: failed(reasonOf(error)) };
}

/** The three organization roles, auditor and viewer unavailable (with the reason in view) when the plan lacks them. */
function RoleChoice({
  value,
  onChange,
  licensed,
}: {
  value: OrgRole | null;
  onChange: (role: OrgRole) => void;
  licensed: boolean;
}) {
  const t = useOrgMembersMessages();
  return (
    <CreateEditField name="role" variant="group" required>
      <FieldLabel>{t.roleLabel}</FieldLabel>
      <RadioGroup
        aria-label={t.roleLabel}
        name="role"
        value={value}
        onValueChange={(v) => {
          if (isOrgRole(v)) onChange(v);
        }}
      >
        {ORG_ROLES.map((role) => (
          <Radio
            key={role}
            value={role}
            description={t.roleDescriptions[role]}
            {...(!licensed && LICENSED_ROLES.includes(role)
              ? { unavailable: { reason: t.planLockedShort } }
              : {})}
          >
            {t.roleName(role)}
          </Radio>
        ))}
      </RadioGroup>
      {!licensed ? <FieldDescription>{t.planLocked}</FieldDescription> : null}
    </CreateEditField>
  );
}

// The design system's sizes: radios for up to 4 options (RAD-01), a select for 5 to 12 (SEL-01), a searchable
// combobox above that (CMB-01).
const SELECT_FROM = 5;
const COMBOBOX_FROM = 12;

/** One person by email: radios, a select or a searchable combobox, by how many there are. */
function PersonPicker({
  candidates,
  loading,
  value,
  onChange,
}: {
  candidates: readonly GrantCandidate[];
  loading: boolean;
  value: string | null;
  onChange: (userId: string | null) => void;
}) {
  const t = useOrgMembersMessages();
  if (loading) return <Spinner label={t.loadingPeople} />;
  if (candidates.length === 0)
    return <p className="m-0 text-small text-fg-muted">{t.noCandidates}</p>;
  if (candidates.length > COMBOBOX_FROM) {
    return (
      <Combobox
        fieldName={t.personLabel}
        name="user"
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
              key={c.userId}
              value={c.userId}
              label={c.email}
              secondary={
                c.tenants.length > 0 ? t.tenantList(c.tenants) : undefined
              }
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
        name="user"
        value={value}
        onValueChange={onChange}
      >
        {candidates.map((c) => (
          <Radio
            key={c.userId}
            value={c.userId}
            {...(c.tenants.length > 0
              ? { description: t.tenantList(c.tenants) }
              : {})}
          >
            {c.email}
          </Radio>
        ))}
      </RadioGroup>
    );
  }
  return (
    <Select name="user" value={value} onValueChange={onChange}>
      <SelectTrigger />
      <SelectContent>
        {candidates.map((c) => (
          <SelectItem key={c.userId} value={c.userId}>
            {c.email}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

export interface GrantRoleDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  orgId: string;
  orgName: string;
  candidates: readonly GrantCandidate[];
  /** The organization's people are still loading. */
  peopleLoading: boolean;
  /** The plan includes auditor and viewer (advanced RBAC). Unknown counts as licensed: the server decides. */
  licensed: boolean;
}

/** Grant: pick a person without an organization role, then the role (least access first when the plan allows it). */
export function GrantRoleDialog({
  open,
  onOpenChange,
  orgId,
  orgName,
  candidates,
  peopleLoading,
  licensed,
}: GrantRoleDialogProps) {
  const t = useOrgMembersMessages();
  const apiCopy = useApiErrorCopy();
  const grant = useGrantOrgRole(orgId);
  const [userId, setUserId] = useState<string | null>(null);
  const [picked, setRole] = useState<OrgRole | null>(null);
  // Least access by default; a role the plan lacks (known only once the plan loads) is never the value.
  const wanted = picked ?? (licensed ? "viewer" : null);
  const role =
    wanted && (licensed || !LICENSED_ROLES.includes(wanted)) ? wanted : null;

  const validate = (): FormErrors => {
    const errors: Record<string, ReactNode> = {};
    if (!userId) errors.user = t.personRequired;
    if (!role) errors.role = t.roleRequired;
    return errors;
  };

  const onSubmit = async (): Promise<CreateEditResult> => {
    const person = candidates.find((c) => c.userId === userId);
    if (!userId || !role || !person)
      return { ok: false, error: { message: t.grantFailed(t.personRequired) } };
    try {
      await grant.mutateAsync({ user_id: userId, role });
      return { ok: true, message: t.granted(person.email, t.roleName(role)) };
    } catch (error) {
      return {
        ok: false,
        error: grantError(error, t, t.grantFailed, (e) => apiCopy(e).reason),
      };
    }
  };

  return (
    <CreateEditDialog
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          setUserId(null);
          setRole(null);
        }
        onOpenChange(next);
      }}
      title={t.grantTitle}
      description={t.grantDescription}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      fieldCount={2}
      submitLabel={t.grantSubmit}
      validate={validate}
      onSubmit={onSubmit}
      size="lg"
    >
      <CreateEditField
        name="user"
        required
        {...(candidates.length > 0 && candidates.length < SELECT_FROM
          ? { variant: "group" }
          : {})}
      >
        <FieldLabel>{t.personLabel}</FieldLabel>
        <PersonPicker
          candidates={candidates}
          loading={peopleLoading}
          value={userId}
          onChange={setUserId}
        />
        <FieldDescription>{t.personHelp}</FieldDescription>
      </CreateEditField>
      <RoleChoice value={role} onChange={setRole} licensed={licensed} />
    </CreateEditDialog>
  );
}

export interface ChangeOrgRoleDialogProps {
  row: OrgMemberRow;
  orgId: string;
  orgName: string;
  licensed: boolean;
  /** The row is the only owner: any other role is refused before sending. */
  lastOwner: boolean;
  /** The row is the signed-in person. */
  self: boolean;
  onClose: () => void;
}

/** Change role: the role choice alone, the current role stated; the last owner can't be demoted. */
export function ChangeOrgRoleDialog({
  row,
  orgId,
  orgName,
  licensed,
  lastOwner,
  self,
  onClose,
}: ChangeOrgRoleDialogProps) {
  const t = useOrgMembersMessages();
  const apiCopy = useApiErrorCopy();
  const grant = useGrantOrgRole(orgId);
  const [role, setRole] = useState<OrgRole>(row.role);
  const who = row.email ?? row.id;

  const validate = (): FormErrors => {
    if (role === row.role) return { role: t.roleUnchanged };
    if (lastOwner) return { role: t.lastOwner(who) };
    return {};
  };

  const onSubmit = async (): Promise<CreateEditResult> => {
    try {
      await grant.mutateAsync({ user_id: row.id, role });
      return { ok: true, message: t.changed(who, t.roleName(role)) };
    } catch (error) {
      return {
        ok: false,
        error: grantError(error, t, t.changeFailed, (e) => apiCopy(e).reason),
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
      title={t.changeTitle(who)}
      description={t.changeDescription}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      fieldCount={1}
      submitLabel={t.changeSubmit}
      validate={validate}
      onSubmit={onSubmit}
      size="lg"
    >
      <p className="m-0 text-body text-fg-muted">
        {t.currentRole(t.roleName(row.role))}
      </p>
      <RoleChoice value={role} onChange={setRole} licensed={licensed} />
      {lastOwner ? (
        <InlineAlert tone="warning" insertion="dynamic">
          {t.lastOwner(who)}
        </InlineAlert>
      ) : self && row.role === "owner" ? (
        <InlineAlert tone="warning" insertion="dynamic">
          {t.selfDemote}
        </InlineAlert>
      ) : null}
    </CreateEditDialog>
  );
}

export interface RemoveOrgRoleDialogProps {
  row: OrgMemberRow;
  orgId: string;
  orgName: string;
  self: boolean;
  onClose: () => void;
}

/** Remove: the effect and that tenant access stays; an owner's removal is typed, the others one click. */
export function RemoveOrgRoleDialog({
  row,
  orgId,
  orgName,
  self,
  onClose,
}: RemoveOrgRoleDialogProps) {
  const t = useOrgMembersMessages();
  const apiCopy = useApiErrorCopy();
  const toast = useToast();
  const remove = useRemoveOrgMembership(orgId);
  const [error, setError] = useState<ReactNode>(null);
  const who = row.email ?? row.id;
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.removeTitle(who)}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      effect={t.removeEffect(who, t.roleName(row.role))}
      consequences={[
        t.removeTenantsKept,
        ...(self ? [t.removeSelf] : []),
        t.removeUndo,
        t.recordedInAudit,
      ]}
      confirmLabel={t.removeConfirm}
      target={{ kind: "single", name: who }}
      {...(row.role === "owner"
        ? { typed: "always" as const, showMatchStatus: false }
        : {})}
      impact={{
        tenantCount: 0,
        cachedItemCount: 0,
        credentialLastUsedAt: null,
      }}
      error={
        error ? (
          <InlineAlert tone="error" insertion="dynamic">
            {error}
          </InlineAlert>
        ) : null
      }
      onError={(e) =>
        setError(
          t.removeFailed(
            e instanceof APIError && e.status === 409
              ? t.lastOwnerServer
              : e instanceof APIError && e.status === 404
                ? t.removeGone
                : e instanceof APIError && e.status === 403
                  ? t.grantForbidden
                  : apiCopy(e).reason,
          ),
        )
      }
      onConfirm={async () => {
        await remove.mutateAsync(row.id);
        toast.success(t.removed(who));
        onClose();
      }}
    />
  );
}
