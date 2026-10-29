import { useState } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  CreateEditDialog,
  CreateEditField,
  type CreateEditResult,
  type FormErrors,
  type ResultStepApi,
} from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { Textarea } from "@/components/textarea";
import { TextInput } from "@/components/text-input";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useAddSigningKey } from "../../lib/queries/signing-keys";
import type { Registry, SigningKeyType } from "../../lib/types-registries";
import { signingKeyTypesFor } from "./signing-keys-model";
import {
  useSigningKeysMessages,
  type SigningKeysMessages,
} from "./signing-keys.messages";

const text = (v: FormDataEntryValue | null) => (typeof v === "string" ? v : "");

/** The fields of the form the server can name in a refusal. */
const FIELDS = ["key_type", "label", "public_key"];

/** After registering, what registering changed (the first RSA key on a hosted apk registry turns checking on). */
function Notice({
  warnings,
  api,
  t,
}: {
  warnings: readonly string[];
  api: ResultStepApi;
  t: SigningKeysMessages;
}) {
  return (
    <div className="grid gap-4">
      <InlineAlert tone="warning" title={t.warningsTitle(warnings.length)}>
        <ul className="m-0 grid list-none gap-1 p-0">
          {warnings.map((w) => (
            <li key={w}>{w}</li>
          ))}
        </ul>
      </InlineAlert>
      <div>
        <Button variant="primary" onClick={api.close}>
          {t.done}
        </Button>
      </div>
    </div>
  );
}

/**
 * Registers a public key on a registry, in a dialog. The kinds of key offered are the ones the registry takes; the
 * server's own complaints about the key land under the field they name, and what registering changes is shown before the
 * dialog closes.
 */
export function AddKeyDialog({
  open,
  onOpenChange,
  registry,
  tenantId,
  tenantName,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  registry: Registry;
  tenantId: string;
  tenantName: string;
}) {
  const t = useSigningKeysMessages();
  const errorCopy = useApiErrorCopy();
  const add = useAddSigningKey(tenantId, registry.id);
  const types = signingKeyTypesFor(registry);
  const first: SigningKeyType = types[0] ?? "openpgp";
  const [type, setType] = useState<SigningKeyType>(first);

  const validate = (values: FormData): FormErrors => {
    const errors: Record<string, string> = {};
    if (type === "rsa" && !text(values.get("label")).trim())
      errors.label = t.labelRequired;
    if (!text(values.get("public_key")).trim())
      errors.public_key = t.publicKeyRequired;
    return errors;
  };

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    const label = text(values.get("label")).trim();
    try {
      const result = await add.mutateAsync({
        key_type: type,
        ...(label ? { label } : {}),
        public_key: text(values.get("public_key")).trim(),
      });
      const warnings = result.warnings ?? [];
      return {
        ok: true,
        message: t.added(result.data.length),
        ...(warnings.length > 0
          ? {
              next: (api: ResultStepApi) => (
                <Notice warnings={warnings} api={api} t={t} />
              ),
            }
          : {}),
      };
    } catch (error) {
      const failed = (reason: string) => (
        <>
          {t.addFailedTitle}. {reason}
        </>
      );
      if (
        error instanceof APIError &&
        (error.status === 409 || error.status === 422)
      ) {
        const fields: Record<string, string> = {};
        for (const d of error.details ?? [])
          if (FIELDS.includes(d.field)) fields[d.field] ??= d.message;
        if (Object.keys(fields).length > 0)
          return {
            ok: false,
            error: { message: failed(errorCopy(error).reason), fields },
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
      onOpenChange={(next) => {
        if (!next) setType(first);
        onOpenChange(next);
      }}
      title={t.addTitle}
      description={t.addDescription}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      fieldCount={types.length > 1 ? 3 : 2}
      submitLabel={t.add}
      validate={validate}
      onSubmit={onSubmit}
      size="lg"
    >
      {types.length > 1 ? (
        <CreateEditField name="key_type">
          <FieldLabel>{t.typeLabel}</FieldLabel>
          <Select
            name="key_type"
            value={type}
            onValueChange={(v) => {
              if (v) setType(v as SigningKeyType);
            }}
          >
            <SelectTrigger />
            <SelectContent>
              {types.map((k) => (
                <SelectItem key={k} value={k}>
                  {t.typeName(k)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </CreateEditField>
      ) : null}
      <CreateEditField name="label" optional={type !== "rsa"}>
        <FieldLabel>{t.labelLabel}</FieldLabel>
        <TextInput name="label" autoComplete="off" inputMode="text" />
        <FieldDescription>{t.labelHelp(type)}</FieldDescription>
      </CreateEditField>
      <CreateEditField name="public_key" required>
        <FieldLabel>{t.publicKeyLabel}</FieldLabel>
        <Textarea name="public_key" />
        <FieldDescription>{t.publicKeyHelp(type)}</FieldDescription>
      </CreateEditField>
    </CreateEditDialog>
  );
}
