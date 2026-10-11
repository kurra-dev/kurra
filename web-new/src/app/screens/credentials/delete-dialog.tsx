import { useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import {
  Dialog,
  DialogBody,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/dialog";
import { InlineAlert } from "@/components/inline-alert";
import { Link } from "@/components/link";
import { useToast } from "@/components/toast";

import { useQueryClient } from "@tanstack/react-query";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import {
  registryKeys,
  useRemoveUpstreamCredential,
} from "../../lib/queries/registries";
import type { UpstreamCredential } from "../../lib/types-registries";
import {
  mirrorLink,
  mirrorUseLabel,
  usageState,
  type MirrorUse,
} from "./credentials-model";
import { useCredentialsMessages } from "./credentials.messages";

/** A mirror that blocks the delete: what is known of it (name when this person can see it, state when the credential says), else just the id the server named. */
export interface Blocker {
  id: string;
  mirror?: MirrorUse;
}

/** The registry ids a 409 names (`details[{field: "registry_id", message: <id>}]`). */
function blockerIds(error: unknown): string[] | null {
  if (!(error instanceof APIError) || error.status !== 409) return null;
  return (error.details ?? [])
    .filter((d) => d.field === "registry_id")
    .map((d) => d.message);
}

export interface DeleteCredentialDialogProps {
  credential: UpstreamCredential;
  tenantId: string;
  tenantName: string;
  /** The mirrors known to use it (empty: none known); undefined when the usage is not known. */
  usedBy: readonly MirrorUse[] | undefined;
  /** Every mirror this person can list, to name the ids a 409 returns. */
  mirrorsById: ReadonlyMap<string, MirrorUse>;
  /** This person can open a mirror (registries:read): names are links. */
  canOpenMirrors: boolean;
  mirrorsPath: string;
  onClose: () => void;
  onDone: () => void;
}

/**
 * Delete is refused while a mirror uses the credential, so the dialog is one of two things: a typed confirmation (it
 * discards a secret for good) when nothing is known to use it, or a refusal that lists the mirrors with links.
 * A server 409 (a usage list that was stale or hidden) turns the first into the second.
 */
export function DeleteCredentialDialog({
  credential,
  tenantId,
  tenantName,
  usedBy,
  mirrorsById,
  canOpenMirrors,
  mirrorsPath,
  onClose,
  onDone,
}: DeleteCredentialDialogProps) {
  const t = useCredentialsMessages();
  const errorCopy = useApiErrorCopy();
  const toast = useToast();
  const client = useQueryClient();
  const remove = useRemoveUpstreamCredential(tenantId);
  const [error, setError] = useState<ReactNode>(null);
  const [blockers, setBlockers] = useState<Blocker[] | null>(
    usedBy && usedBy.length > 0
      ? usedBy.map((m) => ({ id: m.id, mirror: m }))
      : null,
  );
  const name = credential.name;

  if (blockers) {
    return (
      <BlockedDialog
        credential={credential}
        tenantName={tenantName}
        blockers={blockers}
        canOpenMirrors={canOpenMirrors}
        mirrorsPath={mirrorsPath}
        onClose={onClose}
      />
    );
  }

  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.deleteTitle(name)}
      scope={<Chip>{t.scope(tenantName)}</Chip>}
      effect={
        <Trans
          id="credentials.delete-effect"
          comment="Effect line of the delete confirmation. The placeholder is the name of the upstream credential, shown in bold."
        >
          This permanently deletes the upstream credential{" "}
          <ConfirmName className="font-semibold">{name}</ConfirmName> and
          discards its secret.
        </Trans>
      }
      consequences={[
        usedBy === undefined
          ? t.deleteConsequenceUnknown
          : t.deleteConsequenceUnused,
        t.deleteConsequenceSecret,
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
        const ids = blockerIds(e);
        if (ids) {
          // The error carries ids only (the envelope has no states); the credential's own usage, when the server sends
          // it, has them, and a fresh read corrects a stale list behind this dialog.
          const states = new Map(
            (credential.registries ?? []).map((r) => [
              r.id,
              usageState(r.state),
            ]),
          );
          setBlockers(
            ids.map((id) => {
              const known = mirrorsById.get(id);
              const state = states.get(id) ?? known?.state;
              return {
                id,
                mirror: state ? { ...known, id, state } : known,
              };
            }),
          );
          void client.invalidateQueries({
            queryKey: registryKeys.credentials(tenantId),
          });
          return;
        }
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
        await remove.mutateAsync(credential.id);
        toast.success(t.deleted(name));
        onDone();
      }}
    />
  );
}

function BlockedDialog({
  credential,
  tenantName,
  blockers,
  canOpenMirrors,
  mirrorsPath,
  onClose,
}: {
  credential: UpstreamCredential;
  tenantName: string;
  blockers: readonly Blocker[];
  canOpenMirrors: boolean;
  mirrorsPath: string;
  onClose: () => void;
}) {
  const t = useCredentialsMessages();
  const removedToo = blockers.some(
    (b) => b.mirror && b.mirror.state !== "active",
  );
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent size="md" scoped data-slot="credential-blocked">
        <DialogHeader scope={<Chip>{t.scope(tenantName)}</Chip>}>
          <DialogTitle>{t.blockedTitle(credential.name)}</DialogTitle>
          <DialogDescription>
            {t.blockedDescription(blockers.length)}
          </DialogDescription>
        </DialogHeader>
        <DialogBody>
          <ul
            aria-label={t.blockedMirrorsList}
            className="m-0 grid list-none gap-2 p-0"
          >
            {blockers.map((b) => (
              <li
                key={b.id}
                className="flex min-w-0 flex-wrap items-center gap-2"
              >
                {b.mirror && (b.mirror.name || b.mirror.state !== "active") ? (
                  <>
                    {canOpenMirrors ? (
                      <Link href={mirrorLink(mirrorsPath, b.mirror)}>
                        {mirrorUseLabel(b.mirror, t.mirrorFallback)}
                      </Link>
                    ) : (
                      <span>{mirrorUseLabel(b.mirror, t.mirrorFallback)}</span>
                    )}
                    {b.mirror.state !== "active" ? (
                      <span className="text-small text-fg-muted">
                        {b.mirror.state === "removed"
                          ? t.mirrorRemoved
                          : t.mirrorPurged}
                      </span>
                    ) : null}
                  </>
                ) : (
                  <span className="text-fg-muted">
                    {t.blockedUnknownMirror}{" "}
                    <span className="font-mono">{b.id}</span>
                  </span>
                )}
              </li>
            ))}
          </ul>
          {removedToo ? (
            <p className="m-0 mt-3 text-small text-fg-muted">
              {t.blockedRemovedNote}
            </p>
          ) : null}
        </DialogBody>
        <DialogFooter>
          <DialogClose asChild>
            <Button variant="primary">{t.blockedClose}</Button>
          </DialogClose>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
