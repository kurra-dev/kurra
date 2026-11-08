import { useId, useMemo, useState } from "react";

import { Button } from "@/components/button";
import { ExploitLikelihood } from "@/components/exploit-likelihood";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { Link } from "@/components/link";
import { usePaginationMessages } from "@/components/pagination";
import {
  SegmentedControl,
  type SegmentedTextOption,
} from "@/components/segmented-control";
import {
  SeverityPill,
  severityLevel,
  useSeverityMessages,
  type SeverityLevel,
} from "@/components/severity-pill";

import type { RowAdvisory } from "../../lib/types-advisories";
import { useAdvisoriesMessages } from "./advisories.messages";
import {
  advisoryIds,
  countBySeverity,
  fixedIn,
  formatRange,
} from "./advisory-fields";
import { AdvisoryDetail } from "./cvss-breakdown";

/** Advisories shown at once; the rest are a page away. */
export const ADVISORIES_PER_PAGE = 20;

const isHttp = (url: string | undefined): url is string =>
  !!url && /^https?:\/\//i.test(url);

function Ids({ advisory }: { advisory: RowAdvisory }) {
  const ids = advisoryIds(advisory);
  return (
    <span
      data-slot="advisory-ids"
      className="flex min-w-0 flex-wrap gap-x-3 gap-y-0.5 text-small"
    >
      {ids.map(({ id, href }) =>
        href ? (
          <Link key={id} href={href} external mono>
            {id}
          </Link>
        ) : (
          <span key={id} className="font-mono text-fg-muted">
            {id}
          </span>
        ),
      )}
    </span>
  );
}

/** What the advisory affects: an image's packages each with its fix, or a package's range and fixed version. */
function Affected({ advisory: a }: { advisory: RowAdvisory }) {
  const t = useAdvisoriesMessages();
  if (a.packages && a.packages.length > 0) {
    return (
      <div className="flex min-w-0 flex-col gap-1">
        <span className="text-small text-fg-muted">
          {t.advAffectedPackages}
        </span>
        <ul
          data-slot="advisory-packages"
          className="m-0 flex list-none flex-col gap-1 p-0 font-mono text-small"
        >
          {a.packages.map((p) => (
            <li
              key={p.purl}
              className="flex flex-wrap gap-x-3 gap-y-0.5 wrap-anywhere"
            >
              <span title={p.purl}>
                {p.name} {p.version}
              </span>
              <span className="text-fg-muted">
                {p.fixed_in ? t.advFixedIn(p.fixed_in) : t.advNoFix}
              </span>
            </li>
          ))}
        </ul>
      </div>
    );
  }
  const affected = formatRange(a.vulnerable_versions, t.advRangeOr);
  const fixed = fixedIn(a, t.advRangeOr);
  return (
    <p className="m-0 flex flex-wrap gap-x-3 gap-y-0.5 font-mono text-small">
      <span className="font-sans text-fg-muted">{t.advColAffected}</span>
      <span className="wrap-anywhere">{affected ?? t.advNoRange}</span>
      {fixed ? (
        <span className="text-fg-muted">{t.advFixedIn(fixed)}</span>
      ) : null}
    </p>
  );
}

function Item({
  advisory: a,
  open,
  onToggle,
  panelId,
}: {
  advisory: RowAdvisory;
  open: boolean;
  onToggle: () => void;
  panelId: string;
}) {
  const t = useAdvisoriesMessages();
  const label = advisoryIds(a)[0]!.id;
  const title = a.title || t.advNoTitle;
  return (
    <li
      data-slot="advisory-item"
      data-open={open ? "true" : undefined}
      className="border-b border-border-default py-3 last:border-b-0"
    >
      <div className="flex min-w-0 items-start gap-2">
        <IconButton
          variant="ghost"
          aria-label={open ? t.advToggleHide(label) : t.advToggleShow(label)}
          aria-expanded={open}
          aria-controls={panelId}
          onClick={onToggle}
          className="shrink-0"
        >
          <Icon name={open ? "chevron-down" : "chevron-right"} size={16} />
        </IconButton>
        <div className="flex min-w-0 flex-1 flex-col gap-1.5">
          <div className="flex flex-wrap items-center gap-2">
            {a.severity ? (
              <SeverityPill severity={a.severity} />
            ) : (
              <span className="text-small text-fg-muted">{t.noSeverity}</span>
            )}
            <ExploitLikelihood reading={a.epss} />
          </div>
          <h3 className="m-0 text-body-strong wrap-anywhere">
            {isHttp(a.url) ? (
              <Link href={a.url} external>
                {title}
              </Link>
            ) : (
              title
            )}
          </h3>
          <Ids advisory={a} />
          <Affected advisory={a} />
        </div>
      </div>
      {open ? (
        <div id={panelId} data-slot="advisory-panel" className="ps-10">
          <AdvisoryDetail advisory={a} />
        </div>
      ) : null}
    </li>
  );
}

/**
 * One version's advisories, as listed in the advisories drawer: each with its ids, title, severity, exploit likelihood
 * and what it affects, and a toggle that opens its CVSS breakdown. A severity control with counts narrows the list
 * when it has two levels or more; past ADVISORIES_PER_PAGE the list pages.
 */
export function AdvisoryList({
  advisories,
  total,
  caption,
}: {
  advisories: readonly RowAdvisory[];
  /** How many the version has; more than listed means the server cut the list. */
  total: number;
  caption: string;
}) {
  const t = useAdvisoriesMessages();
  const severity = useSeverityMessages();
  const p = usePaginationMessages();
  const base = useId();
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  const [level, setLevel] = useState<SeverityLevel | undefined>();
  const [page, setPage] = useState(0);
  const levels = useMemo(() => countBySeverity(advisories), [advisories]);
  const shownAll = useMemo(
    () =>
      level
        ? advisories.filter((a) => severityLevel(a.severity) === level)
        : advisories,
    [advisories, level],
  );
  const pages = Math.max(1, Math.ceil(shownAll.length / ADVISORIES_PER_PAGE));
  const current = Math.min(page, pages - 1);
  const from = current * ADVISORIES_PER_PAGE;
  const shown = shownAll.slice(from, from + ADVISORIES_PER_PAGE);

  const toggle = (id: string) =>
    setOpen((prev) => {
      const next = new Set(prev);
      if (!next.delete(id)) next.add(id);
      return next;
    });

  const options = [
    {
      value: "all",
      label: t.advAllSeverities,
      count: advisories.length,
    },
    ...levels.map((l) => ({
      value: l.level,
      label: severity.labels[l.level],
      count: l.count,
    })),
  ] as [SegmentedTextOption, SegmentedTextOption, ...SegmentedTextOption[]];

  return (
    <div data-slot="advisory-list" className="flex min-w-0 flex-col gap-2">
      {levels.length > 1 ? (
        <div className="overflow-x-auto">
          <SegmentedControl
            aria-label={t.advBySeverity}
            options={options}
            value={level ?? "all"}
            onValueChange={(next) => {
              setLevel(next === "all" ? undefined : (next as SeverityLevel));
              setPage(0);
            }}
          />
        </div>
      ) : null}
      <ul
        aria-label={t.advisoryTableLabel(caption)}
        className="m-0 flex list-none flex-col p-0"
      >
        {shown.map((a, i) => (
          <Item
            key={a.id}
            advisory={a}
            open={open.has(a.id)}
            onToggle={() => toggle(a.id)}
            panelId={`${base}-${from + i}`}
          />
        ))}
      </ul>
      {shownAll.length > ADVISORIES_PER_PAGE ? (
        <nav
          aria-label={p.navLabel}
          data-slot="advisories-pagination"
          className="flex flex-wrap items-center justify-between gap-2 border-t border-border-default pt-2"
        >
          <span aria-live="polite" className="text-small text-fg-muted">
            {p.rangeWithTotal(from + 1, from + shown.length, shownAll.length)}
          </span>
          <span className="flex items-center gap-2">
            <Button
              aria-label={p.previousName}
              disabled={current === 0}
              onClick={() => setPage(current - 1)}
            >
              {p.previousLabel}
            </Button>
            <Button
              aria-label={p.nextName}
              disabled={current === pages - 1}
              onClick={() => setPage(current + 1)}
            >
              {p.nextLabel}
            </Button>
          </span>
        </nav>
      ) : null}
      {advisories.length < total ? (
        <p className="m-0 text-small text-fg-muted">
          {t.advisoryTruncated(advisories.length)}
        </p>
      ) : null}
    </div>
  );
}
