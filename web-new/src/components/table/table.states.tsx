import { useEffect, useLayoutEffect, useState, type ReactNode } from "react";

import { BulkBar } from "@/components/bulk-bar";
import { Pagination } from "@/components/pagination";
import { Skeleton } from "@/components/skeleton";
import { StickyScope } from "@/components/sticky-regions";
import { defineStates } from "@/gallery/types";

import {
  ACTIVITY,
  CREDENTIALS,
  MEMBERS,
  PACKAGES,
  REVIEWS,
  TENANTS,
  TOKENS,
  UPSTREAMS,
  USAGE,
  activityColumns,
  credentialColumns,
  memberColumns,
  packageColumns,
  packageLabel,
  packageRows,
  PackageFacts,
  tenantColumns,
  tokenColumns,
  upstreamColumns,
  usageColumns,
  type PackageRow,
} from "./table.demo";
import {
  Table,
  TableColumnChooser,
  TableSelectToggle,
  TableSortMenu,
  useTable,
  type TableColumn,
  type TableSort,
} from "./index";

// mask: the specimen draws its empty-state and alert glyphs with a stand-in sprite; production uses lucide.
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

// Skeleton rows appear after 300 ms (G-62); the harness screenshots at ready, so hold ready until they show.
function HoldReady({ ms, children }: { ms: number; children: ReactNode }) {
  useLayoutEffect(() => {
    const w = window as unknown as { __KURRA_READY__?: boolean };
    let stored = w.__KURRA_READY__;
    let released = false;
    Object.defineProperty(w, "__KURRA_READY__", {
      configurable: true,
      get: () => (released ? stored : false),
      set: (v: boolean) => {
        stored = v;
      },
    });
    const t = setTimeout(() => {
      released = true;
    }, ms);
    return () => {
      clearTimeout(t);
      Object.defineProperty(w, "__KURRA_READY__", {
        configurable: true,
        writable: true,
        value: stored,
      });
    };
  }, [ms]);
  return <>{children}</>;
}

const noop = () => undefined;

function Toolbar() {
  return (
    <>
      <span className="flex-1" />
      <TableSortMenu />
      <TableSelectToggle />
      <TableColumnChooser />
    </>
  );
}

function BulkFromTable() {
  const t = useTable();
  return (
    <BulkBar
      selection={{ mode: "rows", count: t.selectedCount }}
      loadedCount={PACKAGES.length}
      actions={[
        { id: "approve", label: "Allow", kind: "reversible", onSelect: noop },
        { id: "block", label: "Block", kind: "reversible", onSelect: noop },
      ]}
      onClear={t.clearSelection}
    />
  );
}

function Packages({
  selected: initial = [],
  rows = PACKAGES,
  virtualize,
  scroll,
  className,
  variant = "ledger",
  scroller,
}: {
  selected?: readonly string[];
  rows?: PackageRow[];
  virtualize?: boolean | "auto";
  scroll?: "page" | "self";
  className?: string;
  variant?: "ledger" | "registry";
  /** A page scroller of fixed height (the harness stage clips, so a real scroller stands in for the app shell). */
  scroller?: boolean;
}) {
  const [selected, setSelected] = useState<readonly string[]>(initial);
  const [sort, setSort] = useState<TableSort | null>({
    key: "fetched",
    direction: "desc",
  });
  const [cursor, setCursor] = useState<string | null>(null);
  return (
    <StickyScope
      className={
        scroller ? "h-[520px] w-full min-w-0 overflow-auto" : "w-full min-w-0"
      }
    >
      <Table<PackageRow>
        variant={variant}
        caption="Packages, 1,204 results"
        className={className}
        columns={packageColumns}
        rows={rows}
        getRowLabel={packageLabel}
        selectionMode="multiple"
        rowShortcuts
        selected={selected}
        onSelectedChange={setSelected}
        sort={sort}
        onSortChange={setSort}
        cursor={cursor}
        onCursorChange={setCursor}
        nextCursor="p2"
        renderDetail={(r) => <PackageFacts row={r} />}
        virtualize={virtualize}
        scroll={scroll}
        toolbar={<Toolbar />}
        bulkBar={<BulkFromTable />}
        footer={<PaginationFooter />}
      />
    </StickyScope>
  );
}

function PaginationFooter() {
  const t = useTable();
  return (
    <Pagination
      aria-label="Packages pages"
      cursor={t.pagination.cursor}
      onCursorChange={t.pagination.onCursorChange}
      previous={
        t.pagination.previousCursor === null && t.pagination.cursor === null
          ? null
          : { cursor: t.pagination.previousCursor }
      }
      next={
        t.pagination.nextCursor ? { cursor: t.pagination.nextCursor } : null
      }
      pageSize={t.pagination.pageSize}
      onPageSizeChange={t.pagination.onPageSizeChange}
      resultsTarget="table-results"
    />
  );
}

// Rows arrive after the first page: the insert flash (P5).
function LiveInsert() {
  const [list, setList] = useState(PACKAGES.slice(0, 2));
  return (
    <StickyScope className="w-full min-w-0">
      <button
        type="button"
        onClick={() => setList([PACKAGES[3] as PackageRow, ...list])}
      >
        Insert row
      </button>
      <Table<PackageRow>
        variant="ledger"
        aria-label="Packages"
        columns={packageColumns}
        rows={list}
        getRowLabel={packageLabel}
      />
    </StickyScope>
  );
}

// Loading, then rows: the layout shift on arrival (P10).
function LoadThenReady() {
  const [ready, setReady] = useState(false);
  useEffect(() => {
    const t = setTimeout(() => setReady(true), 900);
    return () => clearTimeout(t);
  }, []);
  return (
    <StickyScope className="w-full min-w-0">
      <Table<PackageRow>
        variant="ledger"
        aria-label="Packages"
        status={ready ? "ready" : "loading"}
        columns={packageColumns}
        rows={ready ? PACKAGES : []}
        getRowLabel={packageLabel}
        footer={<PaginationFooter />}
      />
    </StickyScope>
  );
}

const wideColumns: TableColumn<PackageRow>[] = [
  {
    id: "name",
    header: "Package",
    priority: 1,
    identity: true,
    cell: (r: PackageRow) => r.name,
  },
  ...["a", "b", "c", "d", "e"].map((id) => ({
    id,
    header: `Fact ${id}`,
    priority: 2 as const,
    width: 220,
    cell: (r: PackageRow) => r.version,
  })),
];

export const states = defineStates([
  {
    id: "loading-skeleton",
    knownSpecDefect: {
      pixels: 5374,
      pixelsByWidth: { 360: 4221, 840: 5374, 1280: 3674 },
      reason:
        "The specimen paints a shimmer gradient over every skeleton bar (.x-data1-sk::after, linear-gradient with --skeleton-shine at opacity .6), against SKL-04 (static fill, no shimmer, G-33) and the skeleton specimen. The real static Skeleton is rendered. The specimen bars are also 10px tall against the 12px Skeleton bar.",
      specSelector: ".x-data1-sk::after",
    },
    label: "loading (skeleton)",
    widths: WIDTHS,
    density: "compact",
    mask: MASK,
    render: () => (
      <HoldReady ms={450}>
        <Table<PackageRow>
          variant="ledger"
          aria-label="Packages"
          status="loading"
          skeletonRows={4}
          columns={packageColumns}
          rows={[]}
          getRowLabel={packageLabel}
          toolbar={
            <Skeleton variant="block" style={{ width: "60%", height: 28 }} />
          }
        />
      </HoldReady>
    ),
  },
  {
    id: "empty-no-data",
    label: "empty, no data",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Table<PackageRow>
        aria-label="Upstreams"
        columns={packageColumns}
        rows={[]}
        getRowLabel={packageLabel}
        empty={{
          variant: "no-data",
          title: "No upstreams yet",
          description: "Add an upstream so kurra has somewhere to pull from.",
          action: { label: "Add upstream", onSelect: noop },
        }}
      />
    ),
  },
  {
    id: "empty-no-match",
    label: "empty, no match",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Table<PackageRow>
        aria-label="Packages"
        columns={packageColumns}
        rows={[]}
        getRowLabel={packageLabel}
        empty={{
          variant: "no-match",
          title: "No packages match these filters",
          activeFilterCount: 2,
          onClearFilters: noop,
        }}
      />
    ),
  },
  {
    id: "error",
    knownSpecDefect: {
      pixels: 1357,
      pixelsByWidth: { 360: 1230, 840: 1357, 1280: 1170 },
      reason:
        "The specimen draws the error row as a hand-made .x-data1-alert (warning triangle, 100% red border, 28px Retry) instead of the merged inline-alert (octagon glyph, 40% red border, 32px action). The real InlineAlert is rendered; the table compacts its padding and gap to 12px and 8px so the text wraps on the same lines and the box height matches.",
      specSelector: ".x-data1-alert",
    },
    label: "error",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Table<PackageRow>
        variant="registry"
        aria-label="Packages"
        density="comfortable"
        status="error"
        error={{
          message: (
            <>
              <strong className="text-body-strong">
                Could not load packages.
              </strong>{" "}
              The request to the registry service timed out. Rows shown before
              the failure are kept.
            </>
          ),
          onRetry: noop,
        }}
        columns={packageColumns}
        rows={[]}
        getRowLabel={packageLabel}
      />
    ),
  },
  // States below have no specimen `.state` cell: gallery and browser cases only.
  {
    id: "live-packages",
    label:
      "Live table, follows the stage width (2 rows selected, bulk bar replaces the header)",
    visual: false,
    widths: WIDTHS,
    density: "compact",
    render: () => (
      <Packages selected={["requests@2.32.3", "log4j-core@2.14.1"]} />
    ),
  },
  {
    id: "packages-rest",
    label: "packages ledger, nothing selected",
    visual: false,
    widths: WIDTHS,
    density: "compact",
    render: () => <Packages />,
  },
  {
    id: "packages-1204",
    label: "packages, 1,204 rows virtualized",
    visual: false,
    density: "compact",
    render: () => <Packages rows={packageRows(1204)} scroller />,
  },
  {
    id: "packages-self",
    label: "packages, scroll self",
    visual: false,
    density: "compact",
    render: () => (
      <Packages
        rows={packageRows(60)}
        scroll="self"
        virtualize={false}
        className="h-96"
      />
    ),
  },
  {
    id: "upstreams",
    label: "Upstreams (registry)",
    visual: false,
    widths: WIDTHS,
    render: () => (
      <StickyScope className="w-full min-w-0">
        <Table
          aria-label="Upstreams"
          columns={upstreamColumns}
          rows={UPSTREAMS}
          getRowLabel={(r) => r.name}
        />
      </StickyScope>
    ),
  },
  {
    id: "credentials",
    label: "Credentials (registry)",
    visual: false,
    widths: WIDTHS,
    render: () => (
      <StickyScope className="w-full min-w-0">
        <Table
          aria-label="Credentials"
          columns={credentialColumns}
          rows={CREDENTIALS}
          getRowLabel={(r) => r.name}
        />
      </StickyScope>
    ),
  },
  {
    id: "members",
    label: "Members (registry)",
    visual: false,
    widths: WIDTHS,
    render: () => (
      <StickyScope className="w-full min-w-0">
        <Table
          aria-label="Members"
          columns={memberColumns}
          rows={MEMBERS}
          getRowLabel={(r) => r.name}
          selectionMode="multiple"
        />
      </StickyScope>
    ),
  },
  {
    id: "tokens",
    label: "Tokens (registry)",
    visual: false,
    widths: WIDTHS,
    render: () => (
      <StickyScope className="w-full min-w-0">
        <Table
          aria-label="Tokens"
          columns={tokenColumns}
          rows={TOKENS}
          getRowLabel={(r) => r.name}
        />
      </StickyScope>
    ),
  },
  {
    id: "tenants",
    label: "Tenants with inline edit",
    visual: false,
    widths: WIDTHS,
    render: () => (
      <StickyScope className="w-full min-w-0">
        <Table
          aria-label="Tenants"
          columns={tenantColumns()}
          rows={TENANTS}
          getRowLabel={(r) => r.name}
        />
      </StickyScope>
    ),
  },
  {
    id: "governance",
    label: "Governance review (ledger, row shortcuts)",
    visual: false,
    widths: WIDTHS,
    density: "compact",
    render: () => (
      <StickyScope className="w-full min-w-0">
        <Table<PackageRow>
          variant="ledger"
          aria-label="Quarantined packages"
          columns={packageColumns}
          rows={REVIEWS}
          getRowLabel={packageLabel}
          selectionMode="multiple"
          rowShortcuts
          renderDetail={(r) => <PackageFacts row={r} />}
        />
      </StickyScope>
    ),
  },
  {
    id: "activity",
    label: "Activity (ledger)",
    visual: false,
    widths: WIDTHS,
    density: "compact",
    render: () => (
      <StickyScope className="w-full min-w-0">
        <Table
          variant="ledger"
          aria-label="Activity"
          columns={activityColumns}
          rows={ACTIVITY}
          getRowLabel={(r) => r.action}
        />
      </StickyScope>
    ),
  },
  {
    id: "usage-sparkline",
    label: "Usage with sparklines (comfortable)",
    visual: false,
    render: () => (
      <StickyScope className="w-full min-w-0">
        <Table
          aria-label="Usage"
          columns={usageColumns}
          rows={USAGE}
          getRowLabel={(r) => r.upstream}
        />
      </StickyScope>
    ),
  },
  {
    id: "live-insert",
    label: "live insert flash",
    visual: false,
    density: "compact",
    render: () => <LiveInsert />,
  },
  {
    id: "load-then-ready",
    label: "loading, then rows",
    visual: false,
    density: "compact",
    render: () => <LoadThenReady />,
  },
  {
    id: "overflowing",
    label: "last resort horizontal scroll",
    visual: false,
    render: () => (
      <StickyScope className="w-full min-w-0">
        <Table<PackageRow>
          aria-label="Wide table"
          columns={wideColumns}
          rows={PACKAGES}
          getRowLabel={packageLabel}
          selectionMode="multiple"
        />
      </StickyScope>
    ),
  },
  {
    id: "refreshing",
    label: "refreshing",
    visual: false,
    render: () => (
      <StickyScope className="w-full min-w-0">
        <Table
          aria-label="Members"
          refreshing
          columns={memberColumns}
          rows={MEMBERS}
          getRowLabel={(r) => r.name}
        />
      </StickyScope>
    ),
  },
]);
