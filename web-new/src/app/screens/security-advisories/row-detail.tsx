import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { Link } from "@/components/link";
import { SeverityPill } from "@/components/severity-pill";
import { formatNumber } from "@/lib/i18n";

import type { AdvisoryQuarantineVerdict } from "../../lib/types-package-detail";
import { Timestamp } from "../../lib/timestamp";
import { ecosystemLabel } from "../package-browser/ecosystem-map";
import { useAdvisoriesMessages } from "./advisories.messages";
import { AdvisoryTable } from "./advisory-table";
import { DecisionCell } from "./decision-pill";
import { coordinate, packageHref, type AdvisoryRow } from "./rows";

export interface VerdictLookup {
  /** The enterprise verdict list applies (entitled). */
  enabled: boolean;
  loading: boolean;
  error: boolean;
  verdict: AdvisoryQuarantineVerdict | undefined;
}

/**
 * The expanded row: every field the list returns, plus (when the tenant is entitled to advisory quarantine) the
 * verdict's reasons and matched advisory ids. The advisories (id, title, link; up to 10) come with the row.
 */
export function RowDetail({
  row,
  lookup,
  onOpen,
}: {
  row: AdvisoryRow;
  lookup: VerdictLookup;
  onOpen: (href: string) => void;
}) {
  const t = useAdvisoriesMessages();
  const r = row.row;
  const href = packageHref(r);
  const { verdict } = lookup;
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <DescriptionList variant="grid" density="compact">
        <DescriptionListItem
          term={t.detailPackage}
          mono
          copy={{ value: coordinate(r), label: t.copyCoordinates }}
        >
          {r.name}
        </DescriptionListItem>
        <DescriptionListItem term={t.detailVersion} mono>
          {r.version}
        </DescriptionListItem>
        <DescriptionListItem term={t.detailEcosystem}>
          {ecosystemLabel(r.ecosystem)}
        </DescriptionListItem>
        <DescriptionListItem term={t.detailSeverity}>
          <SeverityPill severity={r.worst_severity} />
        </DescriptionListItem>
        <DescriptionListItem term={t.detailCount}>
          {formatNumber(r.advisory_count)}
        </DescriptionListItem>
        <DescriptionListItem term={t.detailChecked}>
          <Timestamp iso={r.checked_at} />
        </DescriptionListItem>
        <DescriptionListItem term={t.detailDecision}>
          <DecisionCell
            decision={r.decision}
            reasons={verdict?.reasons}
            fallbackReason={t.fallbackReason(t.severityLabel(r.worst_severity))}
          />
        </DescriptionListItem>
        {lookup.enabled && r.decision ? (
          <>
            <DescriptionListItem
              term={t.detailReasons}
              className="col-span-full"
            >
              {lookup.loading
                ? t.detailVerdictLoading
                : lookup.error
                  ? t.detailVerdictError
                  : verdict
                    ? verdict.reasons && verdict.reasons.length > 0
                      ? t.reasonList(verdict.reasons)
                      : undefined
                    : t.detailNoVerdict}
            </DescriptionListItem>
            <DescriptionListItem
              term={t.detailMatched}
              mono
              className="col-span-full"
            >
              {verdict?.matched_advisory_ids &&
              verdict.matched_advisory_ids.length > 0
                ? t.reasonList(verdict.matched_advisory_ids)
                : undefined}
            </DescriptionListItem>
          </>
        ) : null}
        <DescriptionListItem term={t.openPackage} className="col-span-full">
          <Link
            href={href}
            aria-label={t.openPackageLabel(coordinate(r))}
            onClick={(e) => {
              if (e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey) {
                e.preventDefault();
                onOpen(href);
              }
            }}
          >
            {coordinate(r)}
          </Link>
        </DescriptionListItem>
      </DescriptionList>
      {r.advisories && r.advisories.length > 0 ? (
        <section aria-label={t.detailAdvisories} className="min-w-0">
          <h3 className="m-0 mb-1 text-small-strong text-fg-default">
            {t.detailAdvisories}
          </h3>
          <AdvisoryTable
            advisories={r.advisories}
            total={r.advisory_count}
            caption={coordinate(r)}
          />
        </section>
      ) : null}
    </div>
  );
}
