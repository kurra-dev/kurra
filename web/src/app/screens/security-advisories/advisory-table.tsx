import { useId, useState } from "react";

import { SeverityPill } from "@/components/severity-pill";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { Link } from "@/components/link";

import type { RowAdvisory } from "../../lib/types-advisories";
import { useAdvisoriesMessages } from "./advisories.messages";
import { advisoryIds, fixedIn, formatRange } from "./advisory-fields";
import { AdvisoryDetail } from "./cvss-breakdown";

const isHttp = (url: string | undefined): url is string =>
  !!url && /^https?:\/\//i.test(url);

function Ids({ advisory }: { advisory: RowAdvisory }) {
  const ids = advisoryIds(advisory);
  return (
    <span className="flex min-w-0 flex-col gap-0.5">
      {ids.map(({ id, href }, i) =>
        href ? (
          <Link
            key={id}
            href={href}
            external
            mono
            className={i === 0 ? undefined : "text-small"}
          >
            {id}
          </Link>
        ) : (
          <span
            key={id}
            className={
              i === 0 ? "font-mono" : "font-mono text-small text-fg-muted"
            }
          >
            {id}
          </span>
        ),
      )}
    </span>
  );
}

function Row({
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
  const affected = formatRange(a.vulnerable_versions, t.advRangeOr);
  const fixed = fixedIn(a, t.advRangeOr);
  return (
    <>
      <tr
        data-slot="advisory-row"
        data-open={open ? "true" : undefined}
        className="min-h-[52px] border-b border-border-default align-middle"
      >
        <td className="w-10 py-2 pe-1 ps-0">
          <IconButton
            variant="ghost"
            aria-label={open ? t.advToggleHide(label) : t.advToggleShow(label)}
            aria-expanded={open}
            aria-controls={panelId}
            onClick={onToggle}
          >
            <Icon name={open ? "chevron-down" : "chevron-right"} size={16} />
          </IconButton>
        </td>
        <th scope="row" className="py-2 pe-3 text-start font-normal">
          <Ids advisory={a} />
        </th>
        <td className="min-w-0 py-2 pe-3">
          {isHttp(a.url) ? (
            <Link href={a.url} external>
              {a.title || t.advNoTitle}
            </Link>
          ) : (
            <span>{a.title || t.advNoTitle}</span>
          )}
        </td>
        <td className="py-2 pe-3 whitespace-nowrap">
          {a.severity ? (
            <SeverityPill severity={a.severity} />
          ) : (
            <span className="text-fg-muted">{t.noSeverity}</span>
          )}
        </td>
        <td className="hidden py-2 pe-3 font-mono text-small @2xl/adv:table-cell">
          {a.packages && a.packages.length > 0 ? (
            <ul
              data-slot="advisory-packages"
              className="m-0 flex list-none flex-col gap-1 p-0"
            >
              {a.packages.map((p) => (
                <li key={p.purl} className="flex flex-col gap-0.5">
                  <span title={p.purl}>
                    {p.name} {p.version}
                  </span>
                  {p.fixed_in ? (
                    <span className="text-fg-muted">
                      {t.advFixedIn(p.fixed_in)}
                    </span>
                  ) : (
                    <span className="text-fg-muted">{t.advNoFix}</span>
                  )}
                </li>
              ))}
            </ul>
          ) : affected ? (
            <span className="flex flex-col gap-0.5">
              <span>{affected}</span>
              {fixed ? (
                <span className="text-fg-muted">{t.advFixedIn(fixed)}</span>
              ) : null}
            </span>
          ) : (
            <span className="text-fg-muted">{t.advNoRange}</span>
          )}
        </td>
      </tr>
      {open ? (
        <tr
          data-slot="advisory-panel"
          className="border-b border-border-default"
        >
          <td />
          <td colSpan={4} id={panelId}>
            <AdvisoryDetail advisory={a} />
          </td>
        </tr>
      ) : null}
    </>
  );
}

/**
 * The advisories of one cached version: one row each (ID with its aliases, name, severity, affected versions), and a
 * toggle that opens that advisory's CVSS breakdown under it. A plain semantic table, not the Table component: the
 * Table spec forbids a table inside a row detail (TBL-16), and the owner asked for this structure, so it is the one
 * deliberate exception (see README). Affected versions sit in the open detail below 42rem.
 */
export function AdvisoryTable({
  advisories,
  total,
  caption,
}: {
  advisories: readonly RowAdvisory[];
  total: number;
  caption: string;
}) {
  const t = useAdvisoriesMessages();
  const base = useId();
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  const toggle = (id: string) =>
    setOpen((prev) => {
      const next = new Set(prev);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  return (
    <div data-slot="advisory-table" className="@container/adv min-w-0">
      <table
        aria-label={t.advisoryTableLabel(caption)}
        className="w-full border-collapse text-body"
      >
        <thead>
          <tr className="border-b border-border-default text-start text-small text-fg-muted">
            <th scope="col" className="w-10 py-1">
              <span className="sr-only">{t.advColToggle}</span>
            </th>
            <th scope="col" className="py-1 pe-3 text-start font-normal">
              {t.advColId}
            </th>
            <th scope="col" className="py-1 pe-3 text-start font-normal">
              {t.advColName}
            </th>
            <th scope="col" className="py-1 pe-3 text-start font-normal">
              {t.advColSeverity}
            </th>
            <th
              scope="col"
              className="hidden py-1 pe-3 text-start font-normal @2xl/adv:table-cell"
            >
              {t.advColAffected}
            </th>
          </tr>
        </thead>
        <tbody>
          {advisories.map((a, i) => (
            <Row
              key={a.id}
              advisory={a}
              open={open.has(a.id)}
              onToggle={() => toggle(a.id)}
              panelId={`${base}-${i}`}
            />
          ))}
        </tbody>
      </table>
      {advisories.length < total ? (
        <p className="m-0 mt-2 text-small text-fg-muted">
          {t.advisoryTruncated(advisories.length)}
        </p>
      ) : null}
    </div>
  );
}
