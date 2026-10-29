import { useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import { InlineAlert } from "@/components/inline-alert";
import { useToast } from "@/components/toast";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useRevokeSigningKey } from "../../lib/queries/signing-keys";
import type { Registry, SigningKey } from "../../lib/types-registries";
import { signingKeyName } from "./signing-keys-model";
import { useSigningKeysMessages } from "./signing-keys.messages";

/**
 * Revoking is final (a revoked key cannot be registered again), so the key's name is typed to confirm, and the dialog
 * says what stays (files already published) and what stops (new uploads and signatures made with the key).
 */
export function RevokeKeyDialog({
  registry,
  signingKey: k,
  tenantId,
  tenantName,
  onClose,
}: {
  registry: Registry;
  signingKey: SigningKey;
  tenantId: string;
  tenantName: string;
  onClose: () => void;
}) {
  const t = useSigningKeysMessages();
  const describe = useApiErrorCopy();
  const toast = useToast();
  const revoke = useRevokeSigningKey(tenantId, registry.id);
  const [error, setError] = useState<ReactNode>(null);
  const name = signingKeyName(k);
  const registryName = registry.display_name;
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.revokeTitle(name)}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      effect={
        <Trans
          id="signing-keys.revoke-effect"
          comment="Effect line in the dialog that revokes a signing key. The bold part is the key's name, which the person types to confirm. The second placeholder is the registry's name."
        >
          This revokes the signing key{" "}
          <ConfirmName className="font-semibold">{name}</ConfirmName> on{" "}
          {registryName}.
        </Trans>
      }
      consequences={[
        t.revokeConsequenceKeepsFiles,
        t.revokeConsequenceRefuses,
        t.revokeConsequenceFinal,
      ]}
      confirmLabel={t.revokeButton}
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
      onError={(e) => setError(t.revokeFailed(name, describe(e).reason))}
      onConfirm={async () => {
        await revoke.mutateAsync(k.id);
        toast.success(t.revokedToast(name));
        onClose();
      }}
    />
  );
}
