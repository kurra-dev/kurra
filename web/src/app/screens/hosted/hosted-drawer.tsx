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

import { Timestamp } from "../../lib/timestamp";
import type { Registry } from "../../lib/types-registries";
import { tileProps } from "../package-detail/ecosystem";
import { ClientIpRangesSummary } from "../registry-common/client-ip-ranges";
import { ConnectSection } from "../registry-common/connect-section";
import { DeliveryFact } from "../registry-common/delivery-fact";
import {
  clientUrl,
  daysToRestore,
  isPurgeable,
  isRestorable,
  retentionEnd,
  settingEntries,
} from "../registry-common/registry-model";
import { RegistryStatusIcon } from "../registry-common/registry-status";
import { statusText } from "../registry-common/status-text";
import { NATIVE_PUBLISH, snippetTabs } from "../registry-common/snippets";
import { useHostedMessages } from "./hosted.messages";

export interface HostedDrawerProps {
  registry: Registry;
  tenantId: string;
  tenantName: string;
  zone: string;
  now: Date;
  /** The public base URL: the gateway and admin API host. */
  origin: string;
  /** The tenant's bucket name when known. */
  bucket: string | undefined;
  canAdmin: boolean;
  canHardDelete: boolean;
  /** Holds `upstream_access:write`: the client IP ranges' routes need it. */
  canAccess: boolean;
  /** The license includes client IP ranges. */
  licensedClientIp: boolean;
  onClose: () => void;
  onEdit: () => void;
  onRemove: () => void;
  /** Why Restore is unavailable when the tenant is at its hosted registry limit; undefined when it is not. */
  atLimitReason?: string | undefined;
  onRestore: () => void;
  onPurge: () => void;
}

/**
 * One hosted registry, inspected beside the list: where to publish and install (per-ecosystem snippets), whether strict mode is
 * on, where its content is stored, its lifecycle and, with the license, its client IP ranges. It only shows the registry: its
 * settings, reserved names, signing keys and client IP ranges are all changed on its Edit page, which Edit opens. Remove,
 * Restore and Purge are here and in the row menu.
 */
export function HostedDrawer({
  registry,
  tenantId,
  tenantName,
  zone,
  now,
  origin,
  bucket,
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
}: HostedDrawerProps) {
  const t = useHostedMessages();
  const url = clientUrl(registry, origin);
  const settings = settingEntries(registry);
  const restorable = isRestorable(registry, now);
  const end = retentionEnd(registry);
  const strict = registry.strict_mode ?? true;
  const adminGate = canAdmin ? {} : { unavailable: { reason: t.needsAdmin } };
  // Permission wins over the limit.
  const restoreReason = canAdmin ? atLimitReason : t.needsAdmin;
  const restoreGate = restoreReason
    ? { unavailable: { reason: restoreReason } }
    : {};
  const tabs = snippetTabs({ registry, origin, tenantId });
  const nativePublish = NATIVE_PUBLISH.has(registry.ecosystem);
  return (
    <Drawer
      variant="inspector"
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DrawerContent data-slot="hosted-drawer" dismissOnOutsidePress>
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
                  ? { action: { label: t.restoreLabel, onClick: onRestore } }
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
              <DescriptionListItem term={t.factStrict}>
                <span className="grid gap-1">
                  <span>{strict ? t.strictOn : t.strictOff}</span>
                  <span className="text-small text-fg-muted">
                    {strict ? t.strictOnDetail : t.strictOffDetail}
                  </span>
                </span>
              </DescriptionListItem>
              <DescriptionListItem term={t.factRetention}>
                {t.retentionValue(registry.retention_days)}
              </DescriptionListItem>
              <DeliveryFact registry={registry} />
              <DescriptionListItem term={t.factStorage} mono>
                {t.storagePrefix(bucket, registry.id)}
              </DescriptionListItem>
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
              <DescriptionListItem term={t.factCreated}>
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
                      {t.restorableUntil}{" "}
                      <Timestamp iso={end.toISOString()} timeZone={zone} />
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

            {registry.state === "active" ? (
              <ConnectSection tabs={tabs}>
                <p className="m-0 text-small text-fg-muted">{t.connectNote}</p>
                {!nativePublish ? (
                  <p className="m-0 text-small text-fg-muted">
                    {t.connectUploadNote}
                  </p>
                ) : null}
                {strict ? (
                  <p className="m-0 text-small text-fg-muted">
                    {t.connectStrictNote}
                  </p>
                ) : null}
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
