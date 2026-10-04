import { useRef, useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Checkbox } from "@/components/checkbox";
import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import {
  CreateEditDialog,
  CreateEditField,
  type CreateEditResult,
  type FormErrors,
} from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import { SegmentedControl } from "@/components/segmented-control";
import { TextInput } from "@/components/text-input";
import { useToast } from "@/components/toast";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import {
  RoleNotSetError,
  useAddMemberByEmail,
  useCreateMemberInvite,
  useRemoveMember,
  useRevokeMemberInvite,
  useRevokeMemberSessions,
  useSetMemberRole,
} from "../../lib/queries/members";
import type { MemberInvite, TenantUser } from "../../lib/types-members";
import {
  BASELINE_ROLE,
  detailKeys,
  EMAIL_MAX,
  isSoleAdmin,
  normalizeLogin,
  sameEmail,
  validateEmail,
  validateLogin,
  withCurrentRole,
  type RoleOption,
} from "./members-model";
import type { AddMode } from "./members-state";
import { useMembersMessages, type MembersMessages } from "./members.messages";
import { RolePicker } from "./role-picker";

const text = (v: FormDataEntryValue | null) => (typeof v === "string" ? v : "");

/** Permission keys in code font, one per item, after a message that names them. */
function KeyList({ keys }: { keys: readonly string[] }) {
  return (
    <ul className="m-0 mt-1 flex list-none flex-wrap gap-x-3 gap-y-1 p-0">
      {keys.map((k) => (
        <li key={k}>
          <code className="text-mono">{k}</code>
        </li>
      ))}
    </ul>
  );
}

/** A message that ends by naming permission keys, followed by the keys. */
function withKeys(message: string, keys: readonly string[]): ReactNode {
  return keys.length === 0 ? (
    message
  ) : (
    <>
      {message}
      <KeyList keys={keys} />
    </>
  );
}

/** A server refusal on the field it names, or a form-level message. */
function addError(
  error: unknown,
  mode: AddMode,
  t: MembersMessages,
  reasonOf: (error: unknown) => string,
): { message: ReactNode; fields?: FormErrors } {
  if (!(error instanceof APIError))
    return { message: t.addFailed(reasonOf(error)) };
  if (error.status === 409)
    return {
      message: t.addFailed(reasonOf(error)),
      fields:
        mode === "email"
          ? { email: t.alreadyMember }
          : { github: t.alreadyInvited },
    };
  if (error.status === 403 && error.code === "quota_exceeded")
    return { message: t.quotaExceeded };
  if (error.status === 403 && error.code === "permission_escalation") {
    const keys = detailKeys(error.details);
    return {
      message: withKeys(t.escalationGrant(keys.length), keys),
      fields: { role: t.roleBeyondYou },
    };
  }
  if (error.status === 403) return { message: t.addForbidden };
  if (error.status === 422 && error.details?.length) {
    const fields: Record<string, ReactNode> = {};
    for (const d of error.details) {
      if (d.field === "role") fields.role = t.roleInvalid;
      else if (d.field === "github_login") fields.github = t.githubInvalid;
      else if (d.field === "email")
        fields.email = mode === "email" ? t.emailRequired : t.emailInvalid;
    }
    return {
      message: t.addFailed(reasonOf(error)),
      ...(Object.keys(fields).length ? { fields } : {}),
    };
  }
  return { message: t.addFailed(reasonOf(error)) };
}

export interface AddMemberDialogProps {
  open: boolean;
  mode: AddMode;
  onModeChange: (mode: AddMode) => void;
  onOpenChange: (open: boolean) => void;
  tenantId: string;
  tenantName: string;
  roles: readonly RoleOption[];
  /** The members and pending invites known so far, to refuse a duplicate before the server does. */
  members: readonly TenantUser[];
  invites: readonly MemberInvite[];
  /** A newer server takes the role in the create call and enforces the rules itself. */
  enhanced?: boolean;
  /** The member just created by email, after the dialog has closed (so the drawer can open on them). */
  onAdded?: (email: string) => void;
}

/**
 * Add a member: three controls (CEF-01). Invite by GitHub pre-authorizes a login to join on its first sign-in; Add by email
 * creates the member record now. Both ask for a role, starting at the least access.
 */
export function AddMemberDialog({
  open,
  mode,
  onModeChange,
  onOpenChange,
  tenantId,
  tenantName,
  roles,
  members,
  invites,
  enhanced = false,
  onAdded,
}: AddMemberDialogProps) {
  const t = useMembersMessages();
  const apiCopy = useApiErrorCopy();
  const invite = useCreateMemberInvite(tenantId);
  const addByEmail = useAddMemberByEmail(tenantId, enhanced);
  const [role, setRole] = useState(BASELINE_ROLE);
  const added = useRef<string | null>(null);

  const validate = (values: FormData): FormErrors => {
    const errors: Record<string, ReactNode> = {};
    if (mode === "github") {
      const raw = text(values.get("github"));
      const problem = validateLogin(raw);
      if (problem)
        errors.github =
          problem === "required" ? t.githubRequired : t.githubInvalid;
      else if (
        invites.some(
          (i) =>
            i.github_login.toLowerCase() === normalizeLogin(raw).toLowerCase(),
        )
      )
        errors.github = t.alreadyInvited;
    } else {
      const raw = text(values.get("email"));
      const problem = validateEmail(raw);
      if (problem)
        errors.email =
          problem === "required"
            ? t.emailRequired
            : problem === "too-long"
              ? t.emailTooLong(EMAIL_MAX)
              : t.emailInvalid;
      // Creating an existing member again would silently reset their role to the chosen one.
      else if (members.some((m) => sameEmail(m.email, raw)))
        errors.email = t.alreadyMember;
    }
    return errors;
  };

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    try {
      if (mode === "github") {
        const login = normalizeLogin(text(values.get("github")));
        await invite.mutateAsync({ login, role });
        return { ok: true, message: t.invited(login) };
      }
      const email = text(values.get("email")).trim();
      try {
        await addByEmail.mutateAsync({ email, role });
      } catch (error) {
        if (error instanceof RoleNotSetError) {
          added.current = email;
          return { ok: true, message: t.roleNotSet(email) };
        }
        throw error;
      }
      added.current = email;
      return { ok: true, message: t.addedMember(email) };
    } catch (error) {
      return {
        ok: false,
        error: addError(error, mode, t, (e) => apiCopy(e).reason),
      };
    }
  };

  return (
    <CreateEditDialog
      open={open}
      onOpenChange={(next) => {
        if (!next) setRole(BASELINE_ROLE);
        onOpenChange(next);
      }}
      title={t.addTitle}
      description={t.addDescription}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      fieldCount={3}
      submitLabel={mode === "github" ? t.addSubmitGithub : t.addSubmitEmail}
      validate={validate}
      onSubmit={onSubmit}
      onSuccess={() => {
        if (added.current) onAdded?.(added.current);
        added.current = null;
      }}
      size="lg"
    >
      <SegmentedControl
        aria-label={t.modeLabel}
        value={mode}
        onValueChange={(next) => {
          if (next === "github" || next === "email") onModeChange(next);
        }}
        options={[
          { value: "github", label: t.modeGithub },
          { value: "email", label: t.modeEmail },
        ]}
      />

      {mode === "github" ? (
        <CreateEditField name="github" required>
          <FieldLabel>{t.githubLabel}</FieldLabel>
          <TextInput
            name="github"
            identifier
            autoComplete="off"
            inputMode="text"
          />
          <FieldDescription>{t.githubHelp}</FieldDescription>
        </CreateEditField>
      ) : (
        <CreateEditField name="email" required>
          <FieldLabel>{t.emailLabel}</FieldLabel>
          <TextInput name="email" autoComplete="off" inputMode="email" />
          <FieldDescription>{t.emailHelp}</FieldDescription>
        </CreateEditField>
      )}

      <CreateEditField name="role" required>
        <FieldLabel>{t.roleLabel}</FieldLabel>
        <RolePicker options={roles} value={role} onChange={setRole} />
        <FieldDescription>{t.roleHelp}</FieldDescription>
      </CreateEditField>
    </CreateEditDialog>
  );
}

export interface ChangeRoleDialogProps {
  member: TenantUser;
  tenantId: string;
  tenantName: string;
  roles: readonly RoleOption[];
  /** The caller's own user id: changing your own role gets a warning. */
  selfId: string;
  /** Every member, and whether every page was read: the only admin cannot be demoted. */
  members: readonly TenantUser[];
  complete: boolean;
  /** A newer server guards the last admin and escalation, applies the role at once and revokes outranked tokens. */
  enhanced?: boolean;
  onClose: () => void;
  onSaved: (member: TenantUser, role: string) => void;
}

/**
 * Change role: one control. A newer server refuses demoting the only admin (409) and granting or changing beyond your own
 * permissions (403); the same guard for the only admin is checked here first when the whole list is known.
 */
export function ChangeRoleDialog({
  member,
  tenantId,
  tenantName,
  roles,
  selfId,
  members,
  complete,
  enhanced = false,
  onClose,
  onSaved,
}: ChangeRoleDialogProps) {
  const t = useMembersMessages();
  const apiCopy = useApiErrorCopy();
  const setRole = useSetMemberRole(tenantId);
  const [role, setRoleState] = useState(member.role || BASELINE_ROLE);
  const saved = useRef<string | null>(null);
  const sole = isSoleAdmin(members, member, complete);
  const own = member.id === selfId;

  const validate = (): FormErrors => {
    if (role === member.role) return { role: t.roleUnchanged };
    if (sole && role !== member.role) return { role: t.soleAdmin };
    return {};
  };

  const onSubmit = async (): Promise<CreateEditResult> => {
    try {
      await setRole.mutateAsync({ userId: member.id, role });
      saved.current = role;
      return {
        ok: true,
        message: t.changedRole(member.email, t.roleName(role)),
      };
    } catch (error) {
      if (error instanceof APIError && error.status === 404)
        return {
          ok: false,
          error: { message: t.changeRoleFailed(t.changeRoleGone) },
        };
      if (error instanceof APIError && error.status === 409)
        return {
          ok: false,
          error: {
            message: t.changeRoleFailed(t.soleAdmin),
            fields: { role: t.soleAdmin },
          },
        };
      if (
        error instanceof APIError &&
        error.status === 403 &&
        error.code === "permission_escalation"
      ) {
        const keys = detailKeys(error.details);
        // The server says which rule: the member's current role, or the one being granted.
        const modifying = /change or remove/i.test(error.message);
        return {
          ok: false,
          error: {
            message: withKeys(
              modifying
                ? t.escalationModify(keys.length)
                : t.escalationGrant(keys.length),
              keys,
            ),
            ...(modifying ? {} : { fields: { role: t.roleBeyondYou } }),
          },
        };
      }
      if (error instanceof APIError && error.status === 422)
        return {
          ok: false,
          error: {
            message: t.changeRoleFailed(apiCopy(error).reason),
            fields: { role: t.roleInvalid },
          },
        };
      return {
        ok: false,
        error: { message: t.changeRoleFailed(apiCopy(error).reason) },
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
      title={t.changeRoleTitle(member.email)}
      description={t.changeRoleDescription}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      fieldCount={1}
      submitLabel={t.changeRoleSubmit}
      validate={validate}
      onSubmit={onSubmit}
      onSuccess={() => {
        if (saved.current) onSaved(member, saved.current);
      }}
      size="lg"
    >
      <CreateEditField name="role" required>
        <FieldLabel>{t.roleLabel}</FieldLabel>
        <RolePicker
          options={withCurrentRole(roles, member.role)}
          value={role}
          onChange={setRoleState}
        />
        <FieldDescription>
          {member.role
            ? t.currentRole(t.roleName(member.role))
            : t.currentRoleNone}
        </FieldDescription>
      </CreateEditField>
      {sole ? (
        <InlineAlert tone="warning" insertion="dynamic">
          {t.soleAdmin}
        </InlineAlert>
      ) : null}
      {own && !sole ? (
        <InlineAlert tone="warning" insertion="dynamic">
          {t.selfRoleWarning}
        </InlineAlert>
      ) : null}
      <p className="m-0 text-small text-fg-muted">
        {enhanced ? t.roleChangeEffect : t.sessionsAdvice}
      </p>
    </CreateEditDialog>
  );
}

export interface SignOutDialogProps {
  member: TenantUser;
  tenantId: string;
  tenantName: string;
  own: boolean;
  onClose: () => void;
}

/** Revoke sessions: ends every browser session the member has in this tenant. Not destructive enough to type. */
export function SignOutDialog({
  member,
  tenantId,
  tenantName,
  own,
  onClose,
}: SignOutDialogProps) {
  const t = useMembersMessages();
  const apiCopy = useApiErrorCopy();
  const toast = useToast();
  const revoke = useRevokeMemberSessions(tenantId);
  const [error, setError] = useState<ReactNode>(null);
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.revokeSessionsTitle(member.email)}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      effect={t.revokeSessionsEffect}
      consequences={[
        t.revokeSessionsConsequence,
        t.recordedInAudit,
        ...(own ? [t.revokeSessionsSelf] : []),
      ]}
      confirmLabel={t.revokeSessionsConfirm}
      target={{ kind: "single", name: member.email }}
      impact={{
        tenantCount: 1,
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
          t.revokeSessionsFailed(
            e instanceof APIError && e.status === 404
              ? t.revokeSessionsUnavailable
              : apiCopy(e).reason,
          ),
        )
      }
      onConfirm={async () => {
        await revoke.mutateAsync(member.id);
        toast.success(t.revokedSessions(member.email));
        onClose();
      }}
    />
  );
}

export interface RemoveMemberDialogProps {
  member: TenantUser;
  tenantId: string;
  tenantName: string;
  /** sessions:revoke: offers signing them out first (an older server, which does not do it on removal). */
  canRevoke: boolean;
  /** A newer server revokes the member's sessions and tokens in this tenant itself, so there is nothing to offer. */
  enhanced?: boolean;
  onClose: () => void;
  onDone: (member: TenantUser) => void;
}

/** Remove: a typed email (G-57, G-58: irreversible, and the account itself goes if this was their last tenant). */
export function RemoveMemberDialog({
  member,
  tenantId,
  tenantName,
  canRevoke,
  enhanced = false,
  onClose,
  onDone,
}: RemoveMemberDialogProps) {
  const t = useMembersMessages();
  const apiCopy = useApiErrorCopy();
  const toast = useToast();
  const remove = useRemoveMember(tenantId);
  const revoke = useRevokeMemberSessions(tenantId);
  const [alsoSignOut, setAlsoSignOut] = useState(true);
  const [error, setError] = useState<ReactNode>(null);
  const email = member.email;
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.removeTitle(email)}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      effect={
        <Trans
          id="members.remove.effect"
          comment="Consequence in the remove member confirmation. The placeholder is the member’s email address."
        >
          <ConfirmName className="font-semibold">{email}</ConfirmName> loses
          access to this tenant right away.
        </Trans>
      }
      consequences={[
        t.removeDeleteAccount,
        enhanced ? t.removeRevokes : t.removeNoRevoke,
        t.removeUndo,
        t.recordedInAudit,
      ]}
      fields={
        canRevoke && !enhanced ? (
          <Checkbox
            checked={alsoSignOut}
            onCheckedChange={(v) => setAlsoSignOut(v === true)}
          >
            {t.removeAlsoRevoke}
          </Checkbox>
        ) : null
      }
      confirmLabel={t.removeConfirm}
      target={{ kind: "single", name: email }}
      typed="always"
      showMatchStatus={false}
      impact={{
        tenantCount: 1,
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
          e instanceof APIError &&
            e.status === 403 &&
            e.code === "permission_escalation"
            ? withKeys(
                t.escalationModify(detailKeys(e.details).length),
                detailKeys(e.details),
              )
            : t.removeFailed(
                e instanceof APIError && e.status === 404
                  ? t.removeGone
                  : e instanceof APIError && e.status === 409
                    ? t.soleAdmin
                    : e instanceof APIError && e.status === 403
                      ? t.selfRemove
                      : apiCopy(e).reason,
              ),
        )
      }
      onConfirm={async () => {
        if (canRevoke && alsoSignOut && !enhanced) {
          try {
            await revoke.mutateAsync(member.id);
          } catch (e) {
            // A deployment without browser sessions answers 404: nothing to end, carry on.
            if (!(e instanceof APIError && e.status === 404)) throw e;
          }
        }
        await remove.mutateAsync(member.id);
        toast.success(t.removed(email));
        onDone(member);
      }}
    />
  );
}

export interface RevokeInviteDialogProps {
  invite: MemberInvite;
  tenantId: string;
  tenantName: string;
  onClose: () => void;
}

/** Revoke a pending invite: one click (the username can be invited again), with the effect stated. */
export function RevokeInviteDialog({
  invite,
  tenantId,
  tenantName,
  onClose,
}: RevokeInviteDialogProps) {
  const t = useMembersMessages();
  const apiCopy = useApiErrorCopy();
  const toast = useToast();
  const revoke = useRevokeMemberInvite(tenantId);
  const [error, setError] = useState<ReactNode>(null);
  const login = invite.github_login;
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.revokeInviteTitle(login)}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      effect={t.revokeInviteEffect(login)}
      consequences={[t.revokeInviteConsequence, t.recordedInAudit]}
      confirmLabel={t.revokeInvite}
      target={{ kind: "single", name: login }}
      impact={{
        tenantCount: 1,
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
          t.revokeInviteFailed(
            login,
            e instanceof APIError && e.status === 404
              ? t.inviteGone
              : apiCopy(e).reason,
          ),
        )
      }
      onConfirm={async () => {
        await revoke.mutateAsync(invite.id);
        toast.success(t.revokedInvite(login));
        onClose();
      }}
    />
  );
}
