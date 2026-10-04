import { useState, type ReactNode } from "react";

import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import { InlineAlert } from "@/components/inline-alert";
import { useToast } from "@/components/toast";

import { APIError } from "../../lib/api";
import {
  usePurgeRegistry,
  useRemoveRegistry,
} from "../../lib/queries/registries";
import type { Registry } from "../../lib/types-registries";
import { clientUrl } from "./registry-model";
import {
  registryCommonMessages as t,
  type Noun,
} from "./registry-common.messages";

const reasonOf = (error: unknown) =>
  error instanceof Error && error.message ? error.message : t.reasonFallback;

interface DialogProps {
  registry: Registry;
  noun: Noun;
  tenantId: string;
  tenantName: string;
  origin: string;
  onClose: () => void;
  onDone: (registry: Registry) => void;
}

/**
 * Removing is a soft delete: it cuts clients off at once (so a typed confirmation, G-57) but it can be undone for the
 * retention period, which the dialog states in days. Nothing is purged until the retention ends.
 */
export function RemoveRegistryDialog({
  registry,
  noun,
  tenantId,
  tenantName,
  origin,
  onClose,
  onDone,
}: DialogProps) {
  const toast = useToast();
  const remove = useRemoveRegistry(tenantId);
  const [error, setError] = useState<ReactNode>(null);
  const name = registry.display_name;
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.removeTitle(name)}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      effect={
        <>
          {t.removeEffectBefore(noun)}
          <ConfirmName className="font-semibold">{name}</ConfirmName>
          {t.removeEffectAfter}
        </>
      }
      consequences={[
        t.removeConsequenceRestore(registry.retention_days),
        t.removeConsequenceSlug(registry.slug),
      ]}
      clientImpact={t.removeClientImpact(clientUrl(registry, origin))}
      confirmLabel={t.removeConfirm(noun)}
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
      onError={(e) => setError(t.removeFailed(name, reasonOf(e)))}
      onConfirm={async () => {
        await remove.mutateAsync(registry.id);
        toast.success(t.removed(name, registry.retention_days));
        onDone(registry);
      }}
    />
  );
}

/** Purging deletes the content for good (registries:hard_delete): irreversible, typed, and it says what stays. */
export function PurgeRegistryDialog({
  registry,
  tenantId,
  tenantName,
  origin,
  onClose,
  onDone,
}: DialogProps) {
  const toast = useToast();
  const purge = usePurgeRegistry(tenantId);
  const [error, setError] = useState<ReactNode>(null);
  const name = registry.display_name;
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.purgeTitle(name)}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      effect={
        <>
          {t.purgeEffectBefore}
          <ConfirmName className="font-semibold">{name}</ConfirmName>
          {t.purgeEffectAfter}
        </>
      }
      consequences={[
        registry.kind === "hosted"
          ? t.purgeConsequenceHosted
          : t.purgeConsequenceMirror,
        t.purgeConsequenceSlug(registry.slug),
      ]}
      clientImpact={t.purgeClientImpact(clientUrl(registry, origin))}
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
      onError={(e) =>
        setError(
          t.purgeFailed(
            name,
            e instanceof APIError && e.status === 501
              ? t.purgeNotSupported
              : reasonOf(e),
          ),
        )
      }
      onConfirm={async () => {
        await purge.mutateAsync(registry.id);
        toast.success(t.purged(name));
        onDone(registry);
      }}
    />
  );
}
