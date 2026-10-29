import { useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  CreateEditDialog,
  CreateEditField,
  type CreateEditResult,
  type FormErrors,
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
  useAddAllowlistEntry,
  useAllowlist,
  useRemoveAllowlistEntry,
} from "../../lib/queries/mirror-access";
import type { Registry } from "../../lib/types-registries";
import { looksLikeCidr } from "./cidr";
import { useClientIpMessages } from "./client-ip.messages";
import { EditSection } from "./edit-section";
import { useRegistryCommonMessages } from "./registry-common.messages";

const text = (v: FormDataEntryValue | null) => (typeof v === "string" ? v : "");

/** The permission that lists and changes a registry's client IP ranges. */
const NEEDS_ACCESS = (
  <Trans
    id="client-ip.needs-access"
    comment="Shown in place of the client IP ranges when the person can't manage them. The code part is a permission key, shown as written."
  >
    Managing client IP ranges requires the{" "}
    <code className="text-mono">upstream_access:write</code> permission.
  </Trans>
);

interface RangesProps {
  registry: Registry;
  tenantId: string;
  /** Holds `upstream_access:write`, which the ranges' routes need for reading as well as changing. */
  canManage: boolean;
  /** The organization's license includes client IP ranges (the advanced RBAC feature). Without it nothing is shown. */
  licensed: boolean;
}

const notThere = (error: unknown) =>
  error instanceof APIError && (error.status === 404 || error.status === 501);

/**
 * A registry's client IP ranges as the details panel shows them: the list, read only. The ranges are changed on the
 * registry's Edit page. A deployment or license without the feature shows nothing.
 */
export function ClientIpRangesSummary({
  registry,
  tenantId,
  canManage,
  licensed,
}: RangesProps) {
  const t = useClientIpMessages();
  const describe = useApiErrorCopy();
  const list = useAllowlist(tenantId, registry.id, licensed && canManage);
  if (!licensed || (canManage && notThere(list.error))) return null;
  const entries = list.data ?? [];

  let body: ReactNode;
  if (!canManage)
    body = <p className="m-0 text-small text-fg-muted">{NEEDS_ACCESS}</p>;
  else if (list.isError)
    body = (
      <InlineAlert tone="error" insertion="dynamic">
        <span>{t.loadError(describe(list.error).reason)}</span>{" "}
        <Button onClick={() => void list.refetch()}>{t.retry}</Button>
      </InlineAlert>
    );
  else if (list.isPending)
    body = <p className="m-0 text-small text-fg-muted">{t.loading}</p>;
  else if (entries.length === 0)
    body = <p className="m-0 text-small text-fg-muted">{t.empty}</p>;
  else
    body = (
      <ul
        aria-label={t.listLabel}
        className="m-0 grid list-none gap-1 p-0 text-mono"
      >
        {entries.map((e) => (
          <li key={e.cidr}>{e.cidr}</li>
        ))}
      </ul>
    );

  return (
    <section className="grid gap-2" aria-labelledby="registry-client-ip">
      <h3
        id="registry-client-ip"
        className="m-0 text-body-strong text-fg-default"
      >
        {t.title}
      </h3>
      {body}
      {canManage ? (
        <p className="m-0 text-small text-fg-muted">{t.drawerNote}</p>
      ) : null}
    </section>
  );
}

/**
 * Adds a client IP range to a registry, in a dialog. The first range turns the restriction on, so the field says so while
 * the list is empty.
 */
function AddRangeDialog({
  open,
  onOpenChange,
  registry,
  tenantId,
  tenantName,
  first,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  registry: Registry;
  tenantId: string;
  tenantName: string;
  /** No range is listed yet. */
  first: boolean;
}) {
  const t = useClientIpMessages();
  const common = useRegistryCommonMessages();
  const describe = useApiErrorCopy();
  const add = useAddAllowlistEntry(tenantId, registry.id);

  const validate = (values: FormData): FormErrors =>
    looksLikeCidr(text(values.get("cidr")).trim())
      ? {}
      : { cidr: t.cidrInvalid };

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    const value = text(values.get("cidr")).trim();
    try {
      await add.mutateAsync(value);
      return { ok: true, message: t.added(value) };
    } catch (e) {
      if (e instanceof APIError && e.status === 422)
        return {
          ok: false,
          error: { message: t.cidrInvalid, fields: { cidr: t.cidrInvalid } },
        };
      return {
        ok: false,
        error: { message: t.addFailed(describe(e).reason) },
      };
    }
  };

  return (
    <CreateEditDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t.addTitle}
      description={t.addDescription}
      scope={<Chip>{common.scope(tenantName)}</Chip>}
      fieldCount={1}
      submitLabel={t.add}
      validate={validate}
      onSubmit={onSubmit}
    >
      <CreateEditField name="cidr" required>
        <FieldLabel>{t.cidrLabel}</FieldLabel>
        <TextInput name="cidr" identifier autoComplete="off" inputMode="text" />
        <FieldDescription>
          {first ? t.firstWarning : t.cidrHelp}
        </FieldDescription>
      </CreateEditField>
    </CreateEditDialog>
  );
}

/**
 * A registry's client IP ranges, a section of its Edit page (upstream_access:write), changed on the spot. No entries means
 * unrestricted; the first entry turns the restriction on. Adding is a dialog opened from the section's heading.
 */
export function ClientIpRangesSection({
  registry,
  tenantId,
  tenantName,
  canManage,
  licensed,
}: RangesProps & { tenantName: string }) {
  const t = useClientIpMessages();
  const describe = useApiErrorCopy();
  const reasonOf = (e: unknown) => describe(e).reason;
  const toast = useToast();
  const list = useAllowlist(tenantId, registry.id, licensed && canManage);
  const remove = useRemoveAllowlistEntry(tenantId, registry.id);
  const [adding, setAdding] = useState(false);
  const [error, setError] = useState<string | null>(null);
  if (!licensed || (canManage && notThere(list.error))) return null;

  const entries = list.data ?? [];

  const drop = async (value: string) => {
    setError(null);
    try {
      await remove.mutateAsync(value);
      toast.success(t.removed(value));
    } catch (e) {
      setError(t.removeFailed(value, reasonOf(e)));
    }
  };

  let body: ReactNode;
  if (!canManage)
    body = <p className="m-0 text-small text-fg-muted">{NEEDS_ACCESS}</p>;
  else if (list.isError)
    body = (
      <InlineAlert tone="error" insertion="dynamic">
        <span>{t.loadError(reasonOf(list.error))}</span>{" "}
        <Button onClick={() => void list.refetch()}>{t.retry}</Button>
      </InlineAlert>
    );
  else
    body = (
      <>
        {list.isPending ? (
          <p className="m-0 text-small text-fg-muted">{t.loading}</p>
        ) : entries.length === 0 ? (
          <p className="m-0 text-small text-fg-muted">{t.empty}</p>
        ) : (
          <ul aria-label={t.listLabel} className="m-0 grid list-none gap-1 p-0">
            {entries.map((e) => (
              <li
                key={e.cidr}
                className="flex items-center justify-between gap-2 rounded-control px-2 py-1"
              >
                <span className="text-mono">{e.cidr}</span>
                <IconButton
                  aria-label={t.remove(e.cidr)}
                  onClick={() => drop(e.cidr)}
                >
                  <Icon name="delete" size={16} />
                </IconButton>
              </li>
            ))}
          </ul>
        )}
        {entries.length === 1 ? (
          <p className="m-0 text-small text-fg-muted">{t.lastWarning}</p>
        ) : null}
        {error ? (
          <InlineAlert tone="error" insertion="dynamic">
            {error}
          </InlineAlert>
        ) : null}
      </>
    );

  return (
    <EditSection
      id="registry-client-ip-edit"
      title={t.title}
      description={t.intro}
      action={
        canManage ? (
          <Button
            leading={<Icon name="plus" size={16} />}
            onClick={() => setAdding(true)}
          >
            {t.add}
          </Button>
        ) : null
      }
    >
      {body}
      {canManage ? (
        <AddRangeDialog
          open={adding}
          onOpenChange={setAdding}
          registry={registry}
          tenantId={tenantId}
          tenantName={tenantName}
          first={entries.length === 0}
        />
      ) : null}
    </EditSection>
  );
}
