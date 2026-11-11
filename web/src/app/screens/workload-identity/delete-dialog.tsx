import { useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import { InlineAlert } from "@/components/inline-alert";
import { useToast } from "@/components/toast";

import { APIError } from "../../../lib/api";
import { useApiErrorCopy } from "../../../lib/api-error-copy";
import { useDeleteTrustPolicy } from "../../../lib/queries/workload-identity";
import type { TrustPolicy } from "../../../lib/types-workload-identity";
import { useWorkloadIdentityMessages } from "./workload-identity.messages";

export interface DeletePolicyDialogProps {
  policy: TrustPolicy;
  orgId: string;
  orgName: string;
  /** How long a token issued to a CI job lives, in words ("15 minutes"). */
  lifetime: string;
  onClose: () => void;
  onDone: () => void;
}

/**
 * Delete stops every CI job the policy matches from getting a token. Tokens already issued are not revoked: they run out
 * within the token lifetime. A typed confirmation names the repository and says so.
 */
export function DeletePolicyDialog({
  policy,
  orgId,
  orgName,
  lifetime,
  onClose,
  onDone,
}: DeletePolicyDialogProps) {
  const t = useWorkloadIdentityMessages();
  const errorCopy = useApiErrorCopy();
  const toast = useToast();
  const remove = useDeleteTrustPolicy(orgId);
  const [error, setError] = useState<ReactNode>(null);
  const name = policy.repository;

  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.deleteTitle(name)}
      scope={<Chip>{t.deleteScope(orgName)}</Chip>}
      effect={
        <Trans
          id="org-settings.workload-identity.delete-effect"
          comment="Effect line of the delete confirmation of a CI trust policy. The placeholder is the policy's repository, shown in bold."
        >
          This permanently deletes the trust policy for{" "}
          <ConfirmName className="font-semibold">{name}</ConfirmName>.
        </Trans>
      }
      consequences={[
        t.deleteConsequenceJobs,
        t.deleteConsequenceIssued(lifetime),
        t.deleteConsequenceOther,
        t.deleteConsequenceAudit,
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
              ? t.gone
              : errorCopy(e).reason}
          </>,
        );
      }}
      onConfirm={async () => {
        await remove.mutateAsync(policy.id);
        toast.success(t.deleted(name));
        onDone();
      }}
    />
  );
}
