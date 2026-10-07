import { useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import { InlineAlert } from "@/components/inline-alert";
import { useToast } from "@/components/toast";

import { APIError } from "../../../lib/api";
import { useApiErrorCopy } from "../../../lib/api-error-copy";
import { useRemoveAllowlistEntry } from "../../../lib/queries/network-allowlist";
import type { AllowlistEntry } from "../../../lib/types-network-allowlist";
import type { AllowlistMessages } from "./network-allowlist.messages";

export interface RemoveAllowlistDialogProps {
  entry: AllowlistEntry;
  orgId: string;
  orgName: string;
  messages: AllowlistMessages;
  onClose: () => void;
}

/**
 * Removing stops allowing that range or hostname at once, for every tenant. Nothing is deleted besides the entry, so this
 * is a plain confirmation (no typed name) that says what changes.
 */
export function RemoveAllowlistDialog({
  entry,
  orgId,
  orgName,
  messages: t,
  onClose,
}: RemoveAllowlistDialogProps) {
  const errorCopy = useApiErrorCopy();
  const toast = useToast();
  const remove = useRemoveAllowlistEntry(orgId);
  const [error, setError] = useState<ReactNode>(null);
  const { prefix } = entry;

  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.removeTitle(prefix)}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      effect={
        <Trans
          id="org-settings.allowlist.remove-effect"
          comment="Effect line of the confirmation for removing a network allowlist entry. The placeholder is an address range or hostname, shown in bold."
        >
          Private addresses matching{" "}
          <ConfirmName className="font-semibold">{prefix}</ConfirmName> stop
          being allowed.
        </Trans>
      }
      consequences={[
        t.removeConsequenceMirrors,
        t.removeConsequenceNew,
        t.recordedInAudit,
      ]}
      confirmLabel={t.removeConfirm}
      target={{ kind: "single", name: prefix }}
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
          <>
            {t.removeFailed(prefix)}{" "}
            {e instanceof APIError && e.status === 404
              ? t.removeGone
              : errorCopy(e).reason}
          </>,
        )
      }
      onConfirm={async () => {
        await remove.mutateAsync(entry.id);
        toast.success(t.removed(prefix));
        onClose();
      }}
    />
  );
}
