import { useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import { Field, FieldDescription, FieldLabel } from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import { Textarea } from "@/components/textarea";
import { useToast } from "@/components/toast";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import type { OverrideInput, OverrideRef } from "../../lib/queries/governance";
import { useBlockedMessages } from "./blocked-packages.messages";
import { refOf, restoreOf } from "./override-bulk";
import type { OverrideRow } from "./override-state";
import { useOverrideMessages } from "./overrides.messages";

/** The optional "Reason" of a Clear: kept in the audit log. `onValueChange` lets a caller read it when the action runs. */
export function ReasonField({
  value,
  onValueChange,
}: {
  value?: string;
  onValueChange: (v: string) => void;
}) {
  const t = useOverrideMessages();
  return (
    <Field optional>
      <FieldLabel>{t.clearReasonLabel}</FieldLabel>
      <Textarea
        {...(value === undefined ? {} : { value })}
        onValueChange={onValueChange}
        placeholder={t.clearReasonPlaceholder}
        limit={1000}
      />
      <FieldDescription>{t.clearReasonHelp}</FieldDescription>
    </Field>
  );
}

interface Writes {
  set: (body: OverrideInput) => Promise<unknown>;
  clear: (ref: OverrideRef & { reason?: string }) => Promise<unknown>;
  refresh: () => Promise<unknown>;
}

/** The consequence line of the confirmation. One message per case, because the version changes the sentence. */
function Effect({ name, version }: { name: string; version?: string }) {
  const bold = "font-semibold";
  if (version)
    return (
      <Trans
        id="blocked-packages.clear-effect-version"
        comment="Consequence in the dialog that clears a manual block on one version. The name is the package name and the version follows it. Automatic rules are the checks kurra runs on its own."
      >
        <ConfirmName className={bold}>{name}</ConfirmName> {version} goes back
        to the automatic rules. Clients can install it unless those rules stop
        it. You can undo this.
      </Trans>
    );
  return (
    <Trans
      id="blocked-packages.clear-effect-all"
      comment="Consequence in the dialog that clears a manual block that covers every version. The name is the package name. Automatic rules are the checks kurra runs on its own."
    >
      Every version of <ConfirmName className={bold}>{name}</ConfirmName> goes
      back to the automatic rules. Clients can install a version unless those
      rules stop it. You can undo this.
    </Trans>
  );
}

/**
 * The one-row Clear confirmation. It is reversible, so the success toast carries Undo (the block is set again with
 * its reason); the dialog stays open with the reason when the write fails.
 */
export function ClearBlockDialog({
  row,
  onClose,
  writes,
  tenantName,
  reasonSupported,
}: {
  row: OverrideRow | null;
  onClose: () => void;
  writes: Writes;
  tenantName: string;
  /** The server records a clear reason; an older one would ignore it, so the field is not offered. */
  reasonSupported: boolean;
}) {
  const t = useOverrideMessages();
  const b = useBlockedMessages();
  const errorCopy = useApiErrorCopy();
  const toast = useToast();
  const [error, setError] = useState<ReactNode>(null);
  const [reason, setReason] = useState("");
  if (!row) return null;
  const undo = async () => {
    try {
      await writes.set(restoreOf(row));
      await writes.refresh();
      toast.success(t.undone(row.name));
    } catch (e) {
      toast.error(t.undoFailed(errorCopy(e).reason));
    }
  };
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) {
          setError(null);
          setReason("");
          onClose();
        }
      }}
      title={t.clearTitle}
      scope={<Chip>{b.scope(tenantName)}</Chip>}
      effect={<Effect name={row.name} version={row.version} />}
      confirmLabel={t.clearConfirm}
      fields={
        reasonSupported ? (
          <ReasonField value={reason} onValueChange={setReason} />
        ) : null
      }
      target={{ kind: "single", name: row.name }}
      impact={{
        tenantCount: 1,
        cachedItemCount: 0,
        credentialLastUsedAt: null,
      }}
      error={
        error ? (
          <InlineAlert tone="error" insertion="dynamic">
            {error}
          </InlineAlert>
        ) : null
      }
      onError={(e) =>
        setError(t.clearFailed(row.name, errorCopy(e).reason))
      }
      onConfirm={async () => {
        setError(null);
        await writes.clear({
          ...refOf(row),
          reason: reasonSupported ? reason.trim() || undefined : undefined,
        });
        await writes.refresh();
        setReason("");
        toast({
          tone: "success",
          message: t.cleared(row.name),
          action: { label: t.undo, onSelect: undo },
        });
      }}
    />
  );
}
