import { useEffect, useState } from "react";

import { resolveZone } from "@/components/datetime-picker";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { InlineAlert } from "@/components/inline-alert";
import { Button } from "@/components/button";
import { Spinner } from "@/components/loading-indicator";
import { Panel, PanelBody } from "@/components/panel";
import {
  SettingsRow,
  SettingsRowControl,
  SettingsRowDescription,
  SettingsRowLabel,
  SettingsRowMessage,
} from "@/components/settings-row";
import { TextInput } from "@/components/text-input";
import { toast } from "@/components/toast";

import { APIError } from "../../../lib/api";
import { useApiErrorCopy } from "../../../lib/api-error-copy";
import { useAuth } from "../../../lib/auth";
import {
  useOrganizationRecord,
  useRenameOrganization,
} from "../../../lib/queries/org-settings";
import { Timestamp } from "../../../lib/timestamp";
import { useTimeZonePreference } from "../../../lib/use-time-zone";
import { useOrgSettingsMessages } from "../org-settings.messages";
import { SaveForm } from "../save-form";
import type { OrgSettingsSectionProps } from "../section-access";
import {
  nameChanged,
  validateOrgName,
  type NameProblem,
} from "./general-model";
import { useGeneralMessages } from "./general.messages";

export const ORGANIZATIONS_WRITE = "organizations:write";

/**
 * Who the organization is: its name (editable by an owner) and its identifiers. Reads the record with
 * organizations:read; renaming needs organizations:write, and without it the name is read-only with the reason.
 */
export function General({
  navigationBlocker,
  onDirtyChange,
}: OrgSettingsSectionProps) {
  const t = useGeneralMessages();
  const shell = useOrgSettingsMessages();
  const apiCopy = useApiErrorCopy();
  const { me } = useAuth();
  const orgId = me.organization.id;
  const canWrite = me.permissions.includes(ORGANIZATIONS_WRITE);
  const [zone] = useTimeZonePreference();
  const iana = resolveZone(zone);

  const record = useOrganizationRecord(orgId, true);
  const rename = useRenameOrganization(orgId);

  // null: nothing typed yet, the saved name shows.
  const [draft, setDraft] = useState<string | null>(null);
  const [submitted, setSubmitted] = useState(false);
  const [serverField, setServerField] = useState<string | null>(null);
  const [formError, setFormError] = useState<string | null>(null);

  const saved = record.data?.name ?? me.organization.name;
  const value = draft ?? saved;
  const dirty = canWrite && draft !== null && nameChanged(draft, saved);
  useEffect(() => onDirtyChange(dirty), [dirty, onDirtyChange]);
  useEffect(() => () => onDirtyChange(false), [onDirtyChange]);

  const problem = validateOrgName(value);
  const problemText = (p: NameProblem) =>
    p === "required" ? t.nameRequired : t.nameTooLong;
  const error =
    serverField ?? (submitted && problem ? problemText(problem) : undefined);

  const discard = () => {
    setDraft(null);
    setSubmitted(false);
    setServerField(null);
    setFormError(null);
  };

  const save = async () => {
    setSubmitted(true);
    setServerField(null);
    setFormError(null);
    if (problem) return;
    const name = value.trim();
    try {
      const updated = await rename.mutateAsync(name);
      toast.success(t.renamed(updated.name));
      discard();
    } catch (failure) {
      const field =
        failure instanceof APIError && failure.status === 422
          ? failure.details?.find((d) => d.field === "name")
          : undefined;
      if (field) {
        setServerField(field.message);
        return;
      }
      const reason =
        failure instanceof APIError && failure.status === 404
          ? t.gone
          : apiCopy(failure).reason;
      setFormError(`${t.renameFailed} ${reason}`);
    }
  };

  if (record.isPending) {
    return (
      <div className="flex min-h-24 items-center justify-center">
        <Spinner label={t.loading} />
      </div>
    );
  }

  return (
    <div className="grid min-w-0 gap-4" data-slot="org-settings-general">
      <SaveForm
        label={t.formLabel}
        dirty={dirty}
        saving={rename.isPending}
        error={formError}
        onSave={save}
        onDiscard={discard}
        navigationBlocker={navigationBlocker}
      >
        <SettingsRow
          label={t.nameLabel}
          apply="save"
          dirty={dirty}
          saving={rename.isPending}
          {...(canWrite ? {} : { unavailable: { reason: t.readOnlyReason } })}
          {...(error ? { error } : {})}
        >
          <SettingsRowLabel />
          <SettingsRowDescription>{t.nameHelp}</SettingsRowDescription>
          <SettingsRowControl>
            {({ id, readOnly, unavailable, ...rest }) => (
              <TextInput
                {...rest}
                id={id}
                name="name"
                autoComplete="off"
                value={value}
                readOnly={readOnly}
                {...(unavailable ? { unavailable } : {})}
                invalid={error !== undefined}
                onValueChange={(next) => {
                  setDraft(next);
                  setServerField(null);
                }}
              />
            )}
          </SettingsRowControl>
          {error ? <SettingsRowMessage>{error}</SettingsRowMessage> : null}
        </SettingsRow>
      </SaveForm>

      {record.isError ? (
        <InlineAlert tone="error" insertion="dynamic">
          <strong>{t.loadFailed}</strong>{" "}
          <span>{apiCopy(record.error).reason}</span>{" "}
          <Button onClick={() => void record.refetch()}>{shell.retry}</Button>
        </InlineAlert>
      ) : null}

      <Panel aria-label={t.termId} data-slot="org-settings-identifiers">
        <PanelBody className="grid gap-3">
          {/* Two facts: two columns, so the id fits on one line. */}
          <DescriptionList variant="grid" className="grid-cols-2">
            <DescriptionListItem
              term={t.termId}
              mono
              copy={{ value: orgId, label: t.copyId }}
            >
              {orgId}
            </DescriptionListItem>
            {record.data?.created_at ? (
              <DescriptionListItem term={t.termCreated}>
                <Timestamp
                  iso={record.data.created_at}
                  timeZone={iana}
                  format="date-long"
                />
              </DescriptionListItem>
            ) : null}
          </DescriptionList>
          <p className="m-0 text-small text-fg-muted">{t.factsNote}</p>
        </PanelBody>
      </Panel>
    </div>
  );
}
