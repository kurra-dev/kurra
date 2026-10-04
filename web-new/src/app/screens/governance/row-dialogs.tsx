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
import { useGovernanceMessages } from "./governance.messages";
import { type GovernanceRow } from "./governance-state";
import { escalateOf, refOf, restoreOf } from "./bulk";

export type RowAction = { kind: "release" | "escalate"; row: GovernanceRow };

/** The optional "Reason" of a Clear: kept in the audit log. `onValueChange` lets a caller read it when the action runs. */
export function ReasonField({
  value,
  onValueChange,
}: {
  value?: string;
  onValueChange: (v: string) => void;
}) {
  const t = useGovernanceMessages();
  return (
    <Field optional>
      <FieldLabel>{t.reasonLabel}</FieldLabel>
      <Textarea
        {...(value === undefined ? {} : { value })}
        onValueChange={onValueChange}
        placeholder={t.reasonPlaceholder}
        limit={1000}
      />
      <FieldDescription>{t.reasonHelp}</FieldDescription>
    </Field>
  );
}

interface Writes {
  set: (body: OverrideInput) => Promise<unknown>;
  clear: (ref: OverrideRef & { reason?: string }) => Promise<unknown>;
  refresh: () => Promise<unknown>;
}

/** The consequence line of a one-row confirmation. One message per case, because the version changes the sentence. */
function Effect({
  clear,
  name,
  version,
}: {
  clear: boolean;
  name: string;
  version?: string;
}) {
  const bold = "font-semibold";
  if (clear && version)
    return (
      <Trans
        id="governance.clear-effect-version"
        comment="Consequence in the dialog that clears a manual decision on one version. The name is the package name and the version follows it. Automatic rules are the checks kurra runs on its own."
      >
        <ConfirmName className={bold}>{name}</ConfirmName> {version} goes back
        to the automatic rules. Clients can install it unless those rules stop
        it. You can undo this.
      </Trans>
    );
  if (clear)
    return (
      <Trans
        id="governance.clear-effect-all"
        comment="Consequence in the dialog that clears a manual decision that covers every version. The name is the package name. Automatic rules are the checks kurra runs on its own."
      >
        Every version of <ConfirmName className={bold}>{name}</ConfirmName> goes
        back to the automatic rules. Clients can install a version unless those
        rules stop it. You can undo this.
      </Trans>
    );
  if (version)
    return (
      <Trans
        id="governance.block-effect-version"
        comment="Consequence in the dialog that blocks one version. The name is the package name and the version follows it."
      >
        <ConfirmName className={bold}>{name}</ConfirmName> {version} is blocked.
        Clients can't install it until a person clears the decision. You can
        undo this.
      </Trans>
    );
  return (
    <Trans
      id="governance.block-effect-all"
      comment="Consequence in the dialog that blocks every version of a package. The name is the package name."
    >
      Every version of <ConfirmName className={bold}>{name}</ConfirmName> is
      blocked. Clients can't install a version until a person clears the
      decision. You can undo this.
    </Trans>
  );
}

/**
 * The one-row Clear and Block confirmations (as the package page's Clear and Block). Both are reversible, so the
 * success toast carries Undo (the exact inverse); the dialog stays open with the reason when the write fails.
 */
export function RowDialogs({
  action,
  onClose,
  writes,
  tenantName,
  reasonSupported,
}: {
  action: RowAction | null;
  onClose: () => void;
  writes: Writes;
  tenantName: string;
  /** The server records a release reason; an older one would ignore it, so the field is not offered. */
  reasonSupported: boolean;
}) {
  const t = useGovernanceMessages();
  const errorCopy = useApiErrorCopy();
  const toast = useToast();
  const [error, setError] = useState<ReactNode>(null);
  const [reason, setReason] = useState("");
  if (!action) return null;
  const { row, kind } = action;
  const release = kind === "release";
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
      title={release ? t.clearTitle : t.blockTitle}
      scope={<Chip>{t.tenantScope(tenantName)}</Chip>}
      effect={<Effect clear={release} name={row.name} version={row.version} />}
      confirmLabel={release ? t.clearConfirm : t.blockConfirm}
      fields={
        release && reasonSupported ? (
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
        setError(
          release
            ? t.clearFailed(row.name, errorCopy(e).reason)
            : t.blockFailed(row.name, errorCopy(e).reason),
        )
      }
      onConfirm={async () => {
        setError(null);
        if (release)
          await writes.clear({
            ...refOf(row),
            reason: reasonSupported ? reason.trim() || undefined : undefined,
          });
        else await writes.set(escalateOf(row));
        await writes.refresh();
        setReason("");
        toast({
          tone: "success",
          message: release ? t.cleared(row.name) : t.blocked(row.name),
          action: { label: t.undo, onSelect: undo },
        });
      }}
    />
  );
}
