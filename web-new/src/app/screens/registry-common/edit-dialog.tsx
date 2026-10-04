import { useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Chip } from "@/components/chip-scoped-label";
import {
  CreateEditDialog,
  CreateEditField,
  type CreateEditResult,
  type FormErrors,
} from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { Link } from "@/components/link";
import { NumberInput } from "@/components/number-input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { Switch } from "@/components/switch";
import { TextInput } from "@/components/text-input";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useUpdateRegistry } from "../../lib/queries/registries";
import type {
  Registry,
  UpdateRegistryInput,
  UpstreamCredential,
} from "../../lib/types-registries";
import { useCreateMessages } from "./create-copy";
import { serverError } from "./server-error";
import { useEditMessages } from "./edit-copy";
import {
  NAME_MAX,
  credentialLabel,
  validateDisplayName,
  validateRetention,
  validateUpstreamUrl,
} from "./registry-model";
import {
  fieldValue,
  mergeSettings,
  settingFields,
  validateInt,
  type FieldInput,
  type SettingField,
} from "./settings-model";

const NONE = "none";
const text = (v: FormDataEntryValue | null) => (typeof v === "string" ? v : "");
const settingName = (key: string) => `setting_${key}`;

export interface EditRegistryDialogProps {
  registry: Registry;
  tenantId: string;
  tenantName: string;
  /** Mirrors: undefined when this person cannot list credentials. */
  credentials?: readonly UpstreamCredential[] | undefined;
  credentialsHref?: string | undefined;
  allowlistHref?: string | undefined;
  /** Hosted: false when the plan has no hosted registries (strict mode is then fixed). */
  licensed?: boolean | undefined;
  onClose: () => void;
  onSaved: (registry: Registry) => void;
}

/**
 * Edit for both kinds: only what the API patches (name, upstream and credential, retention, strict mode, the ecosystem's
 * settings), and only the changed fields are sent. Identity fields are not offered. CEF-01: five controls at most.
 */
export function EditRegistryDialog({
  registry,
  tenantId,
  tenantName,
  credentials,
  credentialsHref,
  allowlistHref,
  licensed,
  onClose,
  onSaved,
}: EditRegistryDialogProps) {
  const update = useUpdateRegistry(tenantId);
  const m = useEditMessages();
  const cm = useCreateMessages();
  const describe = useApiErrorCopy();
  const [saved, setSaved] = useState<Registry | null>(null);
  const mirror = registry.kind === "mirror";
  const fields = settingFields(
    registry.ecosystem,
    registry.kind,
    registry.settings,
  );
  const count = (mirror ? 4 : 3) + fields.length;
  const strictNow = registry.strict_mode ?? true;

  const validate = (values: FormData): FormErrors => {
    const errors: Record<string, ReactNode> = {};
    const name = text(values.get("display_name"));
    const p = validateDisplayName(name);
    if (p)
      errors.display_name =
        p === "required" ? m.nameRequired : m.nameTooLong(NAME_MAX);
    if (mirror) {
      const u = validateUpstreamUrl(text(values.get("upstream_url")));
      if (u)
        errors.upstream_url =
          u === "required"
            ? cm.upstreamUrlRequired
            : u === "too-long"
              ? cm.upstreamUrlTooLong
              : cm.upstreamUrlInvalid;
    }
    if (validateRetention(text(values.get("retention_days"))))
      errors.retention_days = cm.retentionInvalid;
    for (const f of fields)
      if (
        f.type === "int" &&
        validateInt(text(values.get(settingName(f.key))), f)
      )
        errors[settingName(f.key)] = m.intInvalid(f.min, f.max);
    return errors;
  };

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    const input: UpdateRegistryInput = {};
    const name = text(values.get("display_name")).trim();
    if (name !== registry.display_name) input.display_name = name;
    if (mirror) {
      const url = text(values.get("upstream_url")).trim();
      if (url !== (registry.upstream_url ?? "")) input.upstream_url = url;
      if (credentials !== undefined) {
        const chosen = text(values.get("upstream_credential_id")) || NONE;
        const before = registry.upstream_credential_id ?? NONE;
        if (chosen !== before)
          input.upstream_credential_id = chosen === NONE ? "" : chosen;
      }
    } else if (licensed !== false) {
      const strict = values.get("strict_mode") === "on";
      if (strict !== strictNow) input.strict_mode = strict;
    }
    const retention = text(values.get("retention_days")).trim();
    if (retention && Number(retention) !== registry.retention_days)
      input.retention_days = Number(retention);
    const inputs: Record<string, FieldInput> = {};
    for (const f of fields) {
      const raw = values.get(settingName(f.key));
      inputs[f.key] = f.type === "switch" ? raw === "on" : text(raw).trim();
    }
    const settings = mergeSettings(registry, fields, inputs);
    if (settings) input.settings = settings;
    if (Object.keys(input).length === 0)
      return { ok: false, error: { message: m.nothing } };
    try {
      const row = await update.mutateAsync({ id: registry.id, input });
      setSaved(row);
      return { ok: true, message: m.saved(row.display_name) };
    } catch (error) {
      return {
        ok: false,
        error: serverError(error, m.failed, allowlistHref, {
          m: cm,
          reasonOf: (e) => describe(e).reason,
        }),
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
      title={m.title(registry.display_name)}
      description={m.description}
      scope={<Chip>{m.scope(tenantName)}</Chip>}
      fieldCount={count}
      submitLabel={m.submit}
      validate={validate}
      onSubmit={onSubmit}
      onSuccess={() => {
        if (saved) onSaved(saved);
      }}
      size="lg"
    >
      <CreateEditField name="display_name" required>
        <FieldLabel>{m.nameLabel}</FieldLabel>
        <TextInput
          name="display_name"
          defaultValue={registry.display_name}
          autoComplete="off"
          inputMode="text"
        />
      </CreateEditField>

      {mirror ? (
        <>
          <CreateEditField name="upstream_url" required>
            <FieldLabel>{m.upstreamUrlLabel}</FieldLabel>
            <TextInput
              name="upstream_url"
              identifier
              defaultValue={registry.upstream_url ?? ""}
              autoComplete="off"
              inputMode="url"
            />
            <FieldDescription>{m.upstreamUrlHelp}</FieldDescription>
          </CreateEditField>
          <CreateEditField name="upstream_credential_id">
            <FieldLabel>{m.credentialLabel}</FieldLabel>
            <Select
              name="upstream_credential_id"
              defaultValue={registry.upstream_credential_id ?? NONE}
              disabled={credentials === undefined}
            >
              <SelectTrigger />
              <SelectContent>
                <SelectItem value={NONE}>{m.credentialNone}</SelectItem>
                {(credentials ?? []).map((c) => (
                  <SelectItem key={c.id} value={c.id}>
                    {credentialLabel(c)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <FieldDescription>
              {credentials === undefined ? (
                <Trans
                  id="registry-common.edit.credential-hidden"
                  comment="Helper text of the upstream credential field when the person can't list upstream credentials. The code part is a permission key, shown as written."
                >
                  Listing upstream credentials requires the{" "}
                  <code className="text-mono">credentials:read</code>{" "}
                  permission, so you can't change the upstream credential here.
                </Trans>
              ) : (
                <>
                  {m.credentialHelp}{" "}
                  {credentialsHref ? (
                    <Link href={credentialsHref}>{cm.credentialsLink}</Link>
                  ) : null}
                </>
              )}
            </FieldDescription>
          </CreateEditField>
        </>
      ) : (
        <CreateEditField name="strict_mode">
          <Switch
            name="strict_mode"
            defaultChecked={strictNow}
            description={m.strictHelp}
            {...(licensed === false
              ? { unavailable: { reason: m.strictLocked } }
              : {})}
          >
            {m.strictLabel}
          </Switch>
        </CreateEditField>
      )}

      <CreateEditField name="retention_days">
        <FieldLabel>{m.retentionLabel}</FieldLabel>
        <NumberInput
          name="retention_days"
          defaultValue={registry.retention_days}
          min={1}
          max={3650}
          unit={m.retentionUnit}
        />
        <FieldDescription>{m.retentionHelp}</FieldDescription>
      </CreateEditField>

      {fields.map((f) => (
        <SettingControl key={f.key} field={f} registry={registry} />
      ))}
    </CreateEditDialog>
  );
}

function SettingControl({
  field,
  registry,
}: {
  field: SettingField;
  registry: Registry;
}) {
  const name = settingName(field.key);
  const current = fieldValue(registry.settings, field);
  if (field.type === "switch")
    return (
      <CreateEditField name={name}>
        <Switch
          name={name}
          defaultChecked={current === true}
          description={field.help}
        >
          {field.label}
        </Switch>
      </CreateEditField>
    );
  if (field.type === "select")
    return (
      <CreateEditField name={name}>
        <FieldLabel>{field.label}</FieldLabel>
        <Select name={name} defaultValue={String(current)}>
          <SelectTrigger />
          <SelectContent>
            {field.options.map((o) => (
              <SelectItem key={o.value} value={o.value}>
                {o.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <FieldDescription>{field.help}</FieldDescription>
      </CreateEditField>
    );
  return (
    <CreateEditField name={name}>
      <FieldLabel>{field.label}</FieldLabel>
      <NumberInput
        name={name}
        {...(current !== "" ? { defaultValue: Number(current) } : {})}
        min={field.min}
        max={field.max}
      />
      <FieldDescription>{field.help}</FieldDescription>
    </CreateEditField>
  );
}
