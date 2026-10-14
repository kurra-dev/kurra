import { useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Trans } from "@lingui/react/macro";

import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import { InlineAlert } from "@/components/inline-alert";
import { useToast } from "@/components/toast";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import {
  orgTenantKeys,
  usePurgeOrgTenant,
} from "../../lib/queries/org-tenants";
import type { OrgTenant } from "../../lib/types-shell";
import { useTenantsMessages } from "./tenants.messages";

export interface PurgeTenantDialogProps {
  tenant: OrgTenant;
  orgId: string;
  orgName: string;
  onClose: () => void;
  onDone: () => void;
}

/**
 * Purge deletes a removed tenant for good: its stored objects, then the tenant and everything in it. Its audit events stay
 * and its slug is freed. A typed confirmation. The server accepts it and finishes in the background (the list shows the
 * tenant as purging until it is gone); repeating it is harmless.
 */
export function PurgeTenantDialog({
  tenant,
  orgId,
  orgName,
  onClose,
  onDone,
}: PurgeTenantDialogProps) {
  const t = useTenantsMessages();
  const errorCopy = useApiErrorCopy();
  const toast = useToast();
  const client = useQueryClient();
  const purge = usePurgeOrgTenant(orgId);
  const [error, setError] = useState<ReactNode>(null);
  const name = tenant.name;

  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.purgeTitle(name)}
      scope={<Chip>{t.scope(orgName)}</Chip>}
      effect={
        <Trans
          id="tenants.purge-effect"
          comment="Effect line of the purge confirmation. The placeholder is the name of the tenant, shown in bold."
        >
          This permanently deletes the removed tenant{" "}
          <ConfirmName className="font-semibold">{name}</ConfirmName> in the
          background. It can't be undone.
        </Trans>
      }
      consequences={[
        t.purgeConsequenceData,
        t.purgeConsequenceBackground,
        t.purgeConsequenceBucket,
        t.purgeConsequenceAudit,
        t.purgeConsequenceSlug,
        t.purgeConsequenceFinal,
        t.recordedInAudit,
      ]}
      clientImpact={t.purgeClientImpact}
      confirmLabel={t.purgeConfirm}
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
        const status = e instanceof APIError ? e.status : 0;
        if (status === 404) {
          // Already gone: nothing left to purge, but the list still shows it.
          void client.invalidateQueries({
            queryKey: orgTenantKeys.prefix(orgId),
          });
          toast.success(t.purgeGone);
          onDone();
          return;
        }
        setError(
          <>
            {t.purgeFailed(name)}{" "}
            {status === 409
              ? t.purgeNotDeleted
              : status === 501
                ? t.purgeUnsupported
                : `${errorCopy(e).reason} ${t.purgeRetry}`}
          </>,
        );
      }}
      onConfirm={async () => {
        await purge.mutateAsync(tenant.id);
        toast.success(t.purgeStarted(name));
        onDone();
      }}
    />
  );
}
