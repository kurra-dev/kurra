import { useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import { InlineAlert } from "@/components/inline-alert";
import { useToast } from "@/components/toast";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useDeleteOrgTenant } from "../../lib/queries/org-tenants";
import type { Tenant } from "../../lib/types-shell";
import { useTenantsMessages } from "./tenants.messages";

export interface DeleteTenantDialogProps {
  tenant: Tenant;
  orgId: string;
  orgName: string;
  /** Accounts in the tenant; undefined when the people list could not be read. */
  members: number | undefined;
  onClose: () => void;
  onDone: () => void;
}

/**
 * Delete is a soft delete the server never refuses: the tenant leaves every list, its sessions and tokens stop
 * authenticating and nothing can bring it back. A typed confirmation that says so. The tenant the person is working in
 * never reaches this dialog (the action is unavailable), so a delete here can't end their own session.
 */
export function DeleteTenantDialog({
  tenant,
  orgId,
  orgName,
  members,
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
          id="tenants.delete-effect"
          comment="Effect line of the delete confirmation. The placeholder is the name of the tenant, shown in bold."
        >
          This permanently deletes the tenant{" "}
          <ConfirmName className="font-semibold">{name}</ConfirmName> and
          removes it from the organization.
        </Trans>
      }
      consequences={[
        t.deleteConsequenceAccess,
        members === undefined
          ? t.deleteConsequenceMembersUnknown
          : t.deleteConsequenceMembers(members),
        t.deleteConsequenceData,
        t.deleteConsequenceSlug,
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
