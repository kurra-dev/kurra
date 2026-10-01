import { useState, type ReactNode } from "react";

import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import { InlineAlert } from "@/components/inline-alert";
import { useToast } from "@/components/toast";

import type { OverrideInput, OverrideRef } from "../../lib/queries/governance";
import { governanceMessages as t } from "./governance.messages";
import { type GovernanceRow } from "./governance-state";
import { escalateOf, reasonOf, refOf, restoreOf } from "./bulk";

export type RowAction = { kind: "release" | "escalate"; row: GovernanceRow };

interface Writes {
  set: (body: OverrideInput) => Promise<unknown>;
  clear: (ref: OverrideRef) => Promise<unknown>;
  refresh: () => Promise<unknown>;
}

/**
 * The one-row Release and Escalate confirmations (as the package page's Clear override and Escalate). Both are
 * reversible, so the success toast carries Undo (the exact inverse); the dialog stays open with the server's message
 * when the write fails.
 */
export function RowDialogs({
  action,
  onClose,
  writes,
  tenantName,
}: {
  action: RowAction | null;
  onClose: () => void;
  writes: Writes;
  tenantName: string;
}) {
  const toast = useToast();
  const [error, setError] = useState<ReactNode>(null);
  if (!action) return null;
  const { row, kind } = action;
  const release = kind === "release";
  const undo = async () => {
    try {
      await writes.set(restoreOf(row));
      await writes.refresh();
      toast.success(t.restored(row.name));
    } catch (e) {
      toast.error(t.undoFailed(reasonOf(e)));
    }
  };
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) {
          setError(null);
          onClose();
        }
      }}
      title={release ? t.releaseTitle : t.escalateTitle}
      scope={<Chip>{t.releaseScope(tenantName)}</Chip>}
      effect={
        <>
          <ConfirmName className="font-semibold">{row.name}</ConfirmName>
          {(release ? t.releaseEffect : t.escalateEffect)(row.version)}
        </>
      }
      confirmLabel={release ? t.releaseConfirm : t.escalateConfirm}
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
            ? t.releaseFailed(row.name, reasonOf(e))
            : t.escalateFailed(row.name, reasonOf(e)),
        )
      }
      onConfirm={async () => {
        setError(null);
        if (release) await writes.clear(refOf(row));
        else await writes.set(escalateOf(row));
        await writes.refresh();
        toast({
          tone: "success",
          message: release ? t.released(row.name) : t.escalated(row.name),
          action: { label: "Undo", onSelect: undo },
        });
      }}
    />
  );
}
