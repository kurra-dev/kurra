import { useState, type ReactNode } from "react";

import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import { InlineAlert } from "@/components/inline-alert";
import { useToast } from "@/components/toast";

import { APIError } from "../../lib/api";
import { useDeleteUpstream } from "../../lib/queries/upstreams";
import type {
  UpstreamCredential,
  UpstreamRow,
} from "../../lib/types-upstreams";
import { clientAddress, credentialLabel } from "./upstreams-model";
import { upstreamsMessages as t } from "./upstreams.messages";

const reasonOf = (error: unknown) =>
  error instanceof APIError
    ? error.message
    : error instanceof Error && error.message
      ? error.message
      : t.reasonFallback;

/**
 * Deleting an upstream is irreversible and cuts clients off (G-57, DCF): always a typed-name confirmation. It says what goes
 * with it (the attached credential is deleted too) and what stays (cached artifacts are kept). The server has no per-upstream
 * cache count, so none is claimed.
 */
export function DeleteUpstreamDialog({
  row,
  tenantId,
  tenantName,
  origin,
  credential,
  onClose,
  onDeleted,
}: {
  row: UpstreamRow;
  tenantId: string;
  tenantName: string;
  origin: string;
  /** undefined: not readable by this person (the dialog then says the credential, if any, goes too). */
  credential: UpstreamCredential | null | undefined;
  onClose: () => void;
  onDeleted: (row: UpstreamRow) => void;
}) {
  const toast = useToast();
  const remove = useDeleteUpstream(tenantId);
  const [error, setError] = useState<ReactNode>(null);
  const consequences: ReactNode[] = [
    credential
      ? t.deleteCredentialConsequence(credentialLabel(credential))
      : credential === null
        ? t.deleteNoCredentialConsequence
        : t.deleteCredentialMaybe,
  ];
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.deleteTitle(row.name)}
      scope={<Chip>{t.deleteScope(tenantName)}</Chip>}
      effect={
        <>
          {t.deleteEffectBefore}
          <ConfirmName className="font-semibold">{row.name}</ConfirmName>
          {t.deleteEffectAfter}
        </>
      }
      consequences={consequences}
      clientImpact={t.deleteClientImpact(clientAddress(row, origin))}
      confirmLabel={t.deleteConfirm}
      target={{ kind: "single", name: row.name }}
      typed="always"
      showMatchStatus={false}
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
      onError={(e) => setError(t.deleteFailed(row.name, reasonOf(e)))}
      onConfirm={async () => {
        await remove.mutateAsync({ ecosystem: row.ecosystem, id: row.id });
        toast.success(t.deleted(row.name));
        onDeleted(row);
      }}
    />
  );
}
