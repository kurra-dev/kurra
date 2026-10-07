import { useEffect, useMemo, useState } from "react";

import { Button } from "@/components/button";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";
import { NumberInput } from "@/components/number-input";
import {
  SettingsRow,
  SettingsRowControl,
  SettingsRowDescription,
  SettingsRowLabel,
  SettingsRowMessage,
} from "@/components/settings-row";
import { toast } from "@/components/toast";

import { useApiErrorCopy } from "../../../lib/api-error-copy";
import { useAuth } from "../../../lib/auth";
import {
  useOrgSettingsMap,
  usePatchOrgSettings,
} from "../../../lib/queries/org-settings";
import { planLacks, useEntitlements } from "../../../lib/queries/shell";
import { APIError } from "../../../lib/api";
import { useOrgSettingsMessages } from "../org-settings.messages";
import { SaveForm } from "../save-form";
import type { OrgSettingsSectionProps } from "../section-access";
import {
  TOKEN_CEILING_KEY,
  TTL_MAX,
  TTL_MIN,
  WI_TTL_KEY,
  limitsChanged,
  limitsPatch,
  readLimits,
  validateLimits,
  type LimitsValues,
} from "./limits-model";
import { useLimitsMessages } from "./limits.messages";

export const ORG_SETTINGS_READ = "org_settings:read";
export const ORG_SETTINGS_WRITE = "org_settings:write";

/**
 * The organization's operational limits: the token lifetime ceiling and the workload identity token lifetime. Both are
 * keys of the organization settings map, saved together as a PATCH of the keys that changed, so this section never
 * overwrites what Policies saved. Read-only with org_settings:read; saving needs org_settings:write.
 */
export function Limits({
  navigationBlocker,
  onDirtyChange,
}: OrgSettingsSectionProps) {
  const t = useLimitsMessages();
  const shell = useOrgSettingsMessages();
  const apiCopy = useApiErrorCopy();
  const { me } = useAuth();
  const orgId = me.organization.id;
  const canWrite = me.permissions.includes(ORG_SETTINGS_WRITE);

  const settings = useOrgSettingsMap(orgId, true);
  const entitlements = useEntitlements(orgId);
  const patch = usePatchOrgSettings(orgId);
  const wiLocked = planLacks(entitlements.data, "workload_identity");

  const saved = useMemo(() => readLimits(settings.data ?? {}), [settings.data]);
  const [draft, setDraft] = useState<LimitsValues | null>(null);
  const [submitted, setSubmitted] = useState(false);
  const [serverFields, setServerFields] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState<string | null>(null);

  const values = draft ?? saved;
  const dirty = canWrite && draft !== null && limitsChanged(saved, draft);
  useEffect(() => onDirtyChange(dirty), [dirty, onDirtyChange]);
  useEffect(() => () => onDirtyChange(false), [onDirtyChange]);

  const problems = validateLimits(values);
  const ceilingError =
    serverFields[TOKEN_CEILING_KEY] ??
    (submitted && problems.includes("ceiling") ? t.ceilingInvalid : undefined);
  const ttlError =
    serverFields[WI_TTL_KEY] ??
    (submitted && problems.includes("ttl") ? t.ttlInvalid : undefined);

  const edit = (change: Partial<LimitsValues>, key: string) => {
    setDraft({ ...values, ...change });
    setServerFields(({ [key]: _gone, ...rest }) => {
      void _gone;
      return rest;
    });
  };

  const discard = () => {
    setDraft(null);
    setSubmitted(false);
    setServerFields({});
    setFormError(null);
  };

  const save = async () => {
    setSubmitted(true);
    setServerFields({});
    setFormError(null);
    if (problems.length > 0) return;
    try {
      await patch.mutateAsync(limitsPatch(saved, values));
      toast.success(t.saved);
      discard();
    } catch (failure) {
      const fields: Record<string, string> = {};
      if (failure instanceof APIError && failure.status === 422)
        for (const d of failure.details ?? []) fields[d.field] = d.message;
      if (Object.keys(fields).length > 0) {
        setServerFields(fields);
        return;
      }
      setFormError(shell.saveFailed(apiCopy(failure).reason));
    }
  };

  if (settings.isPending) {
    return (
      <div className="flex min-h-24 items-center justify-center">
        <Spinner label={t.loading} />
      </div>
    );
  }
  if (settings.isError) {
    return (
      <InlineAlert tone="error" insertion="dynamic">
        <strong>{t.loadFailed}</strong>{" "}
        <span>{apiCopy(settings.error).reason}</span>{" "}
        <Button onClick={() => void settings.refetch()}>{shell.retry}</Button>
      </InlineAlert>
    );
  }

  const readOnly = canWrite
    ? {}
    : { unavailable: { reason: t.readOnlyReason } };
  return (
    <div className="grid min-w-0 gap-4" data-slot="org-settings-limits">
      <SaveForm
        label={t.formLabel}
        dirty={dirty}
        saving={patch.isPending}
        error={formError}
        onSave={save}
        onDiscard={discard}
        navigationBlocker={navigationBlocker}
      >
        <SettingsRow
          label={t.ceilingLabel}
          apply="save"
          dirty={dirty && values.ceilingDays !== saved.ceilingDays}
          saving={patch.isPending}
          {...readOnly}
          {...(ceilingError ? { error: ceilingError } : {})}
        >
          <SettingsRowLabel />
          <SettingsRowDescription>{t.ceilingHelp}</SettingsRowDescription>
          <SettingsRowControl>
            {({ id, readOnly: ro, unavailable, ...rest }) => (
              <NumberInput
                {...rest}
                id={id}
                name={TOKEN_CEILING_KEY}
                value={values.ceilingDays}
                min={1}
                unit={t.ceilingUnit}
                readOnly={ro}
                {...(unavailable ? { unavailable } : {})}
                invalid={ceilingError !== undefined}
                onValueChange={(next) =>
                  edit({ ceilingDays: next }, TOKEN_CEILING_KEY)
                }
              />
            )}
          </SettingsRowControl>
          {ceilingError ? (
            <SettingsRowMessage>{ceilingError}</SettingsRowMessage>
          ) : null}
        </SettingsRow>

        <SettingsRow
          label={t.ttlLabel}
          apply="save"
          dirty={dirty && values.ttlSeconds !== saved.ttlSeconds}
          saving={patch.isPending}
          {...(wiLocked ? { locked: { feature: t.ttlFeature } } : readOnly)}
          {...(ttlError ? { error: ttlError } : {})}
        >
          <SettingsRowLabel />
          <SettingsRowDescription>{t.ttlHelp}</SettingsRowDescription>
          <SettingsRowControl>
            {({ id, readOnly: ro, unavailable, ...rest }) => (
              <NumberInput
                {...rest}
                id={id}
                name={WI_TTL_KEY}
                value={values.ttlSeconds}
                min={TTL_MIN}
                max={TTL_MAX}
                unit={t.ttlUnit}
                readOnly={ro || wiLocked}
                {...(unavailable ? { unavailable } : {})}
                invalid={ttlError !== undefined}
                onValueChange={(next) => edit({ ttlSeconds: next }, WI_TTL_KEY)}
              />
            )}
          </SettingsRowControl>
          {ttlError ? (
            <SettingsRowMessage>{ttlError}</SettingsRowMessage>
          ) : null}
        </SettingsRow>
      </SaveForm>
      <p className="m-0 max-w-[68ch] text-small text-fg-muted">
        {t.policiesNote}
      </p>
    </div>
  );
}
