import { useState } from "react";

import { Chip } from "@/components/chip-scoped-label";
import {
  CreateEditDialog,
  CreateEditField,
  type CreateEditResult,
  type FormErrors,
} from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import { TextInput } from "@/components/text-input";
import { Textarea } from "@/components/textarea";

import { APIError } from "../../../lib/api";
import { useApiErrorCopy } from "../../../lib/api-error-copy";
import { useAddAllowlistEntry } from "../../../lib/queries/network-allowlist";
import type { AllowlistEntry } from "../../../lib/types-network-allowlist";
import {
  DESCRIPTION_MAX,
  checkPrefix,
  descriptionLength,
  isDuplicate,
} from "./network-allowlist-model";
import type { AllowlistMessages } from "./network-allowlist.messages";

const text = (v: FormDataEntryValue | null) => (typeof v === "string" ? v : "");

export interface AddAllowlistDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  orgId: string;
  orgName: string;
  /** What is on the list now, so a duplicate is caught before asking the server. */
  entries: readonly AllowlistEntry[];
  messages: AllowlistMessages;
}

/**
 * Add: a range or hostname and an optional description. The range is checked the way the server checks it (and shown
 * as the server will store it); whatever the server still refuses is shown on the field it names.
 */
export function AddAllowlistDialog({
  open,
  onOpenChange,
  orgId,
  orgName,
  entries,
  messages: t,
}: AddAllowlistDialogProps) {
  const errorCopy = useApiErrorCopy();
  const add = useAddAllowlistEntry(orgId);
  const [typed, setTyped] = useState("");
  const check = typed.trim() === "" ? null : checkPrefix(typed);
  const storedAs =
    check?.ok && check.prefix !== typed.trim() ? check.prefix : null;

  const validate = (values: FormData): FormErrors => {
    const errors: Record<string, string> = {};
    const result = checkPrefix(text(values.get("prefix")));
    if (!result.ok) errors.prefix = t.problem(result.problem);
    else if (isDuplicate(result.prefix, entries)) errors.prefix = t.duplicate;
    if (descriptionLength(text(values.get("description"))) > DESCRIPTION_MAX)
      errors.description = t.descriptionTooLong;
    return errors;
  };

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    const description = text(values.get("description")).trim();
    try {
      const entry = await add.mutateAsync({
        prefix: text(values.get("prefix")).trim(),
        ...(description ? { description } : {}),
      });
      return { ok: true, message: t.added(entry.prefix) };
    } catch (error) {
      const failed = (reason: string) => (
        <>
          {t.addFailed} {reason}
        </>
      );
      if (error instanceof APIError && error.status === 403) {
        const full = error.code === "quota_exceeded";
        return {
          ok: false,
          error: {
            message: failed(full ? t.addFull : t.addUnlicensed),
          },
        };
      }
      if (
        error instanceof APIError &&
        (error.status === 409 || error.status === 422)
      ) {
        const fields: Record<string, string> = {};
        for (const d of error.details ?? [])
          if (d.field === "prefix" || d.field === "description")
            fields[d.field] = d.message;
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
        if (!next) setTyped("");
        onOpenChange(next);
      }}
      title={t.addTitle}
      description={t.addDescription}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      fieldCount={2}
      submitLabel={t.addSubmit}
      validate={validate}
      onSubmit={onSubmit}
      size="lg"
    >
      <InlineAlert tone="warning">{t.addWarning}</InlineAlert>
      <CreateEditField name="prefix" required>
        <FieldLabel>{t.prefixLabel}</FieldLabel>
        <TextInput
          name="prefix"
          autoComplete="off"
          inputMode="text"
          spellCheck={false}
          className="font-mono"
          value={typed}
          onChange={(event) => setTyped(event.currentTarget.value)}
        />
        <FieldDescription>
          {storedAs ? t.storedAs(storedAs) : t.prefixHelp}
        </FieldDescription>
      </CreateEditField>
      <CreateEditField name="description">
        <FieldLabel>{t.descriptionLabel}</FieldLabel>
        <Textarea name="description" limit={DESCRIPTION_MAX} />
        <FieldDescription>{t.descriptionHelp}</FieldDescription>
      </CreateEditField>
    </CreateEditDialog>
  );
}
