import { Button } from "@/components/button";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { EpssMeter } from "@/components/epss-meter";
import { LikelihoodImpact } from "@/components/likelihood-impact";
import { Link } from "@/components/link";
import { SeverityPill } from "@/components/severity-pill";
import { useEpssMessages } from "@/lib/epss.messages";
import { formatNumber } from "@/lib/i18n";
import { useKevMessages } from "@/lib/kev.messages";

import { KevDetail } from "../../lib/kev-detail";
import type { AdvisoryVerdict } from "../../lib/types-package-detail";
import { Timestamp } from "../../lib/timestamp";
import { ecosystemLabel } from "../package-browser/ecosystem-map";
import { useAdvisoriesMessages } from "./advisories.messages";
import { DecisionCell } from "./decision-pill";
import {
  coordinate,
  fullCoordinate,
  isImage,
  packageHref,
  type AdvisoryRow,
} from "./rows";

export interface VerdictLookup {
  /** The enterprise verdict list applies (entitled). */
  enabled: boolean;
  loading: boolean;
  error: boolean;
  verdict: AdvisoryVerdict | undefined;
}

/**
 * The expanded row: every field the list returns, plus (when the tenant is entitled to advisory blocking) the
 * verdict's reasons and matched advisory ids. The advisory count opens the row's advisories in a drawer.
 */
export function RowDetail({
  row,
  lookup,
  onOpen,
  onShowAdvisories,
}: {
  row: AdvisoryRow;
  lookup: VerdictLookup;
  onOpen: (href: string) => void;
  onShowAdvisories: () => void;
}) {
  const t = useAdvisoriesMessages();
  const m = useEpssMessages();
  const km = useKevMessages();
  const r = row.row;
  const epss = r.worst_epss;
  const kev = r.worst_kev;
  const tier = epss ? m.tierCopy(epss.tier) : undefined;
  const href = packageHref(r);
  const { verdict } = lookup;
  const image = isImage(r);
  return (
    <div className="flex min-w-0 flex-col gap-3">
      {image && r.stale ? (
        <p className="m-0 text-small text-fg-muted">{t.detailStale}</p>
      ) : null}
      <DescriptionList variant="grid" density="compact">
        <DescriptionListItem
          term={image ? t.detailImage : t.detailPackage}
          mono
          copy={{ value: fullCoordinate(r), label: t.copyCoordinates }}
        >
          {r.name}
        </DescriptionListItem>
        <DescriptionListItem
          term={image ? t.detailDigest : t.detailVersion}
          mono
        >
          {r.version}
        </DescriptionListItem>
        {image ? (
          <>
            <DescriptionListItem term={t.detailPackagesAffected}>
              {formatNumber(r.package_count ?? 0)}
            </DescriptionListItem>
            <DescriptionListItem term={t.detailFixable}>
              {formatNumber(r.fixable_count ?? 0)}
            </DescriptionListItem>
          </>
        ) : null}
        <DescriptionListItem term={t.detailEcosystem}>
          {ecosystemLabel(r.ecosystem)}
        </DescriptionListItem>
        <DescriptionListItem term={t.detailSeverity}>
          <SeverityPill severity={r.worst_severity} />
        </DescriptionListItem>
        <DescriptionListItem term={t.detailCount}>
          {r.advisories && r.advisories.length > 0 ? (
            // Opening it from here must not count as a press outside an open drawer.
            <Button
              variant="secondary"
              data-drawer-keep-open=""
              onClick={onShowAdvisories}
            >
              {t.showAdvisories(r.advisory_count)}
            </Button>
          ) : (
            formatNumber(r.advisory_count)
          )}
        </DescriptionListItem>
        <DescriptionListItem term={t.detailChecked}>
          <Timestamp iso={r.checked_at} />
        </DescriptionListItem>
        <DescriptionListItem term={t.detailDecision}>
          <DecisionCell decision={r.decision} />
        </DescriptionListItem>
        {lookup.enabled && r.decision && !image ? (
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
        <DescriptionListItem term={t.detailExploit} className="col-span-full">
          <section
            aria-label={t.detailExploit}
            data-slot="exploit-detail"
            className="flex min-w-0 flex-col gap-2"
          >
            {epss ? (
              <>
                <p className="m-0 text-body">{m.narrative(epss)}</p>
                <EpssMeter reading={epss} className="max-w-md" />
                <p className="m-0 text-body text-fg-muted">
                  {tier?.meaning} {tier?.action}
                </p>
              </>
            ) : null}
            <LikelihoodImpact
              severity={r.worst_severity}
              reading={epss}
              kev={!!kev}
            />
          </section>
        </DescriptionListItem>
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
      {kev ? (
        <section
          aria-label={km.badgeLabel}
          data-slot="kev-row-detail"
          className="flex min-w-0 flex-col gap-2"
        >
          <h3 className="m-0 text-small-strong text-fg-default">
            {km.badgeLabel}
          </h3>
          <KevDetail entry={kev} />
          <p className="m-0 text-small text-fg-muted">{km.perAdvisoryHint}</p>
        </section>
      ) : null}
    </div>
  );
}
