import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { CodeBlock } from "@/components/code-block";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import {
  Drawer,
  DrawerBody,
  DrawerClose,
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
import type {
  UpstreamCredential,
  UpstreamRow,
} from "../../lib/types-upstreams";
import { tileProps } from "../package-detail/ecosystem";
import { HealthPill } from "./health-pill";
import {
  clientAddress,
  clientSnippet,
  credentialLabel,
  usesHostname,
} from "./upstreams-model";
import { upstreamsMessages as t } from "./upstreams.messages";

export interface UpstreamDrawerProps {
  row: UpstreamRow;
  tenantName: string;
  zone: string;
  /** This origin: the gateway clients of a slug-addressed upstream connect to. */
  origin: string;
  /** undefined: the person cannot read credentials. null: none is attached. */
  credential: UpstreamCredential | null | undefined;
  credentialsHref: string;
  canWrite: boolean;
  onClose: () => void;
  onDelete: () => void;
}

/**
 * One upstream, inspected beside the list (a non-modal inspector at 1280 and wider, DRW-08): what it is, how clients reach it,
 * where it pulls from, the credential it uses, its health, and the snippet that points a client at it. Upstreams are not
 * editable in place (the API has no update): to change one, add the new one and delete this one.
 */
export function UpstreamDrawer({
  row,
  tenantName,
  zone,
  origin,
  credential,
  credentialsHref,
  canWrite,
  onClose,
  onDelete,
}: UpstreamDrawerProps) {
  const snippet = clientSnippet(row, origin);
  const health = row.health;
  return (
    <Drawer
      variant="inspector"
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DrawerContent data-slot="upstream-drawer">
        <DrawerHeader scope={<Chip>{t.drawerScope(tenantName)}</Chip>}>
          <DrawerTitle>{t.drawerTitle(row.name)}</DrawerTitle>
          <DrawerDescription>{t.drawerDescription}</DrawerDescription>
        </DrawerHeader>
        <DrawerBody>
          <div className="grid gap-6">
            <DescriptionList variant="stacked">
              <DescriptionListItem term={t.factEcosystem}>
                <EcosystemTile
                  {...tileProps(row.ecosystem)}
                  variant="named"
                  size="sm"
                />
              </DescriptionListItem>
              {row.ecosystem === "composer" || row.ecosystem === "rpm" ? (
                <DescriptionListItem term={t.factKind}>
                  {row.kind === "published"
                    ? t.kindPublishedValue
                    : t.kindMirrorValue}
                </DescriptionListItem>
              ) : null}
              <DescriptionListItem
                term={t.factAddress}
                mono
                copy={{
                  value: clientAddress(row, origin),
                  label: t.copyAddress,
                }}
              >
                {usesHostname(row.ecosystem)
                  ? row.address
                  : clientAddress(row, origin)}
              </DescriptionListItem>
              <DescriptionListItem
                term={t.factUpstream}
                mono
                {...(row.target
                  ? { copy: { value: row.target, label: t.copyUpstream } }
                  : {})}
              >
                {row.target ? row.target : t.noUpstreamPublished}
              </DescriptionListItem>
              <DescriptionListItem term={t.factCredential}>
                {credential === undefined ? (
                  <span className="text-fg-muted">
                    {EMPTY_VALUE}
                    <span className="sr-only">{t.credentialHidden}</span>
                  </span>
                ) : credential ? (
                  <span className="flex flex-wrap items-center gap-2">
                    <span>{credentialLabel(credential)}</span>
                    <Link href={credentialsHref}>{t.manageCredential}</Link>
                  </span>
                ) : (
                  <span className="grid gap-1">
                    <span className="text-fg-muted">{t.credentialNone}</span>
                    <span className="text-small text-fg-muted">
                      {t.credentialNoneDetail}
                    </span>
                    <Link href={credentialsHref}>{t.addCredential}</Link>
                  </span>
                )}
              </DescriptionListItem>
              <DescriptionListItem term={t.factHealth}>
                {health ? (
                  <span className="grid gap-1">
                    <HealthPill health={health} />
                    <span className="text-small text-fg-muted">
                      {health.status === "unknown"
                        ? t.healthUnknownDetail
                        : t.healthDetail(
                            health.successes,
                            health.successes + health.failures,
                            Math.round(health.window_secs / 60),
                          )}
                    </span>
                  </span>
                ) : (
                  <span className="text-fg-muted">{t.healthNotTracked}</span>
                )}
              </DescriptionListItem>
              <DescriptionListItem term={t.factAdded}>
                <Timestamp iso={row.created_at} timeZone={zone} />
              </DescriptionListItem>
              <DescriptionListItem
                term={t.factId}
                mono
                copy={{ value: row.id, label: t.copyId }}
              >
                {row.id}
              </DescriptionListItem>
            </DescriptionList>

            <section className="grid gap-2" aria-labelledby="upstream-connect">
              <h3
                id="upstream-connect"
                className="m-0 text-body-strong text-fg-default"
              >
                {t.connectTitle}
              </h3>
              <CodeBlock
                label={t.connectLabel}
                code={snippet.code}
                language={snippet.language}
                lineNumbers="off"
              />
              <p className="m-0 text-small text-fg-muted">{t.connectNote}</p>
            </section>
          </div>
        </DrawerBody>
        <DrawerFooter>
          <Button
            variant="danger"
            aria-haspopup="dialog"
            onClick={onDelete}
            {...(canWrite ? {} : { unavailable: { reason: t.needsWrite } })}
          >
            {t.deleteAction}
          </Button>
          <DrawerClose asChild>
            <Button>{t.closeDrawer}</Button>
          </DrawerClose>
        </DrawerFooter>
      </DrawerContent>
    </Drawer>
  );
}
