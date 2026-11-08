import { useEffect, useMemo, useState } from "react";

import { Button } from "@/components/button";
import { ExploitLikelihood } from "@/components/exploit-likelihood";
import { KevBadge } from "@/components/kev-badge";
import { Link } from "@/components/link";
import { usePaginationMessages } from "@/components/pagination";
import {
  SEVERITY_RANK,
  SeverityPill,
  severityLevel,
  type SeverityLevel,
} from "@/components/severity-pill";
import { Table, type TableColumn, type TableSort } from "@/components/table";
import { hasRansomware, kevScore } from "@/lib/kev";
import { useKevMessages } from "@/lib/kev.messages";

import type { AdvisoryDetail } from "../../lib/types-package-detail";
import { ADVISORIES_PER_PAGE, REVEAL_EVENT } from "./advisory-reveal";
import { affectsLayer } from "./advisory-summary";
import { FLUSH_TABLE } from "./flush-table";
import { isSafeHttpUrl } from "./format";
import { usePackageDetailMessages } from "./package-detail.messages";

type SortKey = "severity" | "epss" | "title" | "id";

interface Row {
  id: string;
  advisory: AdvisoryDetail;
}

const rowId = (advisoryId: string) => `advisory-${advisoryId}`;

function compare(
  key: Exclude<SortKey, "epss">,
  a: AdvisoryDetail,
  b: AdvisoryDetail,
): number {
  if (key === "severity") {
    return (
      SEVERITY_RANK[severityLevel(a.severity)] -
      SEVERITY_RANK[severityLevel(b.severity)]
    );
  }
  return a[key].localeCompare(b[key], undefined, {
    numeric: true,
    sensitivity: "base",
  });
}

/**
 * The advisories of a version as a sortable table, five rows to a page. Sorting is on the whole list, not the page
 * shown, and starts with the most severe first. `level` shows only that severity, and `layer` only the advisories
 * affecting a package in the image layer with that digest. Each row is findable by `revealAdvisory` (the Trust row's
 * links), which moves to the page that holds it, clearing `level` and `layer` when they hide the row.
 */
export function AdvisoriesTable({
  advisories,
  level,
  layer,
  onClearLevel,
  onClearLayer,
}: {
  advisories: readonly AdvisoryDetail[];
  level?: SeverityLevel;
  layer?: string;
  onClearLevel?: () => void;
  onClearLayer?: () => void;
}) {
  const t = usePackageDetailMessages();
  const kev = useKevMessages();
  const p = usePaginationMessages();
  const [sort, setSort] = useState<TableSort | null>({
    key: "severity",
    direction: "desc",
  });
  const [view, setView] = useState({ page: 0, reveal: "", tick: 0 });

  const all = useMemo(() => {
    const rows = advisories.map((advisory) => ({
      id: rowId(advisory.id),
      advisory,
    }));
    if (!sort) return rows;
    const sign = sort.direction === "asc" ? 1 : -1;
    // Array.prototype.sort is stable, so equal rows keep the server's order.
    if (sort.key === "epss") {
      // One score ranks the exploit signals: any known-exploited entry above every likelihood tier, a
      // ransomware-linked one above a plain one, then by probability. An advisory with neither signal has nothing
      // to rank, so it stays last whichever way the others run.
      const score = (a: AdvisoryDetail) =>
        kevScore(
          a.kev?.length ? { ransomware: hasRansomware(a.kev) } : undefined,
          a.epss,
        );
      return rows.sort((x, y) => {
        const [a, b] = [score(x.advisory), score(y.advisory)];
        if (a === null || b === null)
          return Number(a === null) - Number(b === null);
        return sign * (a - b);
      });
    }
    return rows.sort(
      (x, y) =>
        sign *
        compare(sort.key as Exclude<SortKey, "epss">, x.advisory, y.advisory),
    );
  }, [advisories, sort]);
  const sorted = useMemo(
    () =>
      all.filter(
        (r) =>
          (!level || severityLevel(r.advisory.severity) === level) &&
          (!layer || affectsLayer(r.advisory, layer)),
      ),
    [all, level, layer],
  );

  const pages = Math.max(1, Math.ceil(sorted.length / ADVISORIES_PER_PAGE));
  const page = Math.min(view.page, pages - 1);
  const from = page * ADVISORIES_PER_PAGE;
  const shown = sorted.slice(from, from + ADVISORIES_PER_PAGE);

  useEffect(() => {
    const on = (e: Event) => {
      const id = rowId((e as CustomEvent<string>).detail);
      let at = sorted.findIndex((r) => r.id === id);
      if (at < 0) {
        at = all.findIndex((r) => r.id === id);
        if (at < 0) return;
        onClearLevel?.();
        onClearLayer?.();
      }
      setView((v) => ({
        page: Math.floor(at / ADVISORIES_PER_PAGE),
        reveal: id,
        tick: v.tick + 1,
      }));
    };
    window.addEventListener(REVEAL_EVENT, on);
    return () => window.removeEventListener(REVEAL_EVENT, on);
  }, [all, sorted, onClearLevel, onClearLayer]);

  // A new level or layer starts on its first page.
  const [shownFilter, setShownFilter] = useState({ level, layer });
  if (shownFilter.level !== level || shownFilter.layer !== layer) {
    setShownFilter({ level, layer });
    if (!view.reveal) setView((v) => ({ ...v, page: 0 }));
  }

  // After the revealed advisory's page has rendered.
  useEffect(() => {
    if (!view.reveal) return;
    document
      .querySelector(`[data-row-id="${CSS.escape(view.reveal)}"]`)
      ?.scrollIntoView({ block: "start" });
  }, [view.tick, view.reveal]);

  const columns: readonly TableColumn<Row>[] = [
    {
      id: "severity",
      header: t.advisoriesColSeverity,
      priority: 1,
      width: 104,
      sortable: true,
      cell: (r) => <SeverityPill severity={r.advisory.severity} />,
    },
    {
      id: "epss",
      header: kev.columnHeader,
      priority: 2,
      // Fixed at the badge (about 167px) plus the cell's padding, so the leftover width goes to the advisory's title; a
      // likelihood pill beside the badge wraps below it.
      width: 184,
      sortable: true,
      cell: (r) => (
        <div className="flex flex-wrap items-center gap-1">
          <KevBadge entries={r.advisory.kev} />
          <ExploitLikelihood reading={r.advisory.epss} />
        </div>
      ),
    },
    {
      id: "title",
      header: t.advisoriesColTitle,
      identity: true,
      priority: 1,
      sortable: true,
      cell: (r) => {
        const { component, confidence, packages } = r.advisory;
        const notes = [
          component ? t.advisoryComponent(component) : "",
          packages && packages.length > 0
            ? t.advisoryAffects(
                // A package in more than one layer (one per platform of an index) is named once.
                [
                  ...new Set(
                    packages.map((p) =>
                      p.fixed_in
                        ? t.advisoryImagePackageFixed(
                            p.name,
                            p.version,
                            p.fixed_in,
                          )
                        : t.advisoryImagePackage(p.name, p.version),
                    ),
                  ),
                ].join("; "),
              )
            : "",
          confidence === "low" || confidence === "medium"
            ? t.advisoryConfidence(confidence)
            : "",
        ].filter(Boolean);
        if (notes.length === 0) return r.advisory.title;
        return (
          <span className="flex flex-col gap-0.5">
            <span>{r.advisory.title}</span>
            <span className="text-small text-fg-muted">
              {notes.join(" · ")}
            </span>
          </span>
        );
      },
    },
    {
      id: "id",
      header: t.advisoriesColId,
      priority: 2,
      width: 208,
      sortable: true,
      mono: true,
      // The ID is the link to the full advisory on its source site.
      cell: (r) =>
        r.advisory.url && isSafeHttpUrl(r.advisory.url) ? (
          <Link
            href={r.advisory.url}
            external
            aria-label={t.viewAdvisoryName(r.advisory.title)}
          >
            {r.advisory.id}
          </Link>
        ) : (
          r.advisory.id
        ),
    },
  ];

  const go = (next: number) =>
    setView((v) => ({ ...v, page: next, reveal: "" }));
  const footer =
    sorted.length > ADVISORIES_PER_PAGE ? (
      <nav
        aria-label={p.navLabel}
        data-slot="advisories-pagination"
        className="flex flex-wrap items-center justify-between gap-2 px-4 py-2"
      >
        <span aria-live="polite" className="text-small text-fg-muted">
          {p.rangeWithTotal(from + 1, from + shown.length, sorted.length)}
        </span>
        <span className="flex items-center gap-2">
          <Button
            aria-label={p.previousName}
            disabled={page === 0}
            onClick={() => go(page - 1)}
          >
            {p.previousLabel}
          </Button>
          <Button
            aria-label={p.nextName}
            disabled={page === pages - 1}
            onClick={() => go(page + 1)}
          >
            {p.nextLabel}
          </Button>
        </span>
      </nav>
    ) : undefined;

  return (
    <Table<Row>
      stickyHeader={false}
      className={FLUSH_TABLE}
      aria-label={t.advisoriesTable}
      columns={columns}
      rows={shown}
      getRowLabel={(r) => r.advisory.title}
      sort={sort}
      onSortChange={(next) => {
        setSort(next);
        setView({ page: 0, reveal: "", tick: 0 });
      }}
      footer={footer}
    />
  );
}
