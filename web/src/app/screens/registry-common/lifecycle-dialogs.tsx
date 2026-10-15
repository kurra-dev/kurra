import { useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import { InlineAlert } from "@/components/inline-alert";
import { useToast } from "@/components/toast";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import {
  usePurgeRegistry,
  usePurgeRegistryCache,
  useRemoveRegistry,
} from "../../lib/queries/registries";
import type { Registry } from "../../lib/types-registries";
import { clientUrl } from "./registry-model";
import {
  useRegistryCommonMessages,
  type Noun,
} from "./registry-common.messages";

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
 * Removing cuts clients off at once (so a typed confirmation) but it can be undone for the retention period, which the
 * dialog states in days. Nothing is purged until the retention ends.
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
  const t = useRegistryCommonMessages();
  const describe = useApiErrorCopy();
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
        noun === "mirror" ? (
          <Trans
            id="registry-common.remove-effect-mirror"
            comment="Effect line in the dialog that removes a mirror. The bold part is the mirror name, which the person types to confirm."
          >
            This removes the mirror{" "}
            <ConfirmName className="font-semibold">{name}</ConfirmName>. It
            stops serving at once.
          </Trans>
        ) : (
          <Trans
            id="registry-common.remove-effect-hosted"
            comment="Effect line in the dialog that removes a hosted registry. The bold part is the registry name, which the person types to confirm."
          >
            This removes the hosted registry{" "}
            <ConfirmName className="font-semibold">{name}</ConfirmName>. It
            stops serving at once.
          </Trans>
        )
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
      onError={(e) => setError(t.removeFailed(name, describe(e).reason))}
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
  const t = useRegistryCommonMessages();
  const describe = useApiErrorCopy();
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
        <Trans
          id="registry-common.purge-effect"
          comment="Effect line in the dialog that purges a registry. The bold part is the registry name, which the person types to confirm."
        >
          This permanently deletes everything stored for{" "}
          <ConfirmName className="font-semibold">{name}</ConfirmName>. You can't
          undo this.
        </Trans>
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
              : describe(e).reason,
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

/** Purging a mirror's cache deletes the cached packages only (registries:hard_delete): the mirror stays and refills from its upstream. */
export function PurgeCacheDialog({
  registry,
  tenantId,
  tenantName,
  origin,
  onClose,
  onDone,
}: Omit<DialogProps, "noun">) {
  const t = useRegistryCommonMessages();
  const describe = useApiErrorCopy();
  const toast = useToast();
  const purge = usePurgeRegistryCache(tenantId);
  const [error, setError] = useState<ReactNode>(null);
  const name = registry.display_name;
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.purgeCacheTitle(name)}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      effect={
        <Trans
          id="registry-common.purge-cache-effect"
          comment="Effect line in the dialog that deletes a mirror's cached packages. The bold part is the mirror name, which the person types to confirm."
        >
          This permanently deletes every package{" "}
          <ConfirmName className="font-semibold">{name}</ConfirmName> has
          cached. You can't undo this.
        </Trans>
      }
      consequences={[
        t.purgeCacheConsequenceRefill,
        t.purgeCacheConsequenceUpstream,
      ]}
      clientImpact={t.purgeCacheClientImpact(clientUrl(registry, origin))}
      confirmLabel={t.purgeCacheConfirm}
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
          t.purgeCacheFailed(
            name,
            e instanceof APIError && e.status === 501
              ? t.purgeCacheNotSupported
              : describe(e).reason,
          ),
        )
      }
      onConfirm={async () => {
        const { deleted_objects } = await purge.mutateAsync(registry.id);
        toast.success(t.purgedCache(name, deleted_objects));
        onDone(registry);
      }}
    />
  );
}
