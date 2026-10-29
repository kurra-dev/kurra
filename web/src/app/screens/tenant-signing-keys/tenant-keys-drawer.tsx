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
  DrawerHeader,
  DrawerTitle,
} from "@/components/drawer";
import { EcosystemTile } from "@/components/ecosystem-tile";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";

import { Timestamp } from "../../lib/timestamp";
import type {
  SigningKeyType,
  TenantSigningKey,
} from "../../lib/types-registries";
import { tileProps } from "../package-detail/ecosystem";
import { registryKeysUrl } from "../registry-common/signing-keys-model";
import { useSigningKeysMessages } from "../registry-common/signing-keys.messages";
import { tenantKeyName } from "./tenant-keys-model";
import { useTenantKeysMessages } from "./tenant-keys.messages";

/**
 * One key, inspected beside the list: what it is and every registry it is registered on, each linking to that
 * registry's own signing keys page, where it is revoked.
 */
export function TenantKeyDrawer({
  signingKey,
  tenantName,
  onClose,
}: {
  signingKey: TenantSigningKey;
  tenantName: string;
  onClose: () => void;
}) {
  const t = useTenantKeysMessages();
  const keys = useSigningKeysMessages();
  return (
    <Drawer
      variant="inspector"
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DrawerContent data-slot="tenant-key-drawer" dismissOnOutsidePress>
        <DrawerHeader scope={<Chip>{keys.scope(tenantName)}</Chip>}>
          <DrawerTitle>{tenantKeyName(signingKey)}</DrawerTitle>
          <DrawerDescription>{t.drawerDescription}</DrawerDescription>
        </DrawerHeader>
        <DrawerBody>
          <DescriptionList variant="stacked">
            <DescriptionListItem term={keys.colKind}>
              {keys.typeName(signingKey.key_type as SigningKeyType)}
            </DescriptionListItem>
            <DescriptionListItem
              term={keys.factKeyId}
              mono
              copy={{ value: signingKey.key_id, label: t.copyKeyId }}
            >
              {signingKey.key_id}
            </DescriptionListItem>
            <DescriptionListItem
              term={keys.factFingerprint}
              mono
              copy={{ value: signingKey.fingerprint, label: t.copyFingerprint }}
            >
              <span className="break-all">{signingKey.fingerprint}</span>
            </DescriptionListItem>
            <DescriptionListItem term={keys.factAlgorithm}>
              {keys.algorithm(signingKey.algorithm, signingKey.bits)}
            </DescriptionListItem>
            <DescriptionListItem term={keys.factExpires}>
              {signingKey.expires_at_key ? (
                <Timestamp iso={signingKey.expires_at_key} format="date" />
              ) : (
                <span className="text-fg-muted">{keys.noExpiry}</span>
              )}
            </DescriptionListItem>
            <DescriptionListItem term={t.factRegistries}>
              {/* Glyph, kind glyph, name and badge are columns shared by every row, so they line up down the list. */}
              <ul
                aria-label={t.factRegistries}
                className="m-0 grid list-none grid-cols-[auto_auto_minmax(0,1fr)_auto] items-center gap-x-2 gap-y-2 p-0"
              >
                {signingKey.registries.map((r) => {
                  const kind =
                    r.kind === "hosted"
                      ? t.registryKindHosted
                      : t.registryKindMirror;
                  return (
                    <li
                      key={r.key_id}
                      className="col-span-4 grid min-w-0 grid-cols-subgrid items-center"
                    >
                      <EcosystemTile
                        {...tileProps(r.ecosystem)}
                        variant="glyph"
                        size="sm"
                      />
                      <Tooltip kind="name">
                        <TooltipTrigger asChild>
                          <span
                            role="img"
                            aria-label={kind}
                            className="inline-flex size-5 items-center justify-center text-fg-muted"
                          >
                            <Icon
                              name={r.kind === "hosted" ? "hosted" : "mirror"}
                              size={16}
                            />
                          </span>
                        </TooltipTrigger>
                        <TooltipContent>{kind}</TooltipContent>
                      </Tooltip>
                      <Link
                        href={registryKeysUrl(r.kind, r.registry_id, r.key_id)}
                        truncate
                      >
                        {r.display_name}
                      </Link>
                      <span>
                        {r.revoked_at ? (
                          <Chip>{t.revokedOnRegistry}</Chip>
                        ) : null}
                      </span>
                    </li>
                  );
                })}
              </ul>
            </DescriptionListItem>
          </DescriptionList>
        </DrawerBody>
      </DrawerContent>
    </Drawer>
  );
}
