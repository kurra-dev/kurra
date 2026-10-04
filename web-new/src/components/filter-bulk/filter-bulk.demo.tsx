import { useMemo, useRef, useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { Pagination } from "@/components/pagination";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { KbdProvider, type KbdRegistrySource } from "@/components/kbd";
import { StickyScope } from "@/components/sticky-regions";
import {
  Table,
  TableSelectToggle,
  TableSortMenu,
  type TableColumn,
} from "@/components/table";
import { useContainerWidth } from "@/hooks";
import {
  ToolbarFilter,
  ToolbarSearch,
  ToolbarSort,
} from "@/components/toolbar";
import { VerdictPill } from "@/components/verdict-pill";

export type Verdict = "allowed" | "quarantined" | "blocked";

import {
  FilterBulk,
  FilterBulkBar,
  FilterBulkTable,
  FilterBulkToolbar,
} from "./index";
import type {
  BulkResult,
  BulkSelection,
  FilterBulkAction,
  FilterBulkProps,
  FilterBulkTableProps,
} from "./index";

export type Version = {
  id: string;
  name: string;
  version: string;
  verdict: Verdict;
  upstream: string;
  updated: string;
};

const NAMES: readonly [string, string, string, string][] = [
  ["lodash-es", "4.17.22", "npmjs", "2h ago"],
  ["left-pad-ng", "2.3.0", "npmjs", "3h ago"],
  ["ms-utils", "1.0.4", "npmjs", "5h ago"],
  ["@acme/ui", "8.1.0", "acme-private", "1d ago"],
  ["tslib", "2.8.1", "npmjs", "1d ago"],
  ["zod", "3.24.1", "npmjs", "1d ago"],
  ["chalk", "5.4.1", "npmjs", "2d ago"],
  ["undici", "6.21.0", "npmjs", "2d ago"],
  ["semver", "7.6.3", "npmjs", "3d ago"],
  ["ws", "8.18.0", "npmjs", "3d ago"],
];

export const VERSIONS: readonly Version[] = NAMES.map(
  ([name, version, upstream, updated]) => ({
    id: `${name}@${version}`,
    name,
    version,
    verdict: "quarantined",
    upstream,
    updated,
  }),
);

export const makeVersions = (count: number): readonly Version[] =>
  Array.from({ length: count }, (_, i) => ({
    id: `pkg-${i + 1}@1.0.${i}`,
    name: `pkg-${i + 1}`,
    version: `1.0.${i}`,
    verdict: "quarantined" as const,
    upstream: "npmjs",
    updated: `${i + 1}h ago`,
  }));

export const TOTAL = 1284;
export const PAGE_SIZE = 5;

export const noun = { one: "version", other: "versions" } as const;

export const ACTIONS: readonly FilterBulkAction[] = [
  {
    id: "approve",
    label: "Allow",
    doneLabel: "Allowed",
    alreadyLabel: "Allowed",
    variant: "secondary",
    pinned: true,
    effect: "Versions become Allowed and clients can install them.",
  },
  {
    id: "quarantine",
    label: "Quarantine",
    doneLabel: "Quarantined",
    alreadyLabel: "Quarantined",
    variant: "secondary",
    effect: "Clients can’t install these versions until a person allows them.",
  },
  {
    id: "block",
    label: "Block",
    doneLabel: "Blocked",
    alreadyLabel: "Blocked",
    variant: "danger",
    pinned: true,
    effect: "Clients receive errors for these versions.",
  },
];

const TARGET: Record<string, Verdict> = {
  approve: "allowed",
  quarantine: "quarantined",
  block: "blocked",
};
const LABEL: Record<Verdict, string> = {
  allowed: "Allowed",
  quarantined: "Quarantined",
  blocked: "Blocked",
};

const columns: TableColumn<Version>[] = [
  {
    id: "name",
    header: "Package",
    priority: 1,
    identity: true,
    cell: (r) => <span className="truncate text-mono">{r.name}</span>,
  },
  {
    id: "version",
    header: "Version",
    priority: 1,
    width: 96,
    mono: true,
    cell: (r) => r.version,
  },
  {
    id: "verdict",
    header: "Decision",
    priority: 1,
    width: 140,
    cell: (r) =>
      r.verdict === "allowed" ? (
        <VerdictPill verdict="allowed" />
      ) : r.verdict === "blocked" ? (
        <VerdictPill verdict="blocked" reason={null} />
      ) : (
        <VerdictPill verdict="quarantined" reason={null} />
      ),
  },
  {
    id: "upstream",
    header: "Upstream",
    priority: 2,
    width: 120,
    cell: (r) => r.upstream,
  },
  {
    id: "updated",
    header: "Updated",
    priority: 2,
    width: 96,
    cell: (r) => r.updated,
  },
];

type Choice = { value: string; label: string };
const ECOSYSTEMS: readonly Choice[] = [
  { value: "all", label: "any" },
  { value: "npm", label: "npm" },
  { value: "pypi", label: "PyPI" },
];
const VERDICTS: readonly Choice[] = [
  { value: "all", label: "any" },
  { value: "quarantined", label: "Quarantined" },
  { value: "blocked", label: "Blocked" },
];
const UPSTREAMS: readonly Choice[] = [
  { value: "all", label: "any" },
  { value: "npmjs", label: "npmjs" },
];
const SORTS: readonly Choice[] = [
  { value: "newest", label: "Newest" },
  { value: "name", label: "Name" },
];

function ChoiceMenu({
  name,
  choices,
  value,
  onValueChange,
}: {
  name: string;
  choices: readonly Choice[];
  value: string;
  onValueChange: (value: string) => void;
}) {
  const text = choices.find((c) => c.value === value)?.label ?? "any";
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button trailing="chevron" className="min-w-0 max-w-full">
          <span className="min-w-0 truncate">{`${name}: ${text}`}</span>
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start">
        <DropdownMenuRadioGroup
          value={value}
          onValueChange={(v) => v && onValueChange(v)}
        >
          {choices.map((c) => (
            <DropdownMenuRadioItem key={c.value} value={c.value}>
              {c.label}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function ChoiceSelect({
  name,
  choices,
  value,
  onValueChange,
}: {
  name: string;
  choices: readonly Choice[];
  value: string;
  onValueChange: (value: string) => void;
}) {
  return (
    <Select value={value} onValueChange={(v) => v && onValueChange(v)}>
      <SelectTrigger aria-label={name} />
      <SelectContent>
        {choices.map((c) => (
          <SelectItem key={c.value} value={c.value}>
            {c.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

/** The caller's Table: under 720 the select column hides until the Select toggle turns selecting on. */
function VersionsTable({
  t,
  rows,
  footer,
}: {
  t: FilterBulkTableProps;
  rows: readonly Version[];
  footer: ReactNode;
}) {
  const { ref, width } = useContainerWidth("x-table");
  const narrow = width !== null && width < 720;
  return (
    <div ref={ref} className="min-w-0">
      <Table<Version>
        {...t}
        {...(t.status === "error"
          ? {
              status: "error" as const,
              error: { message: "Couldn't load versions" },
            }
          : { status: t.status })}
        variant="ledger"
        caption="Package versions"
        columns={columns}
        rows={rows}
        getRowLabel={(r) => `${r.name} ${r.version}`}
        toolbar={
          narrow ? (
            <>
              <span className="flex-1" />
              <TableSortMenu />
              <TableSelectToggle />
            </>
          ) : undefined
        }
        footer={footer}
      />
    </div>
  );
}

const SLASH = { form: "key", key: { char: "/" } } as const;
const registry: KbdRegistrySource = {
  resolve: (id) => (id === "focus-search" ? SLASH : null),
  subscribe: () => () => {},
};

const pause = (ms: number) =>
  new Promise<void>((resolve) => setTimeout(resolve, ms));

export type SceneProps = {
  defaultSelection?: BulkSelection;
  total?: number;
  delayMs?: number;
  unavailable?: FilterBulkProps["unavailable"];
  status?: "ready" | "loading" | "error";
  /** Replaces the demo's write (for failure and skip cases). */
  perform?: FilterBulkProps["perform"];
  onSelectionChange?: (selection: BulkSelection) => void;
  actions?: readonly FilterBulkAction[];
  initialVerdict?: Verdict;
  /** Hold the scene at this width inside a sticky scope of fixed height (the harness stage clips). */
  scroller?: boolean;
  filtered?: boolean;
  /** Rows on the one page (default: the 10 named versions, 5 per page). */
  many?: number;
};

/** The recipe wired to local state, as a URL-bound Registry Packages page would wire it. */
export function Scene({
  defaultSelection,
  total = TOTAL,
  delayMs = 0,
  unavailable,
  status = "ready",
  perform,
  onSelectionChange,
  actions = ACTIONS,
  initialVerdict = "quarantined",
  scroller,
  filtered = true,
  many,
}: SceneProps) {
  const all = useMemo(() => (many ? makeVersions(many) : VERSIONS), [many]);
  const size = many ?? PAGE_SIZE;
  const [verdicts, setVerdicts] = useState<Record<string, Verdict>>({});
  const [query, setQuery] = useState("");
  const [ecosystem, setEcosystem] = useState(filtered ? "npm" : "all");
  const [verdict, setVerdict] = useState(filtered ? "quarantined" : "all");
  const [upstream, setUpstream] = useState("all");
  const [sort, setSort] = useState("newest");
  const [page, setPage] = useState(0);
  const verdictsRef = useRef(verdicts);
  verdictsRef.current = verdicts;

  const rows = useMemo(
    () =>
      all.slice(page * size, (page + 1) * size).map((v) => ({
        ...v,
        verdict: verdicts[v.id] ?? initialVerdict,
      })),
    [all, size, page, verdicts, initialVerdict],
  );
  const resetKey = JSON.stringify([query, ecosystem, verdict, upstream, sort]);

  const choose = (name: string, set: (v: string) => void) => (v: string) => {
    set(v);
    void name;
  };
  const applied = [
    ecosystem !== "all" && {
      id: "ecosystem",
      label: `Ecosystem: ${ecosystem}`,
      onRemove: () => setEcosystem("all"),
    },
    verdict !== "all" && {
      id: "verdict",
      label: `Decision: ${LABEL[verdict as Verdict] ?? verdict}`,
      onRemove: () => setVerdict("all"),
    },
  ].filter((x): x is { id: string; label: string; onRemove: () => void } =>
    Boolean(x),
  );

  const defaultPerform: FilterBulkProps["perform"] = async (action, sel) => {
    await pause(delayMs);
    const to = TARGET[action.id] as Verdict;
    if (sel.mode === "all-matching")
      return {
        status: "applied",
        changed: sel.total,
        skipped: 0,
        undo: async () => undefined,
      } satisfies BulkResult;
    const before = verdictsRef.current;
    const current = (id: string) => before[id] ?? initialVerdict;
    const changed = sel.ids.filter((id) => current(id) !== to);
    const skipped = sel.ids.length - changed.length;
    if (changed.length === 0) return { status: "unchanged", skipped };
    setVerdicts((prev) => ({
      ...prev,
      ...Object.fromEntries(changed.map((id) => [id, to])),
    }));
    return {
      status: "applied",
      changed: changed.length,
      skipped,
      undo: async () =>
        setVerdicts((prev) => ({
          ...prev,
          ...Object.fromEntries(changed.map((id) => [id, current(id)])),
        })),
    };
  };

  const footer = (
    <Pagination
      aria-label="Package versions pages"
      cursor={page === 0 ? null : `p${page}`}
      onCursorChange={(c) => setPage(c === null ? 0 : Number(c.slice(1)))}
      previous={
        page === 0 ? null : { cursor: page === 1 ? null : `p${page - 1}` }
      }
      next={page + 1 < all.length / size ? { cursor: `p${page + 1}` } : null}
      pageSize={25}
      range={{ from: page * size + 1, to: (page + 1) * size }}
      total={total}
      resultsTarget="filter-bulk-results"
    />
  );
  const body: ReactNode = (
    <FilterBulk
      pageIds={rows.map((r) => r.id)}
      total={total}
      resetKey={resetKey}
      actions={actions}
      perform={perform ?? defaultPerform}
      defaultSelection={defaultSelection}
      onSelectionChange={onSelectionChange}
      unavailable={unavailable}
      status={status}
      itemNoun={noun}
      filtersSummary={`Decision ${LABEL[verdict as Verdict] ?? "any"}, Ecosystem ${ecosystem}`}
    >
      <FilterBulkToolbar
        search={
          <ToolbarSearch
            placeholder="Search packages"
            aria-label="Search packages"
            query={query}
            onQueryChange={setQuery}
          />
        }
        filters={[
          <ToolbarFilter
            key="ecosystem"
            id="ecosystem"
            priority={1}
            label="Ecosystem"
            value={ecosystem}
            onValueChange={(v) =>
              setEcosystem(typeof v === "string" ? v : "all")
            }
          >
            {(ctx) =>
              ctx.placement === "inline" ? (
                <ChoiceMenu
                  name="Ecosystem"
                  choices={ECOSYSTEMS}
                  value={ecosystem}
                  onValueChange={choose("e", setEcosystem)}
                />
              ) : (
                <ChoiceSelect
                  name="Ecosystem"
                  choices={ECOSYSTEMS}
                  value={ecosystem}
                  onValueChange={setEcosystem}
                />
              )
            }
          </ToolbarFilter>,
          <ToolbarFilter
            key="verdict"
            id="verdict"
            priority={2}
            label="Decision"
            value={verdict}
            onValueChange={(v) => setVerdict(typeof v === "string" ? v : "all")}
          >
            {(ctx) =>
              ctx.placement === "inline" ? (
                <ChoiceMenu
                  name="Decision"
                  choices={VERDICTS}
                  value={verdict}
                  onValueChange={setVerdict}
                />
              ) : (
                <ChoiceSelect
                  name="Decision"
                  choices={VERDICTS}
                  value={verdict}
                  onValueChange={setVerdict}
                />
              )
            }
          </ToolbarFilter>,
        ]}
        moreFilters={
          <ToolbarFilter
            id="upstream"
            priority={3}
            label="Upstream"
            value={upstream}
            onValueChange={(v) =>
              setUpstream(typeof v === "string" ? v : "all")
            }
          >
            {(ctx) =>
              ctx.placement === "inline" ? (
                <ChoiceMenu
                  name="Upstream"
                  choices={UPSTREAMS}
                  value={upstream}
                  onValueChange={setUpstream}
                />
              ) : (
                <ChoiceSelect
                  name="Upstream"
                  choices={UPSTREAMS}
                  value={upstream}
                  onValueChange={setUpstream}
                />
              )
            }
          </ToolbarFilter>
        }
        sort={
          <ToolbarSort>
            {(ctx) => (
              <ChoiceMenu
                name="Sort"
                choices={SORTS}
                value={sort}
                onValueChange={(v) => {
                  setSort(v);
                  ctx.notifyChange();
                }}
              />
            )}
          </ToolbarSort>
        }
        activeFilters={applied}
        onClearFilters={() => {
          setEcosystem("all");
          setVerdict("all");
        }}
      />
      <FilterBulkBar />
      <FilterBulkTable>
        {(t) => <VersionsTable t={t} rows={rows} footer={footer} />}
      </FilterBulkTable>
    </FilterBulk>
  );
  return (
    <KbdProvider registry={registry} platform="other">
      <StickyScope
        className={
          scroller ? "h-[520px] w-full min-w-0 overflow-auto" : "w-full min-w-0"
        }
      >
        {body}
      </StickyScope>
    </KbdProvider>
  );
}

export { Icon };
