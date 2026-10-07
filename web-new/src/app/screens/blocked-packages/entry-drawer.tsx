import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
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
import { InlineAlert } from "@/components/inline-alert";
import { Link } from "@/components/link";
import { Skeleton } from "@/components/skeleton";
import { formatNumber } from "@/lib/i18n";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useBlockedArtifact } from "../../lib/queries/blocked-artifacts";
import { Timestamp } from "../../lib/timestamp";
import type { BlockedEntry } from "../../lib/types-blocked";
import { ecosystemLabel } from "../package-browser/ecosystem-map";
import { packageIdentity, referenceHref } from "./blocked-logic";
import {
  decisionLabel,
  gateExplanation,
  gateLabel,
  statusLabel,
  useBlockedMessages,
} from "./blocked-packages.messages";
import { BlockDecisionPill } from "./decision-pill";

export interface EntryDrawerProps {
  tenantID: string;
  tenantName: string;
  entryID: string;
  zone: string;
  onClose: () => void;
}

/** One refused package version in a drawer beside the list: which gate refused it, why, and how often. */
export function EntryDrawer({
  tenantID,
  tenantName,
  entryID,
  zone,
  onClose,
}: EntryDrawerProps) {
  const t = useBlockedMessages();
  const apiError = useApiErrorCopy();
  const entry = useBlockedArtifact(tenantID, entryID);
  const data = entry.data;
  const gone = entry.error instanceof APIError && entry.error.status === 404;

  return (
    <Drawer
      variant="inspector"
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DrawerContent data-slot="blocked-drawer" dismissOnOutsidePress>
        <DrawerHeader scope={<Chip>{t.scope(tenantName)}</Chip>}>
          <DrawerTitle>
            {data ? packageIdentity(data) : t.pageTitle}
          </DrawerTitle>
          <DrawerDescription>{t.drawerDescription}</DrawerDescription>
          {data ? (
            <BlockDecisionPill decision={data.decision} gate={data.gate} />
          ) : null}
        </DrawerHeader>
        <DrawerBody>
          {entry.isPending ? (
            <div
              role="status"
              aria-label={t.drawerLoading}
              className="grid gap-2"
            >
              <Skeleton style={{ width: "60%" }} />
              <Skeleton style={{ width: "80%" }} />
              <Skeleton style={{ width: "40%" }} />
            </div>
          ) : entry.isError ? (
            <InlineAlert
              tone="error"
              title={t.drawerErrorTitle}
              insertion="dynamic"
              action={
                gone
                  ? undefined
                  : {
                      label: t.retryAction,
                      onClick: () => void entry.refetch(),
                    }
              }
            >
              {gone ? t.drawerGone : apiError(entry.error).reason}
            </InlineAlert>
          ) : data ? (
            <EntryDetail entry={data} zone={zone} />
          ) : null}
        </DrawerBody>
        <DrawerFooter>
          <DrawerClose asChild>
            <Button variant="secondary">{t.closeAction}</Button>
          </DrawerClose>
        </DrawerFooter>
      </DrawerContent>
    </Drawer>
  );
}

function EntryDetail({ entry, zone }: { entry: BlockedEntry; zone: string }) {
  const t = useBlockedMessages();
  const stamp = (iso: string | undefined) => (
    <Timestamp iso={iso} timeZone={zone} />
  );
  return (
    <div className="grid gap-6">
      <DescriptionList variant="stacked">
        <DescriptionListItem term={t.factEcosystem}>
          {ecosystemLabel(entry.ecosystem)}
        </DescriptionListItem>
        {entry.version ? (
          <DescriptionListItem term={t.factVersion} mono>
            {entry.version}
          </DescriptionListItem>
        ) : null}
        {entry.path ? (
          <DescriptionListItem term={t.factFile} mono>
            {entry.path}
          </DescriptionListItem>
        ) : null}
        <DescriptionListItem term={t.factGate}>
          <span className="grid gap-1">
            <span>{gateLabel(entry.gate)}</span>
            <span className="text-small text-fg-muted">
              {gateExplanation(entry.gate)}
            </span>
          </span>
        </DescriptionListItem>
        <DescriptionListItem term={t.factDecision}>
          {decisionLabel(entry.decision)}
        </DescriptionListItem>
        <DescriptionListItem term={t.factStatus}>
          {statusLabel(entry.status)}
        </DescriptionListItem>
        <DescriptionListItem term={t.factFirstBlocked}>
          {stamp(entry.first_blocked_at)}
        </DescriptionListItem>
        <DescriptionListItem term={t.factLastBlocked}>
          {stamp(entry.last_blocked_at)}
        </DescriptionListItem>
        <DescriptionListItem term={t.factBlockedPulls}>
          <span className="grid gap-1">
            <span>{t.approx(formatNumber(entry.block_count))}</span>
            <span className="text-small text-fg-muted">{t.pullsNote}</span>
          </span>
        </DescriptionListItem>
        {entry.resolved_at ? (
          <DescriptionListItem term={t.factResolvedAt}>
            {stamp(entry.resolved_at)}
          </DescriptionListItem>
        ) : null}
      </DescriptionList>

      <section aria-labelledby="blocked-reasons" className="grid gap-2">
        <h3 id="blocked-reasons" className="text-body-strong">
          {t.reasonsHeading}
        </h3>
        {entry.reasons.length > 0 ? (
          <ul className="grid list-disc gap-1 ps-5">
            {entry.reasons.map((r, i) => (
              <li key={`${i}|${r}`} className="wrap-anywhere">
                {r}
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-fg-muted">{t.noReasons}</p>
        )}
      </section>

      {entry.reference_ids.length > 0 ? (
        <section aria-labelledby="blocked-refs" className="grid gap-2">
          <h3 id="blocked-refs" className="text-body-strong">
            {t.referencesHeading}
          </h3>
          <ul className="grid gap-1">
            {entry.reference_ids.map((id) => {
              const href = referenceHref(id);
              return (
                <li key={id} className="font-mono wrap-anywhere">
                  {href ? (
                    <Link
                      href={href}
                      external
                      mono
                      aria-label={t.openAdvisory(id)}
                    >
                      {id}
                    </Link>
                  ) : (
                    id
                  )}
                </li>
              );
            })}
          </ul>
        </section>
      ) : null}
    </div>
  );
}
