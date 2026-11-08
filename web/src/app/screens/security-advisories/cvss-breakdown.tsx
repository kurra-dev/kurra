import { Fragment } from "react";

import { Link } from "@/components/link";
import { SeverityPill } from "@/components/severity-pill";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";

import {
  cvssRating,
  parseCvss,
  type CvssMetricKey,
  type CvssV3,
} from "../../lib/cvss";
import { Timestamp } from "../../lib/timestamp";
import type { RowAdvisory } from "../../lib/types-advisories";
import { useAdvisoriesMessages } from "./advisories.messages";
import { affectedVersions, cweUrl, fixedVersions } from "./advisory-fields";

/** How far along a metric's scale a value sits (worse for the target is longer): [filled, of]. */
const LEVEL: Record<CvssMetricKey, Record<string, [number, number]>> = {
  AV: { P: [1, 4], L: [2, 4], A: [3, 4], N: [4, 4] },
  AC: { H: [1, 2], L: [2, 2] },
  PR: { H: [1, 3], L: [2, 3], N: [3, 3] },
  UI: { R: [1, 2], N: [2, 2] },
  S: { U: [1, 2], C: [2, 2] },
  C: { N: [0, 2], L: [1, 2], H: [2, 2] },
  I: { N: [0, 2], L: [1, 2], H: [2, 2] },
  A: { N: [0, 2], L: [1, 2], H: [2, 2] },
};

/** Segments drawn beside the value word; the word carries the meaning, so the bar is decoration (aria-hidden). */
function Pips({ filled, of }: { filled: number; of: number }) {
  return (
    <span
      aria-hidden="true"
      data-slot="cvss-pips"
      className="inline-flex shrink-0 gap-0.5"
    >
      {Array.from({ length: of }, (_, i) => (
        <span
          key={i}
          className={
            i < filled
              ? "h-1.5 w-3 rounded-[1px] bg-fg-default"
              : "h-1.5 w-3 rounded-[1px] border border-border-strong"
          }
        />
      ))}
    </span>
  );
}

function Metrics({ parsed }: { parsed: CvssV3 }) {
  const t = useAdvisoriesMessages();
  return (
    <dl
      aria-label={t.cvssMetrics}
      data-slot="cvss-metrics"
      className="m-0 grid grid-cols-1 gap-x-6 gap-y-1 @md/adv:grid-cols-2"
    >
      {parsed.metrics.map((m) => {
        const [filled, of] = LEVEL[m.key][m.code] ?? [0, 1];
        return (
          <div
            key={m.key}
            className="flex min-w-0 items-center justify-between gap-3 border-b border-border-default py-1"
          >
            <dt className="text-small text-fg-muted">
              {t.cvssMetricLabel(m.key)}
            </dt>
            <dd className="m-0 flex items-center gap-2 text-body">
              <span>{t.cvssMetricValue(m.key, m.code) ?? m.value}</span>
              <Pips filled={filled} of={of} />
            </dd>
          </div>
        );
      })}
    </dl>
  );
}

/**
 * The detail of one advisory: the CVSS score with its rating and the eight v3 metrics in words (inspired by GitHub's
 * advisory page), the vector with a copy control, then the facts the source gave (affected and fixed versions,
 * weaknesses, dates). Everything is optional: with no vector only the severity shows; a v2 or v4 vector shows as given
 * without a breakdown.
 */
export function AdvisoryDetail({ advisory: a }: { advisory: RowAdvisory }) {
  const t = useAdvisoriesMessages();
  const vector = a.cvss?.vector;
  const parsed = parseCvss(vector);
  const v3 = parsed?.kind === "v3" ? parsed : undefined;
  const score = a.cvss?.score ?? v3?.score;
  const fromSource = a.cvss?.score !== undefined;
  const affected = affectedVersions(a, t.advRangeOr);
  const fixed = fixedVersions(a, t.advRangeOr);
  return (
    <div
      data-slot="advisory-detail"
      className="@container/adv flex flex-col gap-4 py-3"
    >
      <section aria-label={t.cvssHeading} className="flex flex-col gap-3">
        <h4 className="m-0 text-small-strong text-fg-default">
          {t.cvssHeading}
          {a.cvss?.version ? (
            <span className="ms-2 font-normal text-fg-muted">
              {t.cvssVersion(a.cvss.version)}
            </span>
          ) : null}
        </h4>
        {score !== undefined ? (
          <p className="m-0 flex flex-wrap items-center gap-x-3 gap-y-1">
            <span className="text-fg-muted">{t.cvssScoreLabel}</span>
            <span
              data-slot="cvss-score"
              className="font-mono text-page tabular-nums"
              aria-label={t.cvssScoreOutOf(score.toFixed(1))}
            >
              {score.toFixed(1)}
            </span>
            <SeverityPill
              severity={cvssRating(score)}
              label={t.cvssRating[cvssRating(score)]}
            />
            <span className="text-small text-fg-muted">
              {fromSource ? t.cvssScoreFromSource : t.cvssScoreCalculated}
            </span>
          </p>
        ) : null}
        {v3 ? <Metrics parsed={v3} /> : null}
        {vector && !v3 ? (
          <p className="m-0 text-small text-fg-muted">
            {t.cvssNoBreakdown(
              parsed?.kind === "other" ? parsed.version : a.cvss?.version,
            )}
          </p>
        ) : null}
        {!vector && score === undefined ? (
          <p className="m-0 text-small text-fg-muted">
            {a.severity
              ? t.cvssSeverityOnly(t.severityLabel(a.severity))
              : t.cvssNone}
          </p>
        ) : null}
      </section>
      <DescriptionList variant="grid" density="compact">
        {vector ? (
          <DescriptionListItem
            term={t.cvssVector}
            mono
            className="col-span-full"
            copy={{ value: vector, label: t.copyVector }}
          >
            {vector}
          </DescriptionListItem>
        ) : null}
        <DescriptionListItem term={t.detailAffected} mono>
          {affected}
        </DescriptionListItem>
        <DescriptionListItem term={t.detailFixed} mono>
          {fixed}
        </DescriptionListItem>
        {a.published ? (
          <DescriptionListItem term={t.detailPublished}>
            <Timestamp iso={a.published} format="date" />
          </DescriptionListItem>
        ) : null}
        {a.modified ? (
          <DescriptionListItem term={t.detailModified}>
            <Timestamp iso={a.modified} format="date" />
          </DescriptionListItem>
        ) : null}
        {a.cwes && a.cwes.length > 0 ? (
          <DescriptionListItem term={t.detailCwes} mono>
            {a.cwes.map((id, i) => {
              const href = cweUrl(id);
              return (
                <Fragment key={id}>
                  {i > 0 ? ", " : null}
                  {href ? (
                    <Link href={href} external mono>
                      {id}
                    </Link>
                  ) : (
                    id
                  )}
                </Fragment>
              );
            })}
          </DescriptionListItem>
        ) : null}
      </DescriptionList>
    </div>
  );
}
