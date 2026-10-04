import { useState, type FormEvent } from "react";
import { Trans } from "@lingui/react/macro";

import { Button } from "@/components/button";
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
  useAddAllowlistEntry,
  useAllowlist,
  useRemoveAllowlistEntry,
} from "../../lib/queries/mirror-access";
import type { Registry } from "../../lib/types-registries";
import { looksLikeCidr } from "./mirrors-model";
import { useMirrorsMessages } from "./mirrors.messages";

/**
 * A mirror's client IP ranges (enterprise, upstream_access:write). No entries means unrestricted; the first entry turns the
 * restriction on, so the form says so. Without advanced RBAC entries are stored but not enforced.
 */
export function AllowlistSection({
  registry,
  tenantId,
  canManage,
  advancedRbac,
}: {
  registry: Registry;
  tenantId: string;
  canManage: boolean;
  /** undefined while the plan loads. */
  advancedRbac: boolean | undefined;
}) {
  const t = useMirrorsMessages();
  const describe = useApiErrorCopy();
  const reasonOf = (e: unknown) => describe(e).reason;
  const toast = useToast();
  const list = useAllowlist(tenantId, registry.id, canManage);
  const add = useAddAllowlistEntry(tenantId, registry.id);
  const remove = useRemoveAllowlistEntry(tenantId, registry.id);
  const [cidr, setCidr] = useState("");
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  // Arms the field's error (FLD-04): shown from the first submit.
  const [submitted, setSubmitted] = useState(false);

  const entries = list.data ?? [];
  const notThere =
    list.error instanceof APIError &&
    (list.error.status === 404 || list.error.status === 501);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setError(null);
    setSubmitted(true);
    const value = cidr.trim();
    if (!looksLikeCidr(value)) {
      setFieldError(t.allowCidrInvalid);
      return;
    }
    setFieldError(null);
    try {
      await add.mutateAsync(value);
      toast.success(t.allowAdded(value));
      setCidr("");
      setSubmitted(false);
    } catch (e) {
      if (e instanceof APIError && e.status === 422)
        setFieldError(t.allowCidrInvalid);
      else setError(t.allowAddFailed(reasonOf(e)));
    }
  };

  const drop = async (value: string) => {
    setError(null);
    try {
      await remove.mutateAsync(value);
      toast.success(t.allowRemoved(value));
    } catch (e) {
      setError(t.allowRemoveFailed(value, reasonOf(e)));
    }
  };

  let body;
  if (!canManage)
    body = (
      <p className="m-0 text-small text-fg-muted">
        <Trans
          id="mirrors.needs-access"
          comment="Shown in place of the client IP ranges when the person can’t manage them. The code part is a permission key, shown as written."
        >
          Managing client IP ranges requires the{" "}
          <code className="text-mono">upstream_access:write</code> permission.
        </Trans>
      </p>
    );
  else if (notThere)
    body = <p className="m-0 text-small text-fg-muted">{t.allowUnavailable}</p>;
  else if (list.isError)
    body = (
      <InlineAlert tone="error" insertion="dynamic">
        <span>{t.allowLoadError(reasonOf(list.error))}</span>{" "}
        <Button onClick={() => void list.refetch()}>{t.retry}</Button>
      </InlineAlert>
    );
  else
    body = (
      <>
        {advancedRbac === false ? (
          <InlineAlert tone="warning" insertion="static">
            {t.allowLockedNote}
          </InlineAlert>
        ) : null}
        {list.isPending ? (
          <p className="m-0 text-small text-fg-muted">{t.allowLoading}</p>
        ) : entries.length === 0 ? (
          <p className="m-0 text-small text-fg-muted">{t.allowEmpty}</p>
        ) : (
          <ul
            aria-label={t.allowListLabel}
            className="m-0 grid list-none gap-1 p-0"
          >
            {entries.map((e) => (
              <li
                key={e.cidr}
                className="flex items-center justify-between gap-2 rounded-control px-2 py-1"
              >
                <span className="text-mono">{e.cidr}</span>
                <IconButton
                  aria-label={t.allowRemove(e.cidr)}
                  onClick={() => drop(e.cidr)}
                >
                  <Icon name="delete" size={16} />
                </IconButton>
              </li>
            ))}
          </ul>
        )}
        {entries.length === 1 ? (
          <p className="m-0 text-small text-fg-muted">{t.allowLastWarning}</p>
        ) : null}
        <form
          onSubmit={submit}
          noValidate
          className="grid gap-2"
          aria-label={t.allowAddLabel}
        >
          <FieldFormScope submitted={submitted} busy={add.isPending}>
            <Field {...(fieldError ? { error: fieldError } : {})}>
              <FieldLabel>{t.allowCidrLabel}</FieldLabel>
              <TextInput
                name="cidr"
                identifier
                autoComplete="off"
                inputMode="text"
                value={cidr}
                onValueChange={setCidr}
              />
              <FieldDescription>
                {entries.length === 0 ? t.allowFirstWarning : t.allowCidrHelp}
              </FieldDescription>
            </Field>
          </FieldFormScope>
          <div>
            <Button type="submit" loading={add.isPending}>
              {t.allowAdd}
            </Button>
          </div>
        </form>
        {error ? (
          <InlineAlert tone="error" insertion="dynamic">
            {error}
          </InlineAlert>
        ) : null}
      </>
    );

  return (
    <section className="grid gap-2" aria-labelledby="mirror-allowlist">
      <h3
        id="mirror-allowlist"
        className="m-0 text-body-strong text-fg-default"
      >
        {t.allowTitle}
      </h3>
      <p className="m-0 text-small text-fg-muted">{t.allowIntro}</p>
      {body}
    </section>
  );
}
