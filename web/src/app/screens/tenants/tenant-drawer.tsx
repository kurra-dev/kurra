import { Badge } from "@/components/badge";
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
import { InlineAlert } from "@/components/inline-alert";

import { Timestamp } from "../../lib/timestamp";
import { TenantSsoAccess } from "../org-settings/sso/tenant-rules";
import type { RowGates } from "./columns";
import { TenantStatus } from "./tenant-status";
import type { QuotaState, TenantRow } from "./tenants-model";
import { useTenantsMessages } from "./tenants.messages";

export interface TenantDrawerProps {
  tenant: TenantRow;
  orgName: string;
  zone: string;
  isCurrent: boolean;
  /** The organization's tenant limit and use; null when no limit applies. */
  quota: QuotaState | null;
  /** The person has no account in this tenant, so cannot switch into it (known once the switcher's list loaded). */
  noAccount: boolean;
  gates: RowGates;
  onClose: () => void;
  onRename: () => void;
  onSwitch: () => void;
  /** Absent when single sign-on's rules decide tenant access, so Give access is not offered. */
  onGrant?: () => void;
  onDelete: () => void;
  onRestore: () => void;
  onPurge: () => void;
}

const reason = (why: string | undefined) =>
  why ? { unavailable: { reason: why } } : {};

/**
 * One tenant, inspected beside the list (a non-modal inspector at 1280 and wider): its identifiers, how many people have
 * an account in it, where it stands against the organization's tenant limit, and who gets which role in it through
 * single sign-on (the tenant's sign-in rules).
 */
export function TenantDrawer({
  tenant,
  orgName,
  zone,
  isCurrent,
  quota,
  noAccount,
  gates,
  onClose,
  onRename,
  onSwitch,
  onGrant,
  onDelete,
  onRestore,
  onPurge,
}: TenantDrawerProps) {
  const t = useTenantsMessages();
  return (
    <Drawer
      variant="inspector"
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DrawerContent data-slot="tenant-drawer" dismissOnOutsidePress>
        <DrawerHeader scope={<Chip>{t.scope(orgName)}</Chip>}>
          <DrawerTitle>{tenant.name}</DrawerTitle>
          <DrawerDescription>{t.drawerDescription}</DrawerDescription>
        </DrawerHeader>
        <DrawerBody>
          {tenant.removed ? (
            <InlineAlert tone="warning" insertion="static">
              {tenant.purging ? t.purgingBanner : t.removedBanner}
            </InlineAlert>
          ) : null}
          {noAccount && !isCurrent && !tenant.removed ? (
            <InlineAlert tone="info" insertion="dynamic">
              {t.drawerNoAccount}
            </InlineAlert>
          ) : null}
          <DescriptionList variant="stacked">
            <DescriptionListItem term={t.factName}>
              <span className="flex min-w-0 flex-wrap items-center gap-2">
                <span className="wrap-anywhere">{tenant.name}</span>
                {isCurrent ? <Badge>{t.currentTag}</Badge> : null}
              </span>
            </DescriptionListItem>
            <DescriptionListItem
              term={t.factSlug}
              mono
              copy={{ value: tenant.slug, label: t.copySlug }}
            >
              <span className="grid gap-1">
                <span>{tenant.slug}</span>
                <span className="font-sans text-small text-fg-muted">
                  {t.slugNote}
                </span>
              </span>
            </DescriptionListItem>
            <DescriptionListItem term={t.factMembers}>
              <span className="grid gap-1">
                <span>{tenant.member_count}</span>
                <span className="text-small text-fg-muted">
                  {t.membersNote}
                </span>
              </span>
            </DescriptionListItem>
            <DescriptionListItem term={t.factRegistries}>
              <span className="grid gap-1">
                <span>{tenant.registry_count}</span>
                <span className="text-small text-fg-muted">
                  {t.registriesNote}
                </span>
              </span>
            </DescriptionListItem>
            {tenant.removed ? (
              <DescriptionListItem term={t.factStatus}>
                <TenantStatus row={tenant} messages={t} />
              </DescriptionListItem>
            ) : null}
            {tenant.removed && tenant.deleted_at ? (
              <DescriptionListItem term={t.factRemoved}>
                <Timestamp iso={tenant.deleted_at} timeZone={zone} />
              </DescriptionListItem>
            ) : (
              <DescriptionListItem term={t.factCurrent}>
                {isCurrent ? t.currentYes : t.currentNo}
              </DescriptionListItem>
            )}
            {quota ? (
              <DescriptionListItem term={t.factLimit}>
                {t.tenantsChip(quota.used, quota.max)}
              </DescriptionListItem>
            ) : null}
            <DescriptionListItem term={t.factCreated}>
              <Timestamp iso={tenant.created_at} timeZone={zone} />
            </DescriptionListItem>
            <DescriptionListItem
              term={t.factId}
              mono
              copy={{ value: tenant.id, label: t.copyId }}
            >
              {tenant.id}
            </DescriptionListItem>
          </DescriptionList>
          {tenant.removed ? null : (
            <TenantSsoAccess tenant={{ id: tenant.id, name: tenant.name }} />
          )}
        </DrawerBody>
        <DrawerFooter>
          {tenant.removed ? (
            <>
              <Button
                variant="danger"
                aria-haspopup="dialog"
                onClick={onPurge}
                {...reason(gates.purge)}
              >
                {t.purgeAction}
              </Button>
              {tenant.purging ? null : (
                <Button
                  aria-haspopup="dialog"
                  onClick={onRestore}
                  {...reason(gates.restore)}
                >
                  {t.restoreAction}
                </Button>
              )}
            </>
          ) : (
            <>
              <Button
                variant="danger"
                aria-haspopup="dialog"
                onClick={onDelete}
                {...reason(gates.delete)}
              >
                {t.deleteAction}
              </Button>
              <Button
                aria-haspopup="dialog"
                onClick={onRename}
                {...reason(gates.rename)}
              >
                {t.renameAction}
              </Button>
              {onGrant ? (
                <Button
                  aria-haspopup="dialog"
                  onClick={onGrant}
                  {...reason(gates.grant)}
                >
                  {t.grantAction}
                </Button>
              ) : null}
              <Button onClick={onSwitch} {...reason(gates.switch)}>
                {t.switchAction}
              </Button>
            </>
          )}
        </DrawerFooter>
      </DrawerContent>
    </Drawer>
  );
}
