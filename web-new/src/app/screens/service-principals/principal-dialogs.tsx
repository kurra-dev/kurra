import { useRef, useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog } from "@/components/confirm-dialog";
import {
  CreateEditDialog,
  CreateEditField,
  type CreateEditResult,
  type FormErrors,
} from "@/components/create-edit-form";
import {
  Dialog,
  DialogBody,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/dialog";
import { FieldDescription, FieldLabel } from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import { Radio, RadioGroup } from "@/components/radio";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { TextInput } from "@/components/text-input";
import { Textarea } from "@/components/textarea";
import { useToast } from "@/components/toast";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import {
  useCreateServicePrincipal,
  useDeleteServicePrincipal,
  useUpdateServicePrincipal,
} from "../../lib/queries/service-principals";
import type {
  ServicePrincipal,
  UpdateServicePrincipalInput,
} from "../../lib/types-service-principals";
import { KeyList } from "../account/token-form";
import {
  principalRefusal,
  type CeilingRole,
} from "./service-principals-model";
import {
  useRoleName,
  useServicePrincipalsMessages,
  type ServicePrincipalsMessages,
} from "./service-principals.messages";

const NAME_MAX = 100;
const DESCRIPTION_MAX = 1000;
// The design system's sizes: radios for up to 4 options (RAD-01), a select above that (SEL-01).
const SELECT_FROM = 5;

/** A create or update refusal, on the field it names when there is one. */
function refusal(
  error: unknown,
  t: ServicePrincipalsMessages,
  failed: (reason: string) => string,
  reasonOf: (error: unknown) => string,
  name: string,
): { message: ReactNode; fields?: FormErrors } {
  const r = principalRefusal(error);
  switch (r?.kind) {
    case "role-not-allowed":
      return {
        message: failed(t.roleNotAllowed),
        fields: { role: t.roleNotAllowed },
      };
    case "role-not-held":
      // The keys go with the form's message: a field error is a paragraph and can't hold a list.
      return {
        message: (
          <>
            <span className="block">{failed(t.roleNotHeld)}</span>
            <KeyList keys={r.keys} />
          </>
        ),
        fields: { role: t.roleNotHeld },
      };
    case "name-taken":
      return { message: failed(t.nameTaken), fields: { name: t.nameTaken } };
    case "name-invalid": {
      const why = name.trim().length > NAME_MAX ? t.nameTooLong : t.nameRequired;
      return { message: failed(why), fields: { name: why } };
    }
    case "description-invalid":
      return {
        message: failed(t.descriptionTooLong),
        fields: { description: t.descriptionTooLong },
      };
    case "forbidden":
      return { message: failed(t.forbidden) };
    case "gone":
      return { message: failed(t.gone) };
    default:
      return { message: failed(reasonOf(error)) };
  }
}

/** The ceiling role: radios for a few roles, a select for more. A role the caller can't fully give is unavailable. */
function RoleChoice({
  options,
  value,
  onChange,
}: {
  options: readonly CeilingRole[];
  value: string | null;
  onChange: (role: string) => void;
}) {
  const t = useServicePrincipalsMessages();
  const roleName = useRoleName();
  const describe = (o: CeilingRole) =>
    t.roleDescription(o.name, o.system, o.keys ? o.keys.length : null);
  return (
    <CreateEditField
      name="role"
      required
      {...(options.length < SELECT_FROM ? { variant: "group" as const } : {})}
    >
      <FieldLabel>{t.roleLabel}</FieldLabel>
      {options.length < SELECT_FROM ? (
        <RadioGroup
          aria-label={t.roleLabel}
          name="role"
          value={value}
          onValueChange={(v) => {
            if (v) onChange(v);
          }}
        >
          {options.map((o) => (
            <Radio
              key={o.name}
              value={o.name}
              description={describe(o)}
              {...(o.missing.length > 0
                ? { unavailable: { reason: t.roleNotHeldShort } }
                : {})}
            >
              {roleName(o.name)}
            </Radio>
          ))}
        </RadioGroup>
      ) : (
        <Select
          name="role"
          value={value}
          onValueChange={(v) => {
            if (v) onChange(v);
          }}
        >
          <SelectTrigger />
          <SelectContent>
            {options.map((o) => (
              <SelectItem
                key={o.name}
                value={o.name}
                disabled={o.missing.length > 0}
              >
                {roleName(o.name)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      )}
      <FieldDescription>{t.roleHelp}</FieldDescription>
    </CreateEditField>
  );
}

const nameErrors = (
  values: FormData,
  t: ServicePrincipalsMessages,
): Record<string, ReactNode> => {
  const errors: Record<string, ReactNode> = {};
  const name = String(values.get("name") ?? "").trim();
  if (name === "") errors.name = t.nameRequired;
  else if (name.length > NAME_MAX) errors.name = t.nameTooLong;
  if (String(values.get("description") ?? "").length > DESCRIPTION_MAX)
    errors.description = t.descriptionTooLong;
  return errors;
};

export interface PrincipalFormDialogProps {
  tenantId: string;
  tenantName: string;
  /** The roles offered as the ceiling. */
  roles: readonly CeilingRole[];
  /** The principal being edited; absent to create one. */
  principal?: ServicePrincipal;
  onClose: () => void;
  /** Created: the new principal, so the page can open it. */
  onCreated?: (principal: ServicePrincipal) => void;
}

/** Create or edit: name, description and the ceiling role. An edit sends only what changed. */
export function PrincipalFormDialog({
  tenantId,
  tenantName,
  roles,
  principal,
  onClose,
  onCreated,
}: PrincipalFormDialogProps) {
  const t = useServicePrincipalsMessages();
  const apiCopy = useApiErrorCopy();
  const roleName = useRoleName();
  const create = useCreateServicePrincipal(tenantId);
  const update = useUpdateServicePrincipal(tenantId);
  const editing = principal !== undefined;
  const [role, setRole] = useState<string | null>(principal?.role ?? null);
  // Opened once the dialog has settled, so the new principal's page follows the close.
  const createdRef = useRef<ServicePrincipal | null>(null);
  // The current role stays a choice even when it isn't offered any more, so an edit never changes it by accident.
  const options =
    principal && !roles.some((r) => r.name === principal.role)
      ? [
          ...roles,
          {
            name: principal.role,
            system: false,
            keys: null,
            missing: [],
          } satisfies CeilingRole,
        ]
      : roles;

  const validate = (values: FormData): FormErrors => ({
    ...nameErrors(values, t),
    ...(role ? {} : { role: t.roleRequired }),
  });

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    const name = String(values.get("name") ?? "").trim();
    const description = String(values.get("description") ?? "");
    if (!role)
      return { ok: false, error: { message: t.createFailed(t.roleRequired) } };
    if (!principal) {
      try {
        const created = await create.mutateAsync({
          name,
          role,
          ...(description.trim() ? { description } : {}),
        });
        createdRef.current = created;
        return { ok: true, message: t.created(created.name) };
      } catch (error) {
        return {
          ok: false,
          error: refusal(error, t, t.createFailed, (e) => apiCopy(e).reason, name),
        };
      }
    }
    const body: UpdateServicePrincipalInput = {
      ...(name !== principal.name ? { name } : {}),
      ...(description !== (principal.description ?? "") ? { description } : {}),
      ...(role !== principal.role ? { role } : {}),
    };
    if (Object.keys(body).length === 0)
      return { ok: false, error: { message: t.nothingChanged } };
    try {
      const saved = await update.mutateAsync({ id: principal.id, body });
      return { ok: true, message: t.saved(saved.name) };
    } catch (error) {
      return {
        ok: false,
        error: refusal(error, t, t.saveFailed, (e) => apiCopy(e).reason, name),
      };
    }
  };

  return (
    <CreateEditDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      {...(editing ? { mode: { kind: "edit" as const } } : {})}
      title={editing ? t.editTitle(principal.name) : t.createTitle}
      description={editing ? t.editDescription : t.createDescription}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      fieldCount={3}
      submitLabel={editing ? t.editSubmit : t.createSubmit}
      validate={validate}
      onSubmit={onSubmit}
      onSuccess={() => {
        if (createdRef.current) onCreated?.(createdRef.current);
      }}
      size="lg"
    >
      <CreateEditField name="name" required>
        <FieldLabel>{t.nameLabel}</FieldLabel>
        <TextInput
          name="name"
          autoComplete="off"
          inputMode="text"
          defaultValue={principal?.name ?? ""}
        />
        <FieldDescription>{t.nameHelp}</FieldDescription>
      </CreateEditField>
      <CreateEditField name="description">
        <FieldLabel>{t.descriptionLabel}</FieldLabel>
        <Textarea
          name="description"
          defaultValue={principal?.description ?? ""}
          limit={DESCRIPTION_MAX}
        />
        <FieldDescription>{t.descriptionHelp}</FieldDescription>
      </CreateEditField>
      {principal ? (
        <p className="m-0 text-body text-fg-muted">
          {t.currentRole(roleName(principal.role))}
        </p>
      ) : null}
      <RoleChoice options={options} value={role} onChange={setRole} />
    </CreateEditDialog>
  );
}

/** Turn off: one click, since turning it on again undoes it; the tokens are kept. */
export function TurnOffDialog({
  tenantId,
  tenantName,
  principal,
  onClose,
}: {
  tenantId: string;
  tenantName: string;
  principal: ServicePrincipal;
  onClose: () => void;
}) {
  const t = useServicePrincipalsMessages();
  const apiCopy = useApiErrorCopy();
  const toast = useToast();
  const update = useUpdateServicePrincipal(tenantId);
  const [error, setError] = useState<ReactNode>(null);
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.turnOffTitle(principal.name)}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      effect={t.turnOffEffect(principal.name)}
      consequences={[t.turnOffKept, t.recordedInAudit]}
      clientImpact={t.turnOffClients}
      confirmLabel={t.turnOffConfirm}
      target={{ kind: "single", name: principal.name }}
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
        setError(t.turnOffFailed(failureReason(e, t, apiCopy)))
      }
      onConfirm={async () => {
        await update.mutateAsync({
          id: principal.id,
          body: { disabled: true },
        });
        toast.success(t.turnedOff(principal.name));
        onClose();
      }}
    />
  );
}

const failureReason = (
  error: unknown,
  t: ServicePrincipalsMessages,
  apiCopy: (e: unknown) => { reason: string },
) => {
  const r = principalRefusal(error);
  return r?.kind === "gone"
    ? t.gone
    : r?.kind === "forbidden"
      ? t.forbidden
      : apiCopy(error).reason;
};

/** Turn on: not destructive, so a plain confirmation with a primary action. */
export function TurnOnDialog({
  tenantId,
  principal,
  onClose,
}: {
  tenantId: string;
  principal: ServicePrincipal;
  onClose: () => void;
}) {
  const t = useServicePrincipalsMessages();
  const apiCopy = useApiErrorCopy();
  const toast = useToast();
  const update = useUpdateServicePrincipal(tenantId);
  const [error, setError] = useState<string | null>(null);
  const run = async () => {
    setError(null);
    try {
      await update.mutateAsync({
        id: principal.id,
        body: { disabled: false },
      });
      toast.success(t.turnedOn(principal.name));
      onClose();
    } catch (e) {
      setError(t.turnOnFailed(failureReason(e, t, apiCopy)));
    }
  };
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !update.isPending) onClose();
      }}
    >
      <DialogContent loading={update.isPending}>
        <DialogHeader>
          <DialogTitle>{t.turnOnTitle(principal.name)}</DialogTitle>
          <DialogDescription>{t.turnOnDescription}</DialogDescription>
        </DialogHeader>
        {error ? (
          <DialogBody>
            <InlineAlert tone="error" insertion="dynamic">
              {error}
            </InlineAlert>
          </DialogBody>
        ) : null}
        <DialogFooter>
          <DialogClose asChild>
            <Button disabled={update.isPending}>{t.cancel}</Button>
          </DialogClose>
          <Button
            variant="primary"
            loading={update.isPending}
            onClick={() => void run()}
          >
            {t.turnOnConfirm}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** Delete: typed, because it permanently revokes every token of the principal. */
export function DeletePrincipalDialog({
  tenantId,
  tenantName,
  principal,
  onClose,
  onDeleted,
}: {
  tenantId: string;
  tenantName: string;
  principal: ServicePrincipal;
  onClose: () => void;
  onDeleted?: () => void;
}) {
  const t = useServicePrincipalsMessages();
  const apiCopy = useApiErrorCopy();
  const toast = useToast();
  const remove = useDeleteServicePrincipal(tenantId);
  const [error, setError] = useState<ReactNode>(null);
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.deleteTitle(principal.name)}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      effect={t.deleteEffect(principal.name)}
      consequences={[t.deleteTrust, t.deleteName, t.recordedInAudit]}
      clientImpact={t.turnOffClients}
      confirmLabel={t.deleteConfirm}
      target={{ kind: "single", name: principal.name }}
      typed="always"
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
      onError={(e) => setError(t.deleteFailed(failureReason(e, t, apiCopy)))}
      onConfirm={async () => {
        await remove.mutateAsync(principal.id);
        toast.success(t.deleted(principal.name));
        onClose();
        onDeleted?.();
      }}
    />
  );
}
