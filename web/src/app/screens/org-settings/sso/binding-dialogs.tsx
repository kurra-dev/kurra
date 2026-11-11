import { useState, type ReactNode } from "react";

import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog } from "@/components/confirm-dialog";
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

import { APIError } from "../../../lib/api";
import { useApiErrorCopy } from "../../../lib/api-error-copy";
import {
  useAddSsoBindings,
  useRemoveSsoBinding,
  useUpdateSsoBinding,
} from "../../../lib/queries/sso";
import type { SsoBinding, UpdateSsoBindingBody } from "../../../lib/types-sso";
import { useBindingLabel } from "./sso-hooks";
import { DEFAULT_ATTRIBUTE, serverFields, targetField } from "./sso-model";
import { TenantRolePicker, type TenantOption } from "./sso-pickers";
import {
  useSsoRulesMessages,
  type SsoRulesMessages,
} from "./sso-rules.messages";

const DEFAULT_ROLE = "reader";

/** The attribute and value checks the server makes too: both set and the value without outer spaces. */
function matchProblems(
  t: SsoRulesMessages,
  attribute: string,
  value: string,
): Record<string, ReactNode> {
  const errors: Record<string, ReactNode> = {};
  if (attribute.trim() === "") errors.attribute = t.attributeRequired;
  if (value === "") errors.value = t.valueRequired;
  else if (value !== value.trim()) errors.value = t.valueSpaces;
  return errors;
}

/** The server's 422 details by field: a target's role lands on `role`. */
function ruleFields(error: unknown): Record<string, ReactNode> {
  const fields: Record<string, ReactNode> = {};
  if (error instanceof APIError && error.status === 422)
    for (const d of error.details ?? []) {
      const target = targetField(d.field);
      fields[target?.field === "role" ? "role" : d.field] = d.message;
    }
  return fields;
}

function MatchFields({
  attribute,
  value,
  onAttribute,
  onValue,
}: {
  attribute: string;
  value: string;
  onAttribute: (next: string) => void;
  onValue: (next: string) => void;
}) {
  const t = useSsoRulesMessages();
  return (
    <>
      <CreateEditField name="attribute" required>
        <FieldLabel>{t.attributeLabel}</FieldLabel>
        <TextInput
          name="attribute"
          autoComplete="off"
          identifier
          inputMode="text"
          value={attribute}
          onValueChange={onAttribute}
        />
        <FieldDescription>{t.attributeHelp}</FieldDescription>
      </CreateEditField>
      <CreateEditField name="value" required>
        <FieldLabel>{t.valueLabel}</FieldLabel>
        <TextInput
          name="value"
          autoComplete="off"
          identifier
          inputMode="text"
          value={value}
          onValueChange={onValue}
        />
        <FieldDescription>{t.valueHelp}</FieldDescription>
      </CreateEditField>
    </>
  );
}

interface RuleDialogBase {
  orgId: string;
  orgName: string;
  connectionId: string;
  onClose: () => void;
}

/** Add one rule to one tenant, last in its order. Server errors land on the field they name. */
export function AddRuleDialog({
  orgId,
  orgName,
  connectionId,
  tenant,
  onClose,
}: RuleDialogBase & { tenant: TenantOption }) {
  const t = useSsoRulesMessages();
  const errorCopy = useApiErrorCopy();
  const add = useAddSsoBindings(orgId, connectionId);
  const [attribute, setAttribute] = useState(DEFAULT_ATTRIBUTE);
  const [value, setValue] = useState("");
  const [role, setRole] = useState(DEFAULT_ROLE);

  const onSubmit = async (): Promise<CreateEditResult> => {
    try {
      await add.mutateAsync({
        attribute: attribute.trim(),
        value,
        targets: [{ tenant_id: tenant.id, role }],
      });
      return { ok: true, message: t.added };
    } catch (error) {
      const reason =
        error instanceof APIError && error.status === 409
          ? t.duplicate
          : errorCopy(error).reason;
      return {
        ok: false,
        error: {
          message: (
            <>
              {t.addFailed} {reason}
            </>
          ),
          fields: ruleFields(error),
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
      title={t.addTitle(tenant.name)}
      description={t.addDescription}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      fieldCount={3}
      submitLabel={t.addSubmit}
      validate={(): FormErrors => matchProblems(t, attribute, value)}
      onSubmit={onSubmit}
      size="lg"
    >
      <MatchFields
        attribute={attribute}
        value={value}
        onAttribute={setAttribute}
        onValue={setValue}
      />
      <CreateEditField name="role" required>
        <FieldLabel>{t.roleLabel}</FieldLabel>
        <TenantRolePicker
          name="role"
          tenantId={tenant.id}
          value={role}
          onChange={setRole}
        />
      </CreateEditField>
    </CreateEditDialog>
  );
}

/** Change one rule's role, or what it matches; the tenant stays. Only the changed fields are sent. */
export function EditRuleDialog({
  orgId,
  orgName,
  connectionId,
  binding,
  onClose,
}: RuleDialogBase & { binding: SsoBinding }) {
  const t = useSsoRulesMessages();
  const errorCopy = useApiErrorCopy();
  const update = useUpdateSsoBinding(orgId, connectionId);
  const [attribute, setAttribute] = useState(binding.attribute);
  const [value, setValue] = useState(binding.value);
  const [role, setRole] = useState(binding.role.name);

  const onSubmit = async (): Promise<CreateEditResult> => {
    const body: UpdateSsoBindingBody = {};
    if (role !== binding.role.name) body.role = role;
    if (attribute.trim() !== binding.attribute)
      body.attribute = attribute.trim();
    if (value !== binding.value) body.value = value;
    if (Object.keys(body).length === 0)
      return { ok: false, error: { message: t.nothingChanged } };
    try {
      await update.mutateAsync({ id: binding.id, body });
      return { ok: true, message: t.saved };
    } catch (error) {
      const reason =
        error instanceof APIError && error.status === 409
          ? t.duplicate
          : errorCopy(error).reason;
      return {
        ok: false,
        error: {
          message: (
            <>
              {t.saveFailed} {reason}
            </>
          ),
          fields: serverFields(error),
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
      title={t.editTitle(binding.tenant.name)}
      description={t.editDescription}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      fieldCount={3}
      submitLabel={t.saveSubmit}
      validate={(): FormErrors => matchProblems(t, attribute, value)}
      onSubmit={onSubmit}
      size="lg"
    >
      <MatchFields
        attribute={attribute}
        value={value}
        onAttribute={setAttribute}
        onValue={setValue}
      />
      <CreateEditField name="role" required>
        <FieldLabel>{t.roleLabel}</FieldLabel>
        <TenantRolePicker
          name="role"
          tenantId={binding.tenant.id}
          value={role}
          onChange={setRole}
        />
      </CreateEditField>
    </CreateEditDialog>
  );
}

type AnyoneChoice = "none" | "role";

/**
 * What everyone no rule matches gets in one tenant: no access (no catch-all) or a role (the catch-all). Setting it adds
 * the catch-all, changing the role edits it, and choosing no access deletes it.
 */
export function AnyoneElseDialog({
  orgId,
  orgName,
  connectionId,
  tenant,
  catchAll,
  onClose,
}: RuleDialogBase & {
  tenant: TenantOption;
  catchAll: SsoBinding | undefined;
}) {
  const t = useSsoRulesMessages();
  const errorCopy = useApiErrorCopy();
  const add = useAddSsoBindings(orgId, connectionId);
  const update = useUpdateSsoBinding(orgId, connectionId);
  const remove = useRemoveSsoBinding(orgId, connectionId);
  const [choice, setChoice] = useState<AnyoneChoice>(
    catchAll ? "role" : "none",
  );
  const [role, setRole] = useState(catchAll?.role.name ?? DEFAULT_ROLE);

  const onSubmit = async (): Promise<CreateEditResult> => {
    const unchanged =
      choice === "none"
        ? catchAll === undefined
        : catchAll !== undefined && catchAll.role.name === role;
    if (unchanged) return { ok: false, error: { message: t.nothingChanged } };
    try {
      if (choice === "none" && catchAll) await remove.mutateAsync(catchAll.id);
      else if (catchAll)
        await update.mutateAsync({ id: catchAll.id, body: { role } });
      else
        await add.mutateAsync({
          attribute: "",
          value: "",
          targets: [{ tenant_id: tenant.id, role }],
        });
      return { ok: true, message: t.saved };
    } catch (error) {
      return {
        ok: false,
        error: {
          message: (
            <>
              {t.saveFailed} {errorCopy(error).reason}
            </>
          ),
          fields: ruleFields(error),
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
      title={t.anyoneTitle(tenant.name)}
      description={t.anyoneDescription}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      fieldCount={2}
      submitLabel={t.saveSubmit}
      onSubmit={onSubmit}
      size="lg"
    >
      <CreateEditField name="choice">
        <FieldLabel>{t.anyoneChoice}</FieldLabel>
        <fieldset className="m-0 min-w-0 border-0 p-0">
          <legend className="sr-only">{t.anyoneChoice}</legend>
          <SegmentedControl
            aria-label={t.anyoneChoice}
            value={choice}
            onValueChange={(next) =>
              setChoice(next === "role" ? "role" : "none")
            }
            options={[
              { value: "none", label: t.noAccess },
              { value: "role", label: t.anyoneChoiceRole },
            ]}
          />
        </fieldset>
      </CreateEditField>
      {choice === "role" ? (
        <CreateEditField name="role" required>
          <FieldLabel>{t.roleLabel}</FieldLabel>
          <TenantRolePicker
            name="role"
            tenantId={tenant.id}
            value={role}
            onChange={setRole}
          />
        </CreateEditField>
      ) : null}
    </CreateEditDialog>
  );
}

/** Delete one rule. Not typed: it is one rule, but the access it gave goes at once, so the dialog says so. */
export function DeleteRuleDialog({
  orgId,
  orgName,
  connectionId,
  binding,
  onClose,
}: RuleDialogBase & { binding: SsoBinding }) {
  const t = useSsoRulesMessages();
  const errorCopy = useApiErrorCopy();
  const toast = useToast();
  const label = useBindingLabel();
  const remove = useRemoveSsoBinding(orgId, connectionId);
  const [error, setError] = useState<ReactNode>(null);
  const row = label(binding);
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.deleteTitle}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      effect={t.deleteEffect(row, binding.tenant.name)}
      consequences={[t.deleteConsequence]}
      confirmLabel={t.deleteConfirm}
      target={{ kind: "single", name: row }}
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
          <>
            {t.deleteFailed} {errorCopy(e).reason}
          </>,
        )
      }
      onConfirm={async () => {
        await remove.mutateAsync(binding.id);
        toast.success(t.deleted);
        onClose();
      }}
    />
  );
}
