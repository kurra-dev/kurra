import { useState, type FormEvent } from "react";

import { Button } from "@/components/button";
import { Checkbox } from "@/components/checkbox";
import {
  Field,
  FieldDescription,
  FieldFormScope,
  FieldLabel,
} from "@/components/field";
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
import { useHostedMessages } from "./hosted.messages";

/**
 * A hosted registry's reserved names (registries:admin). With strict mode on this is the list of names that can be published at
 * all, so an empty list is called out. A reservation can be added only while the plan includes hosted registries.
 */
export function ReservationsSection({
  registry,
  tenantId,
  canAdmin,
  licensed,
}: {
  registry: Registry;
  tenantId: string;
  canAdmin: boolean;
  licensed: boolean | undefined;
}) {
  const t = useHostedMessages();
  const apiError = useApiErrorCopy();
  const toast = useToast();
  const active = registry.state === "active";
  const list = useReservations(tenantId, registry.id, canAdmin);
  const reserve = useReserveName(tenantId, registry.id);
  const unreserve = useUnreserveName(tenantId, registry.id);
  const [pattern, setPattern] = useState("");
  const [override, setOverride] = useState(false);
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [error, setError] = useState<{ title: string; reason: string } | null>(
    null,
  );
  const [warnings, setWarnings] = useState<string[]>([]);
  // Arms the field's error: shown from the first submit.
  const [submitted, setSubmitted] = useState(false);

  const rows = list.data?.data ?? [];
  const strict = list.data?.strict_mode ?? registry.strict_mode ?? true;

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setError(null);
    setWarnings([]);
    setSubmitted(true);
    const value = pattern.trim();
    if (!value) {
      setFieldError(t.reservePatternRequired);
      return;
    }
    setFieldError(null);
    try {
      const result = await reserve.mutateAsync({
        pattern: value,
        ...(override ? { shadow_public_override: true } : {}),
      });
      toast.success(t.reserveAdded(value));
      setWarnings((result.warnings ?? []).map((w) => w.message));
      setPattern("");
      setOverride(false);
      setSubmitted(false);
    } catch (e) {
      const onPattern =
        e instanceof APIError &&
        (e.status === 422 || e.status === 409) &&
        e.details?.find((d) => d.field === "pattern");
      if (e instanceof APIError && onPattern) {
        const summary =
          e.status === 409 ? t.reservePatternOverlap : t.reservePatternInvalid;
        setFieldError(
          e.message
            ? `${summary} ${t.reservePatternDetail(e.message)}`
            : summary,
        );
      } else
        setError({
          title: t.reserveAddFailedTitle,
          reason: apiError(e).reason,
        });
    }
  };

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
        {active ? (
          <form
            onSubmit={submit}
            noValidate
            className="grid gap-2"
            aria-label={t.reserveTitle}
          >
            <FieldFormScope submitted={submitted} busy={reserve.isPending}>
              <Field {...(fieldError ? { error: fieldError } : {})}>
                <FieldLabel>{t.reservePatternLabel}</FieldLabel>
                <TextInput
                  name="pattern"
                  identifier
                  autoComplete="off"
                  inputMode="text"
                  value={pattern}
                  onValueChange={setPattern}
                />
                <FieldDescription>
                  {t.reservePatternHelp(registry.ecosystem)}
                </FieldDescription>
              </Field>
            </FieldFormScope>
            <Checkbox
              name="shadow_public_override"
              checked={override}
              onCheckedChange={setOverride}
              description={t.reserveOverrideHelp}
            >
              {t.reserveOverrideLabel}
            </Checkbox>
            <div>
              <Button
                type="submit"
                loading={reserve.isPending}
                {...(licensed === false
                  ? { unavailable: { reason: t.reserveLicenseNote } }
                  : {})}
              >
                {t.reserveAdd}
              </Button>
            </div>
          </form>
        ) : null}
        {warnings.length > 0 ? (
          <InlineAlert
            tone="warning"
            insertion="dynamic"
            title={t.reserveWarnings(warnings.length)}
          >
            <ul className="m-0 grid list-none gap-1 p-0">
              {warnings.map((w) => (
                <li key={w}>{w}</li>
              ))}
            </ul>
          </InlineAlert>
        ) : null}
        {error ? (
          <InlineAlert tone="error" insertion="dynamic" title={error.title}>
            {error.reason}
          </InlineAlert>
        ) : null}
      </>
    );

  return (
    <section className="grid gap-2" aria-labelledby="hosted-reservations">
      <h3
        id="hosted-reservations"
        className="m-0 text-body-strong text-fg-default"
      >
        {t.reserveTitle}
      </h3>
      <p className="m-0 text-small text-fg-muted">{t.reserveIntro}</p>
      {body}
    </section>
  );
}
