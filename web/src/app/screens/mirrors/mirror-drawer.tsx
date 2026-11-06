import { Trans } from "@lingui/react/macro";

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
import { InlineAlert } from "@/components/inline-alert";
import { Link } from "@/components/link";
import { EMPTY_VALUE } from "@/hooks";

import { Timestamp } from "../../lib/timestamp";
import type { Registry, UpstreamCredential } from "../../lib/types-registries";
import { tileProps } from "../package-detail/ecosystem";
import { ClientIpRangesSummary } from "../registry-common/client-ip-ranges";
import { ConnectSection } from "../registry-common/connect-section";
import { DeliveryFact } from "../registry-common/delivery-fact";
import {
  clientUrl,
  credentialLabel,
  daysToRestore,
  isDefaultMirror,
  isPurgeable,
  isRestorable,
  retentionEnd,
} from "../registry-common/registry-model";
import { RegistryStatusIcon } from "../registry-common/registry-status";
import { statusText } from "../registry-common/status-text";
import { snippetTabs } from "../registry-common/snippets";
import { settingEntries } from "./mirrors-model";
import { useMirrorsMessages } from "./mirrors.messages";

export interface MirrorDrawerProps {
  registry: Registry;
  tenantId: string;
  tenantName: string;
  zone: string;
  now: Date;
  /** The public base URL: the gateway clients of a path-addressed mirror connect to. */
  origin: string;
  /** Whether the deployment serves Homebrew's metadata (discovery); on when unknown. */
  homebrewMetadata?: boolean;
  /** undefined: the person cannot read credentials. */
  credential: UpstreamCredential | undefined;
  credentialsReadable: boolean;
  credentialsHref: string;
  canAdmin: boolean;
  canHardDelete: boolean;
  /** Holds `upstream_access:write`: the client IP ranges' routes need it. */
  canAccess: boolean;
  /** The license includes client IP ranges. */
  licensedClientIp: boolean;
  onClose: () => void;
  onEdit: () => void;
  onRemove: () => void;
  /** Why Restore is unavailable when the tenant is at its mirror limit; undefined when it is not. */
  atLimitReason?: string | undefined;
  onRestore: () => void;
  onPurge: () => void;
  onPurgeCache: () => void;
}

/**
 * One mirror, inspected beside the list (a non-modal inspector at 1280 and wider, DRW-08): what it is, how clients reach it,
 * where it pulls from, the credential it uses, its lifecycle, the snippet that points a client at it and, with the license,
 * its client IP ranges. It only shows the mirror: its settings, signing keys and client IP ranges are all changed on its
 * Edit page, which Edit opens. Remove, Restore and Purge are here and in the row menu.
 */
export function MirrorDrawer({
  registry,
  tenantId,
  tenantName,
  zone,
  now,
  origin,
  homebrewMetadata,
  credential,
  credentialsReadable,
  credentialsHref,
  canAdmin,
  canHardDelete,
  canAccess,
  licensedClientIp,
  onClose,
  onEdit,
  onRemove,
  atLimitReason,
  onRestore,
  onPurge,
  onPurgeCache,
}: MirrorDrawerProps) {
  const t = useMirrorsMessages();
  const url = clientUrl(registry, origin);
  const settings = settingEntries(registry);
  const restorable = isRestorable(registry, now);
  const end = retentionEnd(registry);
  const adminGate = canAdmin ? {} : { unavailable: { reason: t.needsAdmin } };
  // Permission wins over the limit.
  const restoreReason = canAdmin ? atLimitReason : t.needsAdmin;
  const restoreGate = restoreReason
    ? { unavailable: { reason: restoreReason } }
    : {};
  const tabs = snippetTabs({ registry, origin, tenantId, homebrewMetadata });
  return (
    <Drawer
      variant="inspector"
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DrawerContent data-slot="mirror-drawer" dismissOnOutsidePress>
        <DrawerHeader scope={<Chip>{t.scope(tenantName)}</Chip>}>
          <DrawerTitle>{registry.display_name}</DrawerTitle>
          <DrawerDescription>{t.drawerDescription}</DrawerDescription>
        </DrawerHeader>
        <DrawerBody>
          <div className="grid gap-6">
            {registry.state === "removed" ? (
              <InlineAlert
                tone="warning"
                insertion="static"
                {...(restorable && !atLimitReason
                  ? {
                      action: {
                        label: t.restoreLabel,
                        onClick: onRestore,
                      },
                    }
                  : {})}
              >
                {restorable
                  ? t.removedBanner(daysToRestore(registry, now))
                  : t.removedExpiredBanner}
                {/* The banner's action cannot be unavailable, so the reason is said here. */}
                {restorable && atLimitReason ? ` ${atLimitReason}` : null}
              </InlineAlert>
            ) : null}
            {registry.state === "purged" ? (
              <InlineAlert tone="info" insertion="static">
                {t.purgedBanner}
              </InlineAlert>
            ) : null}
            {registry.warnings?.length ? (
              <InlineAlert
                tone="warning"
                insertion="static"
                title={t.warningsTitle}
              >
                <ul className="m-0 grid list-none gap-1 p-0">
                  {registry.warnings.map((w) => (
                    <li key={w}>{w}</li>
                  ))}
                </ul>
              </InlineAlert>
            ) : null}

            <DescriptionList variant="stacked">
              <DescriptionListItem term={t.factStatus}>
                <span className="flex items-center gap-2">
                  <RegistryStatusIcon registry={registry} now={now} />
                  <span>{statusText(registry, now)}</span>
                </span>
              </DescriptionListItem>
              <DescriptionListItem term={t.factEcosystem}>
                <EcosystemTile
                  {...tileProps(registry.ecosystem)}
                  variant="named"
                  size="sm"
                />
              </DescriptionListItem>
              <DescriptionListItem
                term={t.factAddress}
                mono
                copy={{ value: url, label: t.copyAddress }}
              >
                {url}
              </DescriptionListItem>
              <DescriptionListItem
                term={t.factUpstream}
                mono
                {...(registry.upstream_url
                  ? {
                      copy: {
                        value: registry.upstream_url,
                        label: t.copyUpstream,
                      },
                    }
                  : {})}
              >
                {registry.upstream_url ?? EMPTY_VALUE}
              </DescriptionListItem>
              <DescriptionListItem term={t.factCredential}>
                {!registry.upstream_credential_id ? (
                  <span className="grid gap-1">
                    <span className="text-fg-muted">{t.credentialNone}</span>
                    <span className="text-small text-fg-muted">
                      {registry.credential_recommended
                        ? t.credentialRecommendedDetail
                        : t.credentialNoneDetail}
                    </span>
                  </span>
                ) : credential ? (
                  <span className="flex flex-wrap items-center gap-2">
                    <span>{credentialLabel(credential)}</span>
                    <Link
                      href={`${credentialsHref}?credential=${encodeURIComponent(credential.id)}`}
                    >
                      {t.manageCredential}
                    </Link>
                  </span>
                ) : (
                  <span className="grid gap-1">
                    <span className="text-fg-muted">
                      {credentialsReadable ? t.credentialMissing : EMPTY_VALUE}
                    </span>
                    <span className="text-small text-fg-muted">
                      {credentialsReadable
                        ? t.credentialGoneDetail
                        : t.credentialHidden}
                    </span>
                  </span>
                )}
              </DescriptionListItem>
              {credential ? (
                <DescriptionListItem term={t.factRateLimit}>
                  {credential.upstream_rate_limit ? (
                    t.rateLimitValue(
                      credential.upstream_rate_limit.requests_per_second,
                      credential.upstream_rate_limit.burst,
                      credential.name,
                    )
                  ) : (
                    <span className="text-fg-muted">
                      {t.rateLimitNone(credential.name)}
                    </span>
                  )}
                </DescriptionListItem>
              ) : null}
              <DescriptionListItem term={t.factRetention}>
                {t.retentionValue(registry.retention_days)}
              </DescriptionListItem>
              <DeliveryFact registry={registry} />
              <DescriptionListItem term={t.factSlug} mono>
                <span className="flex flex-wrap items-center gap-2">
                  <span>{registry.slug}</span>
                  <span className="font-sans text-small text-fg-muted">
                    {t.slugNote}
                  </span>
                </span>
              </DescriptionListItem>
              {settings.length > 0 ? (
                <DescriptionListItem term={t.factSettings} mono>
                  <span className="grid gap-0.5">
                    {settings.map(([k, v]) => (
                      <span key={k}>{t.settingValue(k, v)}</span>
                    ))}
                  </span>
                </DescriptionListItem>
              ) : null}
              <DescriptionListItem term={t.factAdded}>
                <Timestamp iso={registry.created_at} timeZone={zone} />
              </DescriptionListItem>
              <DescriptionListItem term={t.factUpdated}>
                <Timestamp iso={registry.updated_at} timeZone={zone} />
              </DescriptionListItem>
              {registry.deleted_at ? (
                <DescriptionListItem term={t.factRemoved}>
                  <Timestamp iso={registry.deleted_at} timeZone={zone} />
                  {end && registry.state === "removed" ? (
                    <span className="ml-2 text-small text-fg-muted">
                      <Trans
                        id="mirrors.restorable-until"
                        comment="Next to the removal time in the details panel. The placeholder slot is the time when the mirror stops being restorable."
                      >
                        Restorable until{" "}
                        <Timestamp iso={end.toISOString()} timeZone={zone} />
                      </Trans>
                    </span>
                  ) : null}
                </DescriptionListItem>
              ) : null}
              {registry.purged_at ? (
                <DescriptionListItem term={t.factPurged}>
                  <Timestamp iso={registry.purged_at} timeZone={zone} />
                </DescriptionListItem>
              ) : null}
              <DescriptionListItem
                term={t.factId}
                mono
                copy={{ value: registry.id, label: t.copyId }}
              >
                {registry.id}
              </DescriptionListItem>
            </DescriptionList>
            {isDefaultMirror(registry) ? (
              <p className="m-0 text-small text-fg-muted">{t.defaultNote}</p>
            ) : null}

            {registry.state === "active" ? (
              <ConnectSection tabs={tabs}>
                <p className="m-0 text-small text-fg-muted">{t.connectNote}</p>
              </ConnectSection>
            ) : null}

            {registry.state === "active" ? (
              <ClientIpRangesSummary
                registry={registry}
                tenantId={tenantId}
                canManage={canAccess}
                licensed={licensedClientIp}
              />
            ) : null}
          </div>
        </DrawerBody>
        {registry.state === "active" || registry.state === "removed" ? (
          <DrawerFooter>
            {registry.state === "active" ? (
              <>
                <Button
                  variant="danger"
                  aria-haspopup="dialog"
                  onClick={onRemove}
                  {...adminGate}
                >
                  {t.removeAction}
                </Button>
                <Button aria-haspopup="dialog" onClick={onEdit} {...adminGate}>
                  {t.editAction}
                </Button>
                {canHardDelete ? (
                  <Button
                    variant="danger"
                    aria-haspopup="dialog"
                    onClick={onPurgeCache}
                  >
                    {t.purgeCacheAction}
                  </Button>
                ) : null}
              </>
            ) : null}
            {registry.state === "removed" && restorable ? (
              <Button onClick={onRestore} {...restoreGate}>
                {t.restoreLabel}
              </Button>
            ) : null}
            {isPurgeable(registry) && registry.state === "removed" ? (
              <Button
                variant="danger"
                aria-haspopup="dialog"
                onClick={onPurge}
                {...(canHardDelete
                  ? {}
                  : { unavailable: { reason: t.needsHardDelete } })}
              >
                {t.purgeAction}
              </Button>
            ) : null}
          </DrawerFooter>
        ) : null}
      </DrawerContent>
    </Drawer>
  );
}
