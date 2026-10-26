import { useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { AffixInput } from "@/components/affix-input";
import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog } from "@/components/confirm-dialog";
import {
  CreateEditField,
  type CreateEditResult,
  type FormErrors,
  type NavigationBlocker,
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
import { settingName } from "./form-fields";
import { HostnamesDrawer } from "./hostnames-drawer";
import { useHostnamesMessages } from "./hostnames.messages";
import { RegistryFormShell } from "./form-shell";
import { serverError } from "./server-error";
import { useEditMessages } from "./edit-copy";
import {
  NAME_MAX,
  credentialLabel,
  validateDisplayName,
  validateRetention,
  validateUpstreamUrl,
} from "./registry-model";
import { SettingControl } from "./setting-control";
import {
  mergeSettings,
  settingFields,
  validateInt,
  widensPublishers,
  type FieldInput,
} from "./settings-model";
import { useDeliveryContext } from "./use-delivery";

const NONE = "none";

/** A save held back until the person confirms it. */
type Pending = {
  run: () => Promise<CreateEditResult>;
  resolve: (result: CreateEditResult) => void;
};
const text = (v: FormDataEntryValue | null) => (typeof v === "string" ? v : "");

export interface EditRegistryFormProps {
  registry: Registry;
  tenantId: string;
  tenantName: string;
  /** Mirrors: undefined when this person cannot list credentials. */
  credentials?: readonly UpstreamCredential[] | undefined;
  credentialsHref?: string | undefined;
  allowlistHref?: string | undefined;
  /** Where the tenant's object storage is set up, for the delivery mode help. */
  storageHref?: string | undefined;
  /** The router's blocker, for the page form's unsaved-changes guard. */
  navigationBlocker?: NavigationBlocker | undefined;
  onClose: () => void;
  onSaved: (registry: Registry) => void;
}

/**
 * Edit for both kinds: only what the API patches (name, upstream and credential, retention, strict mode, the ecosystem's
 * settings and the delivery mode), and only the changed fields are sent. Identity fields are not offered. The form is always a
 * page, so every registry is edited the same way.
 */
export function EditRegistryForm({
  registry,
  tenantId,
  tenantName,
  credentials,
  credentialsHref,
  allowlistHref,
  storageHref,
  navigationBlocker,
  onClose,
  onSaved,
}: EditRegistryFormProps) {
  const update = useUpdateRegistry(tenantId);
  const m = useEditMessages();
  const cm = useCreateMessages();
  const hm = useHostnamesMessages();
  const describe = useApiErrorCopy();
  const [hostnamesOpen, setHostnamesOpen] = useState(false);
  const [saved, setSaved] = useState<Registry | null>(null);
  const [pending, setPending] = useState<Pending | null>(null);
  const ask = (run: Pending["run"]) =>
    new Promise<CreateEditResult>((resolve) => setPending({ run, resolve }));
  const mirror = registry.kind === "mirror";
  const delivery = useDeliveryContext(tenantId, registry.delivery_capability);
  const fields = settingFields(
    registry.ecosystem,
    registry.kind,
    registry.settings,
    delivery,
  );
  const hostname =
    registry.addressing === "hostname" ? registry.hostname : undefined;
  const count = (mirror ? 4 : 3) + fields.length + (hostname ? 1 : 0);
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
    } else {
      const strict = values.get("strict_mode") === "on";
      if (strict !== strictNow) input.strict_mode = strict;
    }
    const retention = text(values.get("retention_days")).trim();
    if (retention && Number(retention) !== registry.retention_days)
      input.retention_days = Number(retention);
    const inputs: Record<string, FieldInput> = {};
    for (const f of fields) {
      // A control that isn't available sends nothing, so it can't change.
      if (f.type === "select" && f.disabled) continue;
      const raw = values.get(settingName(f.key));
      inputs[f.key] =
        f.type === "list" || f.type === "choices"
          ? values.getAll(settingName(f.key)).map(text)
          : f.type === "switch"
            ? raw === "on"
            : text(raw).trim();
    }
    const settings = mergeSettings(registry, fields, inputs);
    if (settings) input.settings = settings;
    if (Object.keys(input).length === 0)
      return { ok: false, error: { message: m.nothing } };
    const run = async (): Promise<CreateEditResult> => {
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
    // Accepting more signers than before is asked about first, as the Policies screen does for a tenant's list.
    return widensPublishers(registry, fields, inputs) ? ask(run) : run();
  };

  return (
    <>
      <RegistryFormShell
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
        {...(navigationBlocker ? { navigationBlocker } : {})}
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

        {hostname ? (
          <CreateEditField name="hostname">
            <FieldLabel>{m.hostnameLabel}</FieldLabel>
            <AffixInput
              identifier
              readOnly
              copyable
              copyNoun={m.hostnameLabel}
              value={hostname}
              autoComplete="off"
              inputMode="text"
            />
            <FieldDescription>{hm.hostnameHelp}</FieldDescription>
            <div>
              <Button type="button" onClick={() => setHostnamesOpen(true)}>
                {hm.manage}
              </Button>
            </div>
          </CreateEditField>
        ) : null}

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
                    permission, so you can't change the upstream credential
                    here.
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
          <SettingControl
            key={f.key}
            field={f}
            settings={registry.settings}
            storageHref={storageHref}
          />
        ))}
      </RegistryFormShell>
      {hostname ? (
        <HostnamesDrawer
          registry={registry}
          tenantId={tenantId}
          tenantName={tenantName}
          open={hostnamesOpen}
          onOpenChange={setHostnamesOpen}
        />
      ) : null}
      {pending ? (
        <ConfirmDialog
          open
          onOpenChange={(open) => {
            if (open) return;
            pending.resolve({ ok: false, error: { message: m.notSaved } });
            setPending(null);
          }}
          title={m.widenTitle}
          scope={<Chip>{m.scope(tenantName)}</Chip>}
          effect={m.widenEffect}
          confirmLabel={m.widenConfirm}
          target={{ kind: "single", name: registry.display_name }}
          impact={{
            tenantCount: 1,
            cachedItemCount: 0,
            credentialLastUsedAt: null,
          }}
          onConfirm={async () => {
            const result = await pending.run();
            pending.resolve(result);
            setPending(null);
          }}
        />
      ) : null}
    </>
  );
}
