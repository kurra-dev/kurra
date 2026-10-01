import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { Link } from "@/components/link";

import type { AdvisoryQuarantineVerdict } from "../../lib/types-package-detail";
import { Timestamp } from "../../lib/timestamp";
import { ecosystemLabel } from "../package-browser/ecosystem-map";
import { advisoriesMessages as t } from "./advisories.messages";
import { DecisionCell } from "./decision-pill";
import {
  coordinate,
  packageHref,
  severityLabel,
  type AdvisoryRow,
} from "./rows";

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
  const r = row.row;
  const href = packageHref(r);
  const { verdict } = lookup;
  return (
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
        {severityLabel(r.worst_severity)}
      </DescriptionListItem>
      <DescriptionListItem term={t.detailCount}>
        {r.advisory_count.toLocaleString()}
      </DescriptionListItem>
      <DescriptionListItem term={t.detailChecked}>
        <Timestamp iso={r.checked_at} />
      </DescriptionListItem>
      <DescriptionListItem term={t.detailDecision}>
        <DecisionCell
          decision={r.decision}
          reasons={verdict?.reasons}
          fallbackReason={t.fallbackReason(severityLabel(r.worst_severity))}
        />
      </DescriptionListItem>
      {r.advisories && r.advisories.length > 0 ? (
        <DescriptionListItem
          term={t.detailAdvisories}
          className="col-span-full"
        >
          <ul className="flex flex-col gap-1" data-slot="advisory-list">
            {r.advisories.map((a) => (
              <li key={a.id} className="min-w-0">
                {a.url && /^https?:\/\//i.test(a.url) ? (
                  <Link href={a.url} external>
                    {t.advisoryLabel(a.id, a.title)}
                  </Link>
                ) : (
                  <span>{t.advisoryLabel(a.id, a.title)}</span>
                )}
                {a.severity ? (
                  <span className="text-fg-muted">
                    {" "}
                    ({severityLabel(a.severity)})
                  </span>
                ) : null}
              </li>
            ))}
          </ul>
          {r.advisories.length < r.advisory_count ? (
            <p className="text-small text-fg-muted">
              {t.advisoryTruncated(r.advisories.length, r.advisory_count)}
            </p>
          ) : null}
        </DescriptionListItem>
      ) : null}
      {lookup.enabled && r.decision ? (
        <>
          <DescriptionListItem term={t.detailReasons} className="col-span-full">
            {lookup.loading
              ? t.detailVerdictLoading
              : lookup.error
                ? t.detailVerdictError
                : verdict
                  ? verdict.reasons && verdict.reasons.length > 0
                    ? verdict.reasons.join("; ")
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
              ? verdict.matched_advisory_ids.join(", ")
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
  );
}
