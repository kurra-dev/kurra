import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import {
  Drawer,
  DrawerBody,
  DrawerContent,
  DrawerDescription,
  DrawerFooter,
  DrawerHeader,
  DrawerTitle,
} from "@/components/drawer";
import { EcosystemTile } from "@/components/ecosystem-tile";
import { Link } from "@/components/link";
import { EMPTY_VALUE } from "@/hooks";

import { Timestamp } from "../../lib/timestamp";
import type { UpstreamCredential } from "../../lib/types-registries";
import { tileProps } from "../package-detail/ecosystem";
import {
  isScheme,
  mirrorLink,
  mirrorUseLabel,
  schemeName,
  type MirrorUse,
} from "./credentials-model";
import { useCredentialsMessages } from "./credentials.messages";
import { VerifyPanel, type VerifyCandidate } from "./verify-panel";

export interface CredentialDrawerProps {
  credential: UpstreamCredential;
  tenantId: string;
  tenantName: string;
  zone: string;
  /** The mirrors using it. */
  usedBy: readonly MirrorUse[];
  mirrorsPath: string;
  /** This person can open a mirror (registries:read): names are links, else plain text. */
  canOpenMirrors: boolean;
  /** The active mirrors a check can run against (the ones using it, else every active mirror this person can list). */
  verifyCandidates: readonly VerifyCandidate[];
  /** Why there is nothing to check against when this person cannot list mirrors. */
  canListMirrors: boolean;
  canWrite: boolean;
  onClose: () => void;
  onEdit: () => void;
  onRotate: () => void;
  onDelete: () => void;
}

/**
 * One credential, inspected beside the list (a non-modal inspector at 1280 and wider): how it signs in, what it is
 * for, and the mirrors that use it. There is no secret here and no entry for one, because a secret field never lives in
 * a drawer: Rotate secret opens a dialog.
 */
export function CredentialDrawer({
  credential,
  tenantId,
  tenantName,
  zone,
  usedBy,
  mirrorsPath,
  canOpenMirrors,
  verifyCandidates,
  canListMirrors,
  canWrite,
  onClose,
  onEdit,
  onRotate,
  onDelete,
}: CredentialDrawerProps) {
  const t = useCredentialsMessages();
  const gate = canWrite ? {} : { unavailable: { reason: t.needsWrite } };
  return (
    <Drawer
      variant="inspector"
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DrawerContent data-slot="credential-drawer" dismissOnOutsidePress>
        <DrawerHeader scope={<Chip>{t.scope(tenantName)}</Chip>}>
          <DrawerTitle>{credential.name}</DrawerTitle>
          <DrawerDescription>{t.drawerDescription}</DrawerDescription>
        </DrawerHeader>
        <DrawerBody>
          <DescriptionList variant="stacked">
            <DescriptionListItem term={t.factScheme}>
              <span className="grid gap-1">
                <span>{schemeName(credential.scheme)}</span>
                {isScheme(credential.scheme) ? (
                  <span className="text-small text-fg-muted">
                    {t.schemeHelp[credential.scheme]}
                  </span>
                ) : null}
              </span>
            </DescriptionListItem>
            {credential.scheme === "basic" ? (
              <DescriptionListItem
                term={t.factUsername}
                mono
                {...(credential.username
                  ? {
                      copy: {
                        value: credential.username,
                        label: t.copyUsername,
                      },
                    }
                  : {})}
              >
                {credential.username ?? EMPTY_VALUE}
              </DescriptionListItem>
            ) : null}
            <DescriptionListItem term={t.factDescription}>
              {credential.description || EMPTY_VALUE}
            </DescriptionListItem>
            <DescriptionListItem term={t.factAllowedUpstreams} mono>
              {credential.allowed_upstreams.length === 0 ? (
                <span className="font-sans text-fg-muted">
                  {t.allowedUpstreamsNone}
                </span>
              ) : (
                <ul
                  aria-label={t.factAllowedUpstreams}
                  className="m-0 grid list-none gap-1 p-0"
                >
                  {credential.allowed_upstreams.map((u) => (
                    <li key={u} className="break-all">
                      {u}
                    </li>
                  ))}
                </ul>
              )}
            </DescriptionListItem>
            <DescriptionListItem term={t.factRateLimit}>
              {credential.upstream_rate_limit ? (
                t.rateLimitValue(
                  credential.upstream_rate_limit.requests_per_second,
                  credential.upstream_rate_limit.burst,
                )
              ) : (
                <span className="text-fg-muted">{t.rateLimitNone}</span>
              )}
            </DescriptionListItem>
            <DescriptionListItem term={t.factSecret}>
              <span className="text-fg-muted">{t.secretNote}</span>
            </DescriptionListItem>
            <DescriptionListItem term={t.factUsedBy}>
              {usedBy.length === 0 ? (
                <span className="text-fg-muted">{t.usedByNone}</span>
              ) : (
                <ul
                  aria-label={t.factUsedBy}
                  className="m-0 grid list-none gap-2 p-0"
                >
                  {usedBy.map((m) => (
                    <li
                      key={m.id}
                      className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1"
                    >
                      {canOpenMirrors ? (
                        <Link href={mirrorLink(mirrorsPath, m)}>
                          {mirrorUseLabel(m, t.mirrorFallback)}
                        </Link>
                      ) : (
                        <span>{mirrorUseLabel(m, t.mirrorFallback)}</span>
                      )}
                      {m.ecosystem ? (
                        <EcosystemTile
                          {...tileProps(m.ecosystem)}
                          variant="named"
                          size="sm"
                        />
                      ) : null}
                      {m.state !== "active" ? (
                        <span className="text-small text-fg-muted">
                          {m.state === "removed"
                            ? t.mirrorRemoved
                            : t.mirrorPurged}
                        </span>
                      ) : null}
                    </li>
                  ))}
                </ul>
              )}
            </DescriptionListItem>
            <DescriptionListItem term={t.factCreated}>
              <Timestamp iso={credential.created_at} timeZone={zone} />
            </DescriptionListItem>
            <DescriptionListItem term={t.factUpdated}>
              <Timestamp iso={credential.updated_at} timeZone={zone} />
            </DescriptionListItem>
            {/* The secret's own age, which a rename does not move. */}
            <DescriptionListItem term={t.factRotated}>
              <Timestamp iso={credential.secret_rotated_at} timeZone={zone} />
            </DescriptionListItem>
            <DescriptionListItem term={t.factLastUsed}>
              <span className="grid gap-1">
                {credential.last_used_at ? (
                  <Timestamp iso={credential.last_used_at} timeZone={zone} />
                ) : (
                  <span className="text-fg-muted">{t.neverUsed}</span>
                )}
                <span className="text-small text-fg-muted">
                  {t.lastUsedNote}
                </span>
              </span>
            </DescriptionListItem>
            <DescriptionListItem term={t.factVerify}>
              <VerifyPanel
                key={credential.id}
                tenantId={tenantId}
                credential={credential}
                candidates={verifyCandidates}
                canListMirrors={canListMirrors}
                canWrite={canWrite}
                zone={zone}
              />
            </DescriptionListItem>
            <DescriptionListItem
              term={t.factId}
              mono
              copy={{ value: credential.id, label: t.copyId }}
            >
              {credential.id}
            </DescriptionListItem>
          </DescriptionList>
        </DrawerBody>
        <DrawerFooter>
          <Button
            variant="danger"
            aria-haspopup="dialog"
            onClick={onDelete}
            {...gate}
          >
            {t.deleteAction}
          </Button>
          <Button aria-haspopup="dialog" onClick={onRotate} {...gate}>
            {t.rotateAction}
          </Button>
          <Button aria-haspopup="dialog" onClick={onEdit} {...gate}>
            {t.editAction}
          </Button>
        </DrawerFooter>
      </DrawerContent>
    </Drawer>
  );
}
