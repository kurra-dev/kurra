import { useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import { InlineAlert } from "@/components/inline-alert";
import { useToast } from "@/components/toast";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useDeleteOrgTenant } from "../../lib/queries/org-tenants";
import type { OrgTenant } from "../../lib/types-shell";
import { useTenantsMessages } from "./tenants.messages";

export interface DeleteTenantDialogProps {
  tenant: OrgTenant;
  orgId: string;
  orgName: string;
  onClose: () => void;
  onDone: () => void;
}

/**
 * Delete is a soft delete: the tenant leaves every list and its sessions and tokens stop authenticating, and it can be
 * restored (without anyone's access). A typed confirmation. The tenant the person is working in never reaches this dialog
 * (the action is unavailable, and the server refuses with 409 as well), so a delete here can't end their own session.
 */
export function DeleteTenantDialog({
  tenant,
  orgId,
  orgName,
  onClose,
  onDone,
}: DeleteTenantDialogProps) {
  const t = useTenantsMessages();
  const errorCopy = useApiErrorCopy();
  const toast = useToast();
  const remove = useDeleteOrgTenant(orgId);
  const [error, setError] = useState<ReactNode>(null);
  const name = tenant.name;

  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.deleteTitle(name)}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      effect={
        <Trans
          id="tenants.delete-effect-restorable"
          comment="Effect line of the delete confirmation. The placeholder is the name of the tenant, shown in bold."
        >
          This deletes the tenant{" "}
          <ConfirmName className="font-semibold">{name}</ConfirmName> and
          removes it from the organization. It can be restored later.
        </Trans>
      }
      consequences={[
        t.deleteConsequenceAccess,
        t.deleteConsequenceMembers(tenant.member_count),
        t.deleteConsequenceDataRestorable,
        t.deleteConsequenceRestore,
        t.deleteConsequenceSlug,
        t.deleteConsequenceLimit,
        t.recordedInAudit,
      ]}
      clientImpact={t.deleteClientImpact}
      confirmLabel={t.deleteConfirm}
      target={{ kind: "single", name }}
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
      onError={(e) => {
        setError(
          <>
            {t.deleteFailed(name)}{" "}
            {e instanceof APIError && e.status === 404
              ? t.deleteGone
              : // The server's refusal of the tenant the person is working in reads the same as this page's own guard.
                e instanceof APIError && e.status === 409
                ? t.deleteCurrent
                : errorCopy(e).reason}
          </>,
        );
      }}
      onConfirm={async () => {
        await remove.mutateAsync(tenant.id);
        toast.success(t.deleted(name));
        onDone();
      }}
    />
  );
}
