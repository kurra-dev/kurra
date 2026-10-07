import { useState, type ReactNode } from "react";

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
import { useToast } from "@/components/toast";
import { formatNumber } from "@/lib/i18n";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import {
  useBlockedArtifact,
  useRecheckBlockedArtifact,
} from "../../lib/queries/blocked-artifacts";
import { usePackageExceptions } from "../../lib/queries/governance-exceptions";
import { searchHref } from "../../layout/nav";
import { Timestamp } from "../../lib/timestamp";
import type { BlockedEntry } from "../../lib/types-blocked";
import type { GovernanceException } from "../../lib/types-shell";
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
import { AddExceptionDialog, RemoveExceptionDialog } from "./exception-dialogs";
import {
  exceptionSupported,
  matchOverride,
  recheckSupported,
} from "./exception-logic";

export interface EntryDrawerProps {
  tenantID: string;
  tenantName: string;
  entryID: string;
  zone: string;
  /** The person may add and remove exceptions (governance:write). */
  canWrite: boolean;
  onClose: () => void;
}

/** One refused package version in a drawer beside the list: which gate refused it, why, and how often. */
export function EntryDrawer({
  tenantID,
  tenantName,
  entryID,
  zone,
  canWrite,
  onClose,
}: EntryDrawerProps) {
  const t = useBlockedMessages();
  const apiError = useApiErrorCopy();
  const entry = useBlockedArtifact(tenantID, entryID);
  const data = entry.data;
  const [dialog, setDialog] = useState<"add" | "remove" | null>(null);
  const exceptions = usePackageExceptions(
    tenantID,
    data?.ecosystem ?? "",
    data?.name ?? "",
    data?.status === "excepted",
  );
  const exception = data
    ? matchOverride(exceptions.data ?? [], data)
    : undefined;
  const unsupported = data ? !exceptionSupported(data.gate) : false;
  const gone = entry.error instanceof APIError && entry.error.status === 404;
  const toast = useToast();
  const recheck = useRecheckBlockedArtifact(tenantID);
  const canRecheck =
    data !== undefined &&
    canWrite &&
    recheckSupported(data.gate) &&
    (data.status === "active" || data.status === "excepted");
  const runRecheck = () =>
    recheck.mutate(entryID, {
      onSuccess: (updated) =>
        toast.success(
          updated.status === "resolved"
            ? t.recheckResolvedToast
            : updated.status === "excepted"
              ? t.recheckExceptedToast
              : t.recheckActiveToast,
        ),
      onError: () => toast.error(t.recheckFailedToast),
    });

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
            <EntryDetail
              entry={data}
              zone={zone}
              showPackageLink
              exceptionSection={
                data.status === "excepted" ? (
                  <ExceptionSection
                    query={exceptions}
                    exception={exception}
                    zone={zone}
                  />
                ) : null
              }
            />
          ) : null}
        </DrawerBody>
        <DrawerFooter>
          {canRecheck ? (
            <Button
              variant="secondary"
              onClick={runRecheck}
              disabled={recheck.isPending}
            >
              {t.recheckAction}
            </Button>
          ) : null}
          {data && !unsupported && canWrite && data.status === "active" ? (
            <Button onClick={() => setDialog("add")}>
              {t.addExceptionAction}
            </Button>
          ) : null}
          {data && canWrite && data.status === "excepted" && exception ? (
            <Button variant="secondary" onClick={() => setDialog("remove")}>
              {t.removeExceptionAction}
            </Button>
          ) : null}
          {data && unsupported ? (
            <p className="me-auto text-small text-fg-muted">
              {t.exceptionUnsupported}
            </p>
          ) : null}
          <DrawerClose asChild>
            <Button variant="secondary">{t.closeAction}</Button>
          </DrawerClose>
        </DrawerFooter>
        {data && dialog === "add" ? (
          <AddExceptionDialog
            tenantID={tenantID}
            tenantName={tenantName}
            entry={data}
            onClose={() => setDialog(null)}
          />
        ) : null}
        {data && dialog === "remove" && exception ? (
          <RemoveExceptionDialog
            tenantID={tenantID}
            tenantName={tenantName}
            entry={data}
            exception={exception}
            onClose={() => setDialog(null)}
          />
        ) : null}
      </DrawerContent>
    </Drawer>
  );
}

function ExceptionSection({
  query,
  exception,
  zone,
}: {
  query: { isPending: boolean; isError: boolean };
  exception: GovernanceException | undefined;
  zone: string;
}) {
  const t = useBlockedMessages();
  const stamp = (iso: string | undefined) => (
    <Timestamp iso={iso} timeZone={zone} />
  );
  const scope = exception?.scope ?? "all";
  return (
    <section aria-labelledby="blocked-exception" className="grid gap-2">
      <h3 id="blocked-exception" className="text-body-strong">
        {t.exceptionHeading}
      </h3>
      {query.isPending ? (
        <div role="status" aria-label={t.exceptionLoading}>
          <Skeleton style={{ width: "60%" }} />
        </div>
      ) : query.isError ? (
        <p className="text-fg-muted">{t.exceptionLoadFailed}</p>
      ) : exception ? (
        <DescriptionList variant="stacked">
          <DescriptionListItem term={t.exceptionReason}>
            <span className="wrap-anywhere">{exception.reason ?? ""}</span>
          </DescriptionListItem>
          <DescriptionListItem term={t.exceptionAppliesTo}>
            {exception.version
              ? t.exceptionAppliesVersion(exception.version)
              : t.exceptionAppliesPackage}
          </DescriptionListItem>
          <DescriptionListItem term={t.exceptionScope}>
            {scope === "advisory"
              ? t.exceptionScopeAdvisory
              : scope === "license"
                ? t.exceptionScopeLicense
                : scope === "min_age"
                  ? t.exceptionScopeMinAge
                  : scope === "reputation"
                    ? t.exceptionScopeReputation
                    : t.exceptionScopeAll}
          </DescriptionListItem>
          {scope === "advisory" ? (
            <DescriptionListItem term={t.exceptionAdvisories} mono>
              {exception.accepted_advisory_ids?.length
                ? exception.accepted_advisory_ids.join(", ")
                : t.exceptionAnyAdvisory}
            </DescriptionListItem>
          ) : null}
          <DescriptionListItem term={t.exceptionExpires}>
            {exception.expires_at
              ? stamp(exception.expires_at)
              : t.exceptionNeverExpires}
          </DescriptionListItem>
          {exception.set_by_name || exception.set_by_id || exception.set_by ? (
            <DescriptionListItem term={t.exceptionSetBy}>
              {exception.set_by_name ?? exception.set_by_id ?? exception.set_by}
            </DescriptionListItem>
          ) : null}
          <DescriptionListItem term={t.exceptionSetAt}>
            {stamp(exception.set_at)}
          </DescriptionListItem>
        </DescriptionList>
      ) : (
        <p className="text-fg-muted">{t.exceptionMissing}</p>
      )}
    </section>
  );
}

/** The package browser's address for the entry's package (and version), in the current tenant. */
function packageHref(entry: BlockedEntry): string {
  const q = new URLSearchParams({
    ecosystem: entry.ecosystem,
    name: entry.name,
  });
  if (entry.version) q.set("version", entry.version);
  return `${searchHref}?${q.toString()}`;
}

/** The facts, reasons and references of one entry; shared by the tenant drawer and the organization one. */
export function EntryDetail({
  entry,
  zone,
  exceptionSection,
  showPackageLink = false,
}: {
  entry: BlockedEntry;
  zone: string;
  exceptionSection?: ReactNode;
  /** Link to the package in this tenant's browser (only right when the entry is this tenant's). */
  showPackageLink?: boolean;
}) {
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
        {entry.available_at && entry.status === "active" ? (
          <DescriptionListItem term={t.factAvailableAt}>
            <span className="grid gap-1">
              {stamp(entry.available_at)}
              <span className="text-small text-fg-muted">
                {t.availableNote}
              </span>
            </span>
          </DescriptionListItem>
        ) : null}
        {entry.resolved_at ? (
          <DescriptionListItem term={t.factResolvedAt}>
            {stamp(entry.resolved_at)}
          </DescriptionListItem>
        ) : null}
      </DescriptionList>

      {showPackageLink ? (
        <p>
          <Link href={packageHref(entry)}>{t.viewPackageAction}</Link>
        </p>
      ) : null}

      {exceptionSection}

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
