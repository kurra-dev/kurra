import { useEffect, useMemo, useState } from "react";

import { Button } from "@/components/button";
import { ExploitLikelihood } from "@/components/exploit-likelihood";
import { Link } from "@/components/link";
import { usePaginationMessages } from "@/components/pagination";
import {
  SEVERITY_RANK,
  SeverityPill,
  severityLevel,
} from "@/components/severity-pill";
import { Table, type TableColumn, type TableSort } from "@/components/table";
import { compareProbability } from "@/lib/epss";
import { useEpssMessages } from "@/lib/epss.messages";

import type { AdvisoryDetail } from "../../lib/types-package-detail";
import { ADVISORIES_PER_PAGE, REVEAL_EVENT } from "./advisory-reveal";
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
 * shown, and starts with the most severe first. Each row is findable by `revealAdvisory` (the Trust row's links),
 * which moves to the page that holds it.
 */
export function AdvisoriesTable({
  advisories,
}: {
  advisories: readonly AdvisoryDetail[];
}) {
  const t = usePackageDetailMessages();
  const epss = useEpssMessages();
  const p = usePaginationMessages();
  const [sort, setSort] = useState<TableSort | null>({
    key: "severity",
    direction: "desc",
  });
  const [view, setView] = useState({ page: 0, reveal: "", tick: 0 });

  const sorted = useMemo(() => {
    const rows = advisories.map((advisory) => ({
      id: rowId(advisory.id),
      advisory,
    }));
    if (!sort) return rows;
    const sign = sort.direction === "asc" ? 1 : -1;
    // Array.prototype.sort is stable, so equal rows keep the server's order.
    if (sort.key === "epss") {
      // An unscored advisory has nothing to rank, so it stays last whichever way the scored ones run.
      return rows.sort((x, y) => {
        const [a, b] = [x.advisory.epss, y.advisory.epss];
        if (!a || !b) return Number(!a) - Number(!b);
        return sign * compareProbability(a, b);
      });
    }
    return rows.sort(
      (x, y) =>
        sign *
        compare(sort.key as Exclude<SortKey, "epss">, x.advisory, y.advisory),
    );
  }, [advisories, sort]);

  const pages = Math.max(1, Math.ceil(sorted.length / ADVISORIES_PER_PAGE));
  const page = Math.min(view.page, pages - 1);
  const from = page * ADVISORIES_PER_PAGE;
  const shown = sorted.slice(from, from + ADVISORIES_PER_PAGE);

  useEffect(() => {
    const on = (e: Event) => {
      const id = rowId((e as CustomEvent<string>).detail);
      const at = sorted.findIndex((r) => r.id === id);
      if (at < 0) return;
      setView((v) => ({
        page: Math.floor(at / ADVISORIES_PER_PAGE),
        reveal: id,
        tick: v.tick + 1,
      }));
    };
    window.addEventListener(REVEAL_EVENT, on);
    return () => window.removeEventListener(REVEAL_EVENT, on);
  }, [sorted]);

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
      header: epss.columnHeader,
      priority: 2,
      width: 232,
      sortable: true,
      cell: (r) => <ExploitLikelihood reading={r.advisory.epss} />,
    },
    {
      id: "title",
      header: t.advisoriesColTitle,
      identity: true,
      priority: 1,
      sortable: true,
      cell: (r) => r.advisory.title,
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
