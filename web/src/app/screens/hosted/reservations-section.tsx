import { useState } from "react";

import { Button } from "@/components/button";
import { Checkbox } from "@/components/checkbox";
import { Chip } from "@/components/chip-scoped-label";
import {
  CreateEditDialog,
  CreateEditField,
  type CreateEditResult,
  type FormErrors,
  type ResultStepApi,
} from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { InlineAlert } from "@/components/inline-alert";
import { TextInput } from "@/components/text-input";
import { useToast } from "@/components/toast";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import {
  useReservations,
  useReserveName,
  useUnreserveName,
} from "../../lib/queries/hosted";
import type { Registry } from "../../lib/types-registries";
import { EditSection } from "../registry-common/edit-section";
import { useHostedMessages, type HostedMessages } from "./hosted.messages";

const text = (v: FormDataEntryValue | null) => (typeof v === "string" ? v : "");

/** After reserving, what the server had to say about the name. */
function Notice({
  warnings,
  api,
  t,
}: {
  warnings: readonly string[];
  api: ResultStepApi;
  t: HostedMessages;
}) {
  return (
    <div className="grid gap-4">
      <InlineAlert tone="warning" title={t.reserveWarnings(warnings.length)}>
        <ul className="m-0 grid list-none gap-1 p-0">
          {warnings.map((w) => (
            <li key={w}>{w}</li>
          ))}
        </ul>
      </InlineAlert>
      <div>
        <Button variant="primary" onClick={api.close}>
          {t.reserveDone}
        </Button>
      </div>
    </div>
  );
}

/**
 * Reserves a package name or prefix on a hosted registry, in a dialog. The server's complaint about the pattern lands under
 * the field, and any warnings about the name are shown before the dialog closes.
 */
function ReserveNameDialog({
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
  const t = useHostedMessages();
  const apiError = useApiErrorCopy();
  const reserve = useReserveName(tenantId, registry.id);
  const [override, setOverride] = useState(false);

  const validate = (values: FormData): FormErrors =>
    text(values.get("pattern")).trim()
      ? {}
      : { pattern: t.reservePatternRequired };

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    const value = text(values.get("pattern")).trim();
    try {
      const result = await reserve.mutateAsync({
        pattern: value,
        ...(override ? { shadow_public_override: true } : {}),
      });
      const warnings = (result.warnings ?? []).map((w) => w.message);
      return {
        ok: true,
        message: t.reserveAdded(value),
        ...(warnings.length > 0
          ? {
              next: (api: ResultStepApi) => (
                <Notice warnings={warnings} api={api} t={t} />
              ),
            }
          : {}),
      };
    } catch (e) {
      const onPattern =
        e instanceof APIError &&
        (e.status === 422 || e.status === 409) &&
        e.details?.find((d) => d.field === "pattern");
      if (e instanceof APIError && onPattern) {
        const summary =
          e.status === 409 ? t.reservePatternOverlap : t.reservePatternInvalid;
        const detail = e.message
          ? `${summary} ${t.reservePatternDetail(e.message)}`
          : summary;
        return {
          ok: false,
          error: { message: detail, fields: { pattern: detail } },
        };
      }
      return {
        ok: false,
        error: {
          message: (
            <>
              {t.reserveAddFailedTitle}. {apiError(e).reason}
            </>
          ),
        },
      };
    }
  };

  return (
    <CreateEditDialog
      open={open}
      onOpenChange={(next) => {
        if (!next) setOverride(false);
        onOpenChange(next);
      }}
      title={t.reserveDialogTitle}
      description={t.reserveDialogDescription}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      fieldCount={2}
      submitLabel={t.reserveAdd}
      validate={validate}
      onSubmit={onSubmit}
    >
      <CreateEditField name="pattern" required>
        <FieldLabel>{t.reservePatternLabel}</FieldLabel>
        <TextInput
          name="pattern"
          identifier
          autoComplete="off"
          inputMode="text"
        />
        <FieldDescription>
          {t.reservePatternHelp(registry.ecosystem)}
        </FieldDescription>
      </CreateEditField>
      <Checkbox
        name="shadow_public_override"
        checked={override}
        onCheckedChange={setOverride}
        description={t.reserveOverrideHelp}
      >
        {t.reserveOverrideLabel}
      </Checkbox>
    </CreateEditDialog>
  );
}

/**
 * A hosted registry's reserved names (registries:admin), a section of its Edit page. With strict mode on this is the list of
 * names that can be published at all, so an empty list is called out. Reserving is a dialog opened from the section's
 * heading.
 */
export function ReservationsSection({
  registry,
  tenantId,
  tenantName,
  canAdmin,
}: {
  registry: Registry;
  tenantId: string;
  tenantName: string;
  canAdmin: boolean;
}) {
  const t = useHostedMessages();
  const apiError = useApiErrorCopy();
  const toast = useToast();
  const active = registry.state === "active";
  const list = useReservations(tenantId, registry.id, canAdmin);
  const unreserve = useUnreserveName(tenantId, registry.id);
  const [reserving, setReserving] = useState(false);
  const [error, setError] = useState<{ title: string; reason: string } | null>(
    null,
  );

  const rows = list.data?.data ?? [];
  const strict = list.data?.strict_mode ?? registry.strict_mode ?? true;

  const drop = async (id: string, value: string) => {
    setError(null);
    try {
      await unreserve.mutateAsync(id);
      toast.success(t.reserveRemoved(value));
    } catch (e) {
      setError({
        title: t.reserveRemoveFailedTitle,
        reason: apiError(e).reason,
      });
    }
  };

  let body;
  if (!canAdmin)
    body = (
      <p className="m-0 text-small text-fg-muted">{t.reserveNeedsAdmin}</p>
    );
  else if (list.isError)
    body = (
      <InlineAlert tone="error" insertion="dynamic">
        <span>{t.reserveLoadError(apiError(list.error).reason)}</span>{" "}
        <Button onClick={() => void list.refetch()}>{t.retry}</Button>
      </InlineAlert>
    );
  else
    body = (
      <>
        {list.isPending ? (
          <p className="m-0 text-small text-fg-muted">{t.reserveLoading}</p>
        ) : rows.length === 0 ? (
          <p className="m-0 text-small text-fg-muted">
            {strict ? t.reserveEmptyStrict : t.reserveEmpty}
          </p>
        ) : (
          <ul
            aria-label={t.reserveListLabel}
            className="m-0 grid list-none gap-1 p-0"
          >
            {rows.map((r) => (
              <li
                key={r.id}
                className="flex items-center justify-between gap-2 rounded-control px-2 py-1"
              >
                <span className="min-w-0 truncate text-mono">{r.pattern}</span>
                <IconButton
                  aria-label={t.reserveRemove(r.pattern)}
                  onClick={() => drop(r.id, r.pattern)}
                >
                  <Icon name="delete" size={16} />
                </IconButton>
              </li>
            ))}
          </ul>
        )}
        {rows.length > 0 ? (
          <p className="m-0 text-small text-fg-muted">{t.reserveRemoveNote}</p>
        ) : null}
        {error ? (
          <InlineAlert tone="error" insertion="dynamic" title={error.title}>
            {error.reason}
          </InlineAlert>
        ) : null}
      </>
    );

  return (
    <EditSection
      id="hosted-reservations"
      title={t.reserveTitle}
      description={t.reserveIntro}
      action={
        canAdmin && active ? (
          <Button
            leading={<Icon name="plus" size={16} />}
            onClick={() => setReserving(true)}
          >
            {t.reserveAdd}
          </Button>
        ) : null
      }
    >
      {body}
      {canAdmin && active ? (
        <ReserveNameDialog
          open={reserving}
          onOpenChange={setReserving}
          registry={registry}
          tenantId={tenantId}
          tenantName={tenantName}
        />
      ) : null}
    </EditSection>
  );
}
