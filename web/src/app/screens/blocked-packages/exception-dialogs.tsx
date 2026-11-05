import { useState, type ReactNode } from "react";

import { Checkbox } from "@/components/checkbox";
import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog } from "@/components/confirm-dialog";
import { DateTimePicker, resolveZone } from "@/components/datetime-picker";
import { NumberInput } from "@/components/number-input";
import {
  CreateEditDialog,
  CreateEditField,
  type CreateEditResult,
  type FormErrors,
} from "@/components/create-edit-form";
import { Field, FieldDescription, FieldLabel } from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import { Radio, RadioGroup } from "@/components/radio";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { Switch } from "@/components/switch";
import { TextInput } from "@/components/text-input";
import { Textarea } from "@/components/textarea";
import { useToast } from "@/components/toast";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useBlockedArtifact } from "../../lib/queries/blocked-artifacts";
import { useExceptionWrites } from "../../lib/queries/governance-exceptions";
import type { BlockedEntry } from "../../lib/types-blocked";
import { PACKAGE_SEARCH_ECOSYSTEMS } from "../../lib/types-packages";
import type { GovernanceException } from "../../lib/types-shell";
import { useTimeZonePreference } from "../../lib/use-time-zone";
import { ecosystemLabel } from "../package-browser/ecosystem-map";
import { AdvisoryRef } from "./advisory-ref";
import { packageIdentity, referenceViews } from "./blocked-logic";
import { useBlockedMessages } from "./blocked-packages.messages";
import { useOverrideMessages } from "./overrides.messages";
import {
  CUSTOM_DAYS_MAX,
  CUSTOM_DAYS_MIN,
  EXPIRY_CHOICES,
  REASON_MAX,
  blockReasonProblem,
  buildBlockBody,
  buildExceptionBody,
  effectiveScope,
  initialForm,
  narrowScope,
  validateException,
  type AppliesTo,
  type ExceptionExpiry,
  type ExceptionForm,
  type ScopeMode,
} from "./exception-logic";

// Server field names to this form's field names.
const FIELD_OF: Record<string, string> = {
  reason: "reason",
  expires_at: "expires",
  accepted_advisory_ids: "advisories",
};

export interface AddExceptionDialogProps {
  tenantID: string;
  tenantName: string;
  entry: BlockedEntry;
  onClose: () => void;
}

/** Lets a blocked package through: which versions, which checks, for how long, and why. */
export function AddExceptionDialog({
  tenantID,
  tenantName,
  entry,
  onClose,
}: AddExceptionDialogProps) {
  const t = useBlockedMessages();
  const errorCopy = useApiErrorCopy();
  const { add } = useExceptionWrites(tenantID);
  const [form, setForm] = useState<ExceptionForm>(() => initialForm(entry));
  const patch = (p: Partial<ExceptionForm>) => setForm((f) => ({ ...f, ...p }));

  const narrow = narrowScope(entry.gate);
  const scope = effectiveScope(entry.gate, form.scopeMode);
  const showAdvisories = scope === "advisory" && entry.reference_ids.length > 0;
  // The row menu opens this with list data only; the detail adds the advisories' titles and links.
  const detail = useBlockedArtifact(tenantID, entry.id);
  const refs = referenceViews({
    reference_ids: entry.reference_ids,
    references: detail.data?.references ?? entry.references,
  });
  const [zone] = useTimeZonePreference();
  const iana = resolveZone(zone);

  const expiryLabel: Record<ExceptionExpiry, string> = {
    never: t.expiryNever,
    "30d": t.expiry30,
    "90d": t.expiry90,
    "1y": t.expiry365,
    "custom-days": t.expiryCustomDays,
    "custom-date": t.expiryCustomDate,
  };

  const validate = (): FormErrors => {
    const problems = validateException(entry, form);
    const errors: Record<string, ReactNode> = {};
    if (problems.expires) {
      const message =
        problems.expires === "days-invalid"
          ? t.expiryDaysInvalid(CUSTOM_DAYS_MIN, CUSTOM_DAYS_MAX)
          : problems.expires === "date-required"
            ? t.expiryDateRequired
            : t.expiryDatePast;
      errors[form.expiry === "custom-days" ? "expiresDays" : "expiresDate"] =
        message;
    }
    if (problems.reason)
      errors.reason =
        problems.reason === "reason-required"
          ? t.reasonRequired
          : t.reasonTooLong(REASON_MAX);
    if (problems.advisories) errors.advisories = t.noAdvisoriesChosen;
    return errors;
  };

  const onSubmit = async (): Promise<CreateEditResult> => {
    try {
      await add.mutateAsync(buildExceptionBody(entry, form, new Date()));
      return { ok: true, message: t.addedToast };
    } catch (error) {
      const fields: Record<string, ReactNode> = {};
      if (error instanceof APIError && error.status === 422)
        for (const d of error.details ?? []) {
          const key =
            d.field === "expires_at"
              ? form.expiry === "custom-days"
                ? "expiresDays"
                : form.expiry === "custom-date"
                  ? "expiresDate"
                  : "expires"
              : FIELD_OF[d.field];
          if (key && !fields[key]) fields[key] = d.message;
        }
      return {
        ok: false,
        error: {
          message: (
            <>
              {t.addFailed} {errorCopy(error).reason}
            </>
          ),
          ...(Object.keys(fields).length > 0 ? { fields } : {}),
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
      title={t.addTitle}
      description={t.addDescription}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      fieldCount={4}
      submitLabel={t.addSubmit}
      validate={validate}
      onSubmit={onSubmit}
      onSuccess={() => onClose()}
      size="lg"
    >
      <CreateEditField name="appliesTo">
        <FieldLabel>{t.appliesLabel}</FieldLabel>
        <RadioGroup
          aria-label={t.appliesLabel}
          value={form.appliesTo}
          onValueChange={(v) => {
            if (v) patch({ appliesTo: v as AppliesTo });
          }}
        >
          <Radio value="version" disabled={!entry.version}>
            {t.appliesThisVersion}
          </Radio>
          <Radio value="package">{t.appliesEveryVersion(entry.name)}</Radio>
        </RadioGroup>
      </CreateEditField>

      {narrow ? (
        <CreateEditField name="scope">
          <FieldLabel>{t.scopeLabel}</FieldLabel>
          <RadioGroup
            aria-label={t.scopeLabel}
            value={form.scopeMode}
            onValueChange={(v) => {
              if (v) patch({ scopeMode: v as ScopeMode });
            }}
          >
            <Radio value="check">
              {narrow === "min_age"
                ? t.scopeOnlyReleaseAge
                : narrow === "reputation"
                  ? t.scopeOnlyReputation
                  : narrow === "signature"
                    ? t.scopeOnlySignature
                    : narrow === "attestation"
                      ? t.scopeOnlyAttestation
                      : t.scopeOnlyThis}
            </Radio>
            <Radio value="all">{t.scopeAllChecks}</Radio>
          </RadioGroup>
        </CreateEditField>
      ) : null}

      {showAdvisories ? (
        <CreateEditField name="advisories">
          <FieldLabel>{t.advisoriesLabel}</FieldLabel>
          <Switch
            checked={form.limitAdvisories}
            onCheckedChange={(on) => patch({ limitAdvisories: on })}
            description={
              form.limitAdvisories ? t.acceptOnlyHelp : t.acceptAnyHelp
            }
          >
            {t.acceptOnlyToggle}
          </Switch>
          {form.limitAdvisories ? (
            <div className="grid gap-2 pt-2">
              {refs.map((r) => (
                <Checkbox
                  key={r.id}
                  checked={form.advisoryIDs.includes(r.id)}
                  onCheckedChange={(on) =>
                    patch({
                      advisoryIDs: on
                        ? [...form.advisoryIDs, r.id]
                        : form.advisoryIDs.filter((x) => x !== r.id),
                    })
                  }
                >
                  <AdvisoryRef reference={r} />
                </Checkbox>
              ))}
            </div>
          ) : null}
        </CreateEditField>
      ) : null}

      <CreateEditField name="expires">
        <FieldLabel>{t.expiresLabel}</FieldLabel>
        <Select
          value={form.expiry}
          onValueChange={(v) => {
            if (v) patch({ expiry: v as ExceptionExpiry });
          }}
        >
          <SelectTrigger />
          <SelectContent>
            {EXPIRY_CHOICES.map((c) => (
              <SelectItem key={c} value={c}>
                {expiryLabel[c]}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <FieldDescription>{t.expiresHelp}</FieldDescription>
      </CreateEditField>

      {form.expiry === "custom-days" ? (
        <CreateEditField name="expiresDays">
          <FieldLabel>{t.expiryDaysLabel}</FieldLabel>
          <NumberInput
            name="expiresDays"
            value={form.expiryDays}
            min={CUSTOM_DAYS_MIN}
            max={CUSTOM_DAYS_MAX}
            onValueChange={(v) => patch({ expiryDays: v })}
          />
        </CreateEditField>
      ) : null}

      {form.expiry === "custom-date" ? (
        <CreateEditField name="expiresDate">
          <FieldLabel>{t.expiryDateLabel}</FieldLabel>
          <DateTimePicker
            name="expiresDate"
            granularity="date"
            allow="any"
            timeZone={iana}
            value={form.expiryDate}
            onValueChange={(v) => patch({ expiryDate: v })}
          />
        </CreateEditField>
      ) : null}

      <CreateEditField name="reason" required>
        <FieldLabel>{t.reasonLabel}</FieldLabel>
        <Textarea
          name="reason"
          value={form.reason}
          onValueChange={(v) => patch({ reason: v })}
          limit={REASON_MAX}
        />
        <FieldDescription>{t.reasonHelp}</FieldDescription>
      </CreateEditField>
    </CreateEditDialog>
  );
}

export interface BlockPackageDialogProps {
  tenantID: string;
  tenantName: string;
  onClose: () => void;
}

/** Blocks a package by hand: every pull of the version (of every version when none is given) is refused. */
export function BlockPackageDialog({
  tenantID,
  tenantName,
  onClose,
}: BlockPackageDialogProps) {
  const t = useBlockedMessages();
  const o = useOverrideMessages();
  const errorCopy = useApiErrorCopy();
  const { block } = useExceptionWrites(tenantID);
  const [ecosystem, setEcosystem] = useState("");
  const [name, setName] = useState("");
  const [version, setVersion] = useState("");
  const [reason, setReason] = useState("");

  const validate = (): FormErrors => {
    const errors: Record<string, ReactNode> = {};
    if (!ecosystem) errors.ecosystem = o.blockEcosystemRequired;
    if (!name.trim()) errors.name = o.blockNameRequired;
    const problem = blockReasonProblem(reason);
    if (problem)
      errors.reason =
        problem === "reason-required"
          ? t.reasonRequired
          : t.reasonTooLong(REASON_MAX);
    return errors;
  };

  const onSubmit = async (): Promise<CreateEditResult> => {
    try {
      await block.mutateAsync(
        buildBlockBody(
          {
            ecosystem,
            name: name.trim(),
            ...(version.trim() ? { version: version.trim() } : {}),
          },
          reason,
        ),
      );
      return { ok: true, message: t.blockedToast };
    } catch (error) {
      const fields: Record<string, ReactNode> = {};
      if (error instanceof APIError && error.status === 422)
        for (const d of error.details ?? []) {
          if (
            (d.field === "ecosystem" ||
              d.field === "name" ||
              d.field === "version" ||
              d.field === "reason") &&
            !fields[d.field]
          )
            fields[d.field] = d.message;
        }
      return {
        ok: false,
        error: {
          message: (
            <>
              {t.blockFailed} {errorCopy(error).reason}
            </>
          ),
          ...(Object.keys(fields).length > 0 ? { fields } : {}),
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
      title={o.blockPackageTitle}
      description={o.blockPackageDescription}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      fieldCount={4}
      submitLabel={o.blockPackageSubmit}
      validate={validate}
      onSubmit={onSubmit}
      onSuccess={() => onClose()}
      size="lg"
    >
      <CreateEditField name="ecosystem" required>
        <FieldLabel>{o.blockEcosystemLabel}</FieldLabel>
        <Select
          value={ecosystem}
          onValueChange={(v) => {
            if (v) setEcosystem(v);
          }}
        >
          <SelectTrigger />
          <SelectContent>
            {PACKAGE_SEARCH_ECOSYSTEMS.map((e) => (
              <SelectItem key={e} value={e}>
                {ecosystemLabel(e)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </CreateEditField>

      <CreateEditField name="name" required>
        <FieldLabel>{o.blockNameLabel}</FieldLabel>
        <TextInput
          name="name"
          autoComplete="off"
          spellCheck={false}
          className="font-mono"
          value={name}
          onChange={(event) => setName(event.currentTarget.value)}
        />
      </CreateEditField>

      <CreateEditField name="version">
        <FieldLabel>{o.blockVersionLabel}</FieldLabel>
        <TextInput
          name="version"
          autoComplete="off"
          spellCheck={false}
          className="font-mono"
          value={version}
          onChange={(event) => setVersion(event.currentTarget.value)}
        />
        <FieldDescription>{o.blockVersionHelp}</FieldDescription>
      </CreateEditField>

      <CreateEditField name="reason" required>
        <FieldLabel>{t.reasonLabel}</FieldLabel>
        <Textarea
          name="reason"
          value={reason}
          onValueChange={setReason}
          limit={REASON_MAX}
        />
        <FieldDescription>{o.blockReasonHelp}</FieldDescription>
      </CreateEditField>
    </CreateEditDialog>
  );
}

export interface RemoveExceptionDialogProps {
  tenantID: string;
  tenantName: string;
  exception: GovernanceException;
  onClose: () => void;
}

/** Removes the exception, so the package is checked (and possibly blocked) again. */
export function RemoveExceptionDialog({
  tenantID,
  tenantName,
  exception,
  onClose,
}: RemoveExceptionDialogProps) {
  const t = useBlockedMessages();
  const errorCopy = useApiErrorCopy();
  const toast = useToast();
  const { remove } = useExceptionWrites(tenantID);
  const [reason, setReason] = useState("");
  const [error, setError] = useState<ReactNode>(null);
  const identity = exception.version
    ? packageIdentity(exception)
    : t.appliesEveryVersion(exception.name);

  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.removeTitle}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      effect={t.removeEffect(identity)}
      consequences={[t.removeConsequenceAudit]}
      confirmLabel={t.removeConfirm}
      target={{ kind: "single", name: exception.name }}
      impact={{
        tenantCount: 1,
        cachedItemCount: 0,
        credentialLastUsedAt: null,
      }}
      fields={
        <Field optional>
          <FieldLabel>{t.removeReasonLabel}</FieldLabel>
          <Textarea
            value={reason}
            onValueChange={setReason}
            limit={REASON_MAX}
          />
        </Field>
      }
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
            {t.removeFailed} {errorCopy(e).reason}
          </>,
        )
      }
      onConfirm={async () => {
        setError(null);
        await remove.mutateAsync({
          ecosystem: exception.ecosystem,
          ...(exception.hosted ? { hosted: true } : {}),
          name: exception.name,
          ...(exception.version ? { version: exception.version } : {}),
          ...(reason.trim() ? { reason: reason.trim() } : {}),
        });
        toast.success(t.removedToast);
        onClose();
      }}
    />
  );
}
