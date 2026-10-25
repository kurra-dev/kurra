import {
  Fragment,
  Suspense,
  lazy,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent,
  type ReactNode,
} from "react";

import { Button } from "@/components/button";
import { Checkbox } from "@/components/checkbox";
import { EmptyState } from "@/components/empty-state";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { InlineAlert } from "@/components/inline-alert";
import { Skeleton, useSkeleton } from "@/components/skeleton";
import { StickyRegion, StickyScope } from "@/components/sticky-regions";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import {
  truncateDigest,
  truncateMiddle,
  useContainerWidth,
  useControllableState,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { numberFormat } from "@/lib/i18n";
import { cn } from "@/lib/utils";

import "./table.css";
import { TableCtx, type TableInternal } from "./table-context";
import type { VirtualHandle } from "./table-virtual";
import { sortRows } from "./table-sort";
import { useTableMessages } from "./table.messages";
import {
  cellTextClasses,
  headClasses,
  headRowClasses,
  revealClasses,
  rowClasses,
  sortArrowClasses,
  sortButtonClasses,
  tableVariants,
  toolbarClasses,
} from "./table.variants";
import type {
  TableColumn,
  TableColumnAny,
  TableLooseProps,
  TablePageSize,
  TableProps,
  TableSort,
} from "./table.types";

const VirtualBody = lazy(() => import("./table-virtual"));

const NUMBER = numberFormat();
const NONE: readonly string[] = [];
const AUTO_VIRTUAL_ROWS = 200;
const MAX_DATA_COLUMNS = 8;
const WIDE_PX = 720;
const noop = () => undefined;
const emptyClasses = "rounded-none border-0 min-h-0";

type AnyRow = { id: string };
type Col = {
  def: TableColumn<AnyRow>;
  id: string;
  kind: "text" | "numeric" | "status" | "actions";
  priority: 1 | 2 | 3;
  identity: boolean;
  visible: boolean;
  fact: number;
};

const kindOf = (c: TableColumn<AnyRow>) => c.kind ?? "text";

function defaultVisibility(
  columns: readonly TableColumn<AnyRow>[],
): Readonly<Record<string, boolean>> {
  const out: Record<string, boolean> = {};
  for (const c of columns) if (c.hiddenByDefault) out[c.id] = false;
  return out;
}

function track(c: Col): string {
  const { def } = c;
  if (c.kind === "status") return "var(--x-table-glyph-w)";
  if (c.kind === "actions") return "var(--x-table-act-w)";
  if (def.width !== undefined) return `${def.width}px`;
  if (c.identity) return `minmax(${def.minWidth ?? 200}px, 2fr)`;
  if (c.kind === "numeric") return `minmax(${def.minWidth ?? 72}px, 1fr)`;
  return `minmax(${def.minWidth ?? 96}px, 1fr)`;
}

function CellText({
  value,
  mono,
  truncate,
}: {
  value: string;
  mono: boolean;
  truncate: "end" | "middle";
}) {
  if (truncate === "middle") {
    const shown = /^[a-z0-9]+:[0-9a-f]{20,}$/i.test(value)
      ? truncateDigest(value)
      : truncateMiddle(value, 24);
    if (shown === value)
      return <span className={cellTextClasses}>{value}</span>;
    return (
      <Tooltip kind="explanation">
        <TooltipTrigger>
          <span
            tabIndex={0}
            data-slot="table-truncated"
            className={cn(cellTextClasses, "focus-ring-inset")}
          >
            {shown}
          </span>
        </TooltipTrigger>
        <TooltipContent mono={mono}>{value}</TooltipContent>
      </Tooltip>
    );
  }
  return (
    <Tooltip kind="truncated" route="detail">
      <TooltipTrigger>
        <span data-slot="table-truncated" className={cellTextClasses}>
          {value}
        </span>
      </TooltipTrigger>
      <TooltipContent mono={mono}>{value}</TooltipContent>
    </Tooltip>
  );
}

function CellValue({ col, row }: { col: Col; row: AnyRow }) {
  const value = col.def.cell(row);
  if (value === null || value === undefined || value === "")
    return <span className={cellTextClasses} />;
  if (typeof value === "number")
    return <span className={cellTextClasses}>{NUMBER.format(value)}</span>;
  if (typeof value === "string") {
    const def = col.def as { mono?: boolean; truncate?: "end" | "middle" };
    return (
      <CellText
        value={value}
        mono={def.mono === true}
        truncate={def.truncate ?? "end"}
      />
    );
  }
  return value;
}

function isEditable(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  return (
    target.isContentEditable ||
    target.matches("input, textarea, select, [contenteditable='true']")
  );
}

const rowSelector = '[data-slot="table-row"]';
const escapeId = (id: string) =>
  typeof CSS !== "undefined" && CSS.escape ? CSS.escape(id) : id;

// Dev only: a table inside the detail is forbidden (TBL-16).
function DetailBody({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (
      import.meta.env.DEV &&
      ref.current?.querySelector('table, [role="table"]')
    )
      warnOnce(
        "table-nested",
        "A table inside a Table row detail is not allowed; use a DescriptionList (TBL-16).",
      );
  });
  return <div ref={ref}>{children}</div>;
}

export function Table<TRow extends { id: string }>(props: TableProps<TRow>) {
  const {
    variant = "registry",
    density: densityProp,
    status = "ready",
    error,
    refreshing = false,
    selectionMode = "none",
    selected: selectedProp,
    defaultSelected,
    onSelectedChange,
    clientSort = false,
    sort: sortProp,
    defaultSort,
    onSortChange,
    expanded: expandedProp,
    defaultExpanded,
    onExpandedChange,
    columnVisibility: visibilityProp,
    defaultColumnVisibility,
    onColumnVisibilityChange,
    pageSize: pageSizeProp,
    defaultPageSize,
    onPageSizeChange,
    cursor = null,
    previousCursor = null,
    nextCursor = null,
    onCursorChange,
    rowShortcuts = false,
    virtualize = "auto",
    scroll = "page",
    stickyHeader = true,
    columns: columnsProp,
    rows: rowsProp,
    getRowLabel,
    renderDetail,
    canExpand,
    detailToggle = "auto",
    empty,
    skeletonRows,
    toolbar,
    bulkBar,
    footer,
    caption,
    "aria-label": ariaLabel,
    "aria-labelledby": ariaLabelledBy,
    onRowActivate,
    onRowKeyDown,
    messages: messagesProp,
    className,
    style,
    ref,
    ...rest
  } = props as unknown as TableLooseProps<TRow>;

  const columns = columnsProp as unknown as readonly TableColumn<AnyRow>[];
  const givenRows = rowsProp as readonly AnyRow[];
  const density =
    densityProp ?? (variant === "ledger" ? "compact" : "comfortable");
  const defaultMessages = useTableMessages();
  const m = useMemo(
    () => ({ ...defaultMessages, ...messagesProp }),
    [defaultMessages, messagesProp],
  );
  const uid = useId();
  const rootRef = useRef<HTMLDivElement>(null);
  const merged = useMergedRef<HTMLDivElement>(rootRef, ref);
  const scrollRef = useRef<HTMLElement | null>(null);
  const [scrollEl, setScrollEl] = useState<HTMLElement | null>(null);
  const setScroll = useCallback((node: HTMLElement | null) => {
    scrollRef.current = node;
    setScrollEl(node);
  }, []);
  const virtualHandle = useRef<VirtualHandle | null>(null);
  const { ref: widthRef, width } = useContainerWidth("x-table");
  const wide = width === null || width >= WIDE_PX;

  if (import.meta.env.DEV) {
    for (const c of columns) {
      if (c.sparkline && density === "compact")
        throw new Error(
          `Table column "${c.id}" declares a sparkline in a compact row (TBL-20, E-02); use density="comfortable".`,
        );
    }
  }

  /* eslint-disable lingui/no-unlocalized-strings -- `name` is a developer-facing prop name used in warnings */
  const [selected, setSelected] = useControllableState<readonly string[]>({
    value: selectedProp,
    defaultValue: defaultSelected,
    fallback: NONE,
    onChange: onSelectedChange,
    name: "Table selected",
  });
  const [sort, setSort] = useControllableState<TableSort | null>({
    value: sortProp,
    defaultValue: defaultSort,
    fallback: null,
    onChange: onSortChange,
    name: "Table sort",
  });
  const rows = useMemo(() => {
    if (!clientSort || !sort) return givenRows;
    const column = columns.find((c) => c.id === sort.key);
    return sortRows(givenRows, column?.sortValue, sort);
  }, [clientSort, sort, givenRows, columns]);
  const [expanded, setExpanded] = useControllableState<readonly string[]>({
    value: expandedProp,
    defaultValue: defaultExpanded,
    fallback: NONE,
    onChange: onExpandedChange,
    name: "Table expanded",
  });
  const [visibility, setVisibility] = useControllableState<
    Readonly<Record<string, boolean>>
  >({
    value: visibilityProp,
    defaultValue: defaultColumnVisibility ?? defaultVisibility(columns),
    fallback: {},
    onChange: onColumnVisibilityChange,
    name: "Table columnVisibility",
  });
  const [pageSize, setPageSize] = useControllableState<TablePageSize>({
    value: pageSizeProp,
    defaultValue: defaultPageSize,
    fallback: 50,
    onChange: onPageSizeChange,
    name: "Table pageSize",
  });
  /* eslint-enable lingui/no-unlocalized-strings */
  const [selecting, setSelecting] = useState(false);

  const selectable = selectionMode !== "none";
  const selectedIds = selectable ? selected : NONE;
  const selectedSet = useMemo(() => new Set(selectedIds), [selectedIds]);
  const isSelecting = selectable && (selecting || selectedIds.length > 0);
  const expandedSet = useMemo(() => new Set(expanded), [expanded]);

  const cols = useMemo<Col[]>(() => {
    let fact = 0;
    const identityId =
      columns.find((c) => c.identity)?.id ??
      columns.find((c) => kindOf(c) === "text")?.id;
    return columns.map((def) => {
      const kind = kindOf(def);
      const priority =
        kind === "status" || kind === "actions" ? 1 : def.priority;
      const shown = visibility[def.id] !== false || priority === 1;
      const identity = def.id === identityId;
      const isFact = shown && priority === 2 && !identity;
      if (isFact) fact += 1;
      return {
        def,
        id: def.id,
        kind,
        priority,
        identity,
        visible: shown,
        fact: isFact ? fact : 0,
      };
    });
  }, [columns, visibility]);
  const visibleCols = useMemo(() => cols.filter((c) => c.visible), [cols]);
  const factCount = visibleCols.filter((c) => c.fact > 0).length;
  const hasStatus = visibleCols.some((c) => c.kind === "status");
  const hasDetail = renderDetail !== undefined;
  const rowExpandable = (row: AnyRow) =>
    hasDetail && (canExpand?.(row as TRow) ?? true);
  const toggleAlways =
    hasDetail && (variant === "ledger" || detailToggle === "always");

  useEffect(() => {
    if (!import.meta.env.DEV) return;
    const data = visibleCols.filter(
      (c) => c.kind !== "actions" && c.kind !== "status",
    ).length;
    if (data > MAX_DATA_COLUMNS)
      warnOnce(
        "table-columns",
        `A table shows at most ${MAX_DATA_COLUMNS} data columns; move the rest behind the column chooser (TBL-04).`,
      );
    const firstData = visibleCols.find((c) => c.kind !== "actions");
    const statusCol = visibleCols.find((c) => c.kind === "status");
    if (statusCol && firstData && firstData.id !== statusCol.id)
      warnOnce("table-status-first", "The status column comes first (TBL-02).");
    if (visibleCols.filter((c) => c.identity).length !== 1)
      warnOnce("table-identity", "A table needs exactly one identity column.");
    if (
      clientSort &&
      visibleCols.some((c) => c.def.sortable && !c.def.sortValue)
    )
      warnOnce(
        "table-sort-value",
        "A sortable column of a clientSort table needs a sortValue, or its header changes nothing.",
      );
  }, [visibleCols, clientSort]);

  const templates = useMemo(() => {
    const lead = (toggle: boolean) => [
      ...(toggle ? ["var(--x-table-toggle-w)"] : []),
      ...(selectable ? ["var(--x-table-sel-w)"] : []),
    ];
    return {
      wideTracks: [...lead(toggleAlways), ...visibleCols.map(track)].join(" "),
      midTracks: [
        ...lead(hasDetail),
        ...visibleCols.filter((c) => c.priority !== 3).map(track),
      ].join(" "),
    };
  }, [visibleCols, selectable, hasDetail, toggleAlways]);

  // Selection.
  const anchor = useRef<{ prev: string | null; cur: string | null }>({
    prev: null,
    cur: null,
  });
  const pageIds = useMemo(() => rows.map((r) => r.id), [rows]);
  const pageCount = pageIds.filter((id) => selectedSet.has(id)).length;
  const pageFullySelected = pageIds.length > 0 && pageCount === pageIds.length;
  const headState: boolean | "indeterminate" = pageFullySelected
    ? true
    : pageCount > 0
      ? "indeterminate"
      : false;

  const toggleRow = useCallback(
    (id: string, on: boolean) => {
      anchor.current = { prev: anchor.current.cur, cur: id };
      setSelected((prev) => {
        if (selectionMode === "single") return on ? [id] : [];
        const has = prev.includes(id);
        if (on === has) return prev;
        return on ? [...prev, id] : prev.filter((x) => x !== id);
      });
    },
    [selectionMode, setSelected],
  );
  const rangeTo = useCallback(
    (id: string, on: boolean) => {
      if (selectionMode !== "multiple") return;
      const from = anchor.current.prev;
      if (from === null) return;
      const a = pageIds.indexOf(from);
      const b = pageIds.indexOf(id);
      if (a < 0 || b < 0) return;
      const span = pageIds.slice(Math.min(a, b), Math.max(a, b) + 1);
      setSelected((prev) => {
        const rest = prev.filter((x) => !span.includes(x));
        return on ? [...rest, ...span] : rest;
      });
    },
    [pageIds, selectionMode, setSelected],
  );
  const toggleAll = useCallback(() => {
    setSelected((prev) => {
      if (pageFullySelected) return prev.filter((x) => !pageIds.includes(x));
      return [...prev, ...pageIds.filter((x) => !prev.includes(x))];
    });
  }, [pageFullySelected, pageIds, setSelected]);
  const clearSelection = useCallback(() => {
    setSelected(NONE);
    setSelecting(false);
  }, [setSelected]);

  const activateSort = (id: string) =>
    setSort(
      sort?.key === id
        ? { key: id, direction: sort.direction === "asc" ? "desc" : "asc" }
        : { key: id, direction: "asc" },
    );
  const toggleExpanded = useCallback(
    (id: string) =>
      setExpanded((prev) =>
        prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id],
      ),
    [setExpanded],
  );

  // Loading, error, empty.
  const loading = status === "loading";
  const { busy, showSkeleton } = useSkeleton({ loading });
  const ariaBusy = busy || refreshing;
  const noRows = rows.length === 0;
  const skeletonCount = Math.max(1, skeletonRows ?? Math.min(pageSize, 8));

  // Virtualization (R-29).
  const virtual =
    virtualize === true ||
    (virtualize === "auto" && rows.length > AUTO_VIRTUAL_ROWS);
  type Item = { type: "row" | "detail"; row: AnyRow; index: number };
  const items = useMemo<Item[]>(() => {
    if (!virtual) return [];
    const out: Item[] = [];
    rows.forEach((row, index) => {
      out.push({ type: "row", row, index });
      if (rowExpandable(row) && expandedSet.has(row.id))
        out.push({ type: "detail", row, index });
    });
    return out;
    // eslint-disable-next-line react-hooks/exhaustive-deps -- rowExpandable is derived from hasDetail and canExpand
  }, [virtual, rows, hasDetail, canExpand, expandedSet]);

  // Last-resort horizontal scroll: a behavior flag only (CC-33).
  const [overflowing, setOverflowing] = useState(false);
  const [fade, setFade] = useState({ start: false, end: false });
  useLayoutEffect(() => {
    const el = scrollEl;
    if (!el) return;
    const measure = () => {
      const over = wide && el.scrollWidth > el.clientWidth + 1;
      setOverflowing((prev) => (prev === over ? prev : over));
      const next = {
        start: over && el.scrollLeft > 1,
        end: over && el.scrollLeft + el.clientWidth < el.scrollWidth - 1,
      };
      setFade((prev) =>
        prev.start === next.start && prev.end === next.end ? prev : next,
      );
    };
    measure();
    el.addEventListener("scroll", measure, { passive: true });
    if (typeof ResizeObserver === "undefined")
      return () => el.removeEventListener("scroll", measure);
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    for (const child of Array.from(el.children)) ro.observe(child);
    return () => {
      ro.disconnect();
      el.removeEventListener("scroll", measure);
    };
  }, [scrollEl, wide, visibleCols, rows.length]);

  const bulkOn =
    selectedIds.length > 0 && bulkBar !== undefined && bulkBar !== null;
  const dock = width !== null && width < WIDE_PX;
  const twoLine = dock;

  // Row focus.
  const focusRow = useCallback(
    (index: number) => {
      const target = rows[index];
      if (!target) return;
      const find = () =>
        rootRef.current?.querySelector<HTMLElement>(
          `${rowSelector}[data-row-id="${escapeId(target.id)}"]`,
        );
      const el = find();
      if (el) {
        el.focus();
        return;
      }
      const at = items.findIndex((i) => i.type === "row" && i.index === index);
      virtualHandle.current?.scrollToIndex(at < 0 ? index : at);
      let tries = 0;
      const attempt = () => {
        const node = find();
        if (node) node.focus();
        else if (tries++ < 8) requestAnimationFrame(attempt);
      };
      requestAnimationFrame(attempt);
    },
    [rows, items],
  );
  useEffect(() => {
    if (!rowShortcuts) return;
    const onKey = (event: globalThis.KeyboardEvent) => {
      if (event.key !== "j" && event.key !== "k") return;
      if (event.ctrlKey || event.metaKey || event.altKey) return;
      if (isEditable(event.target)) return;
      if (
        document.querySelector(
          '[role="dialog"][data-state="open"], [aria-modal="true"]',
        )
      )
        return;
      const row = document.activeElement?.closest(rowSelector);
      const at =
        row && rootRef.current?.contains(row)
          ? rows.findIndex((r) => r.id === row.getAttribute("data-row-id"))
          : -1;
      const next = at < 0 ? 0 : event.key === "j" ? at + 1 : at - 1;
      event.preventDefault();
      focusRow(Math.min(rows.length - 1, Math.max(0, next)));
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [rowShortcuts, rows, focusRow]);

  // Focus follows a removed row; a page change lands on the first row.
  const lastFocus = useRef<{ id: string; index: number } | null>(null);
  const prevCursor = useRef(cursor);
  useLayoutEffect(() => {
    const at = lastFocus.current;
    if (
      at &&
      !rootRef.current?.querySelector(
        `${rowSelector}[data-row-id="${escapeId(at.id)}"]`,
      ) &&
      (document.activeElement === document.body ||
        document.activeElement === null)
    ) {
      lastFocus.current = null;
      if (rows.length > 0) focusRow(Math.min(at.index, rows.length - 1));
      else scrollRef.current?.focus();
    }
  }, [rows, focusRow]);
  useEffect(() => {
    if (prevCursor.current === cursor) return;
    prevCursor.current = cursor;
    if (rows.length > 0) focusRow(0);
  }, [cursor, rows.length, focusRow]);

  // Live insert flash (P5): rows that arrive after the first page, without a page change.
  const knownIds = useRef<Set<string> | null>(null);
  const flashCursor = useRef(cursor);
  const [inserted, setInserted] = useState<ReadonlySet<string>>(new Set());
  useEffect(() => {
    const prev = knownIds.current;
    knownIds.current = new Set(pageIds);
    const moved = flashCursor.current !== cursor;
    flashCursor.current = cursor;
    if (!prev || prev.size === 0 || moved) return;
    const fresh = pageIds.filter((id) => !prev.has(id));
    if (fresh.length === 0 || fresh.length === pageIds.length) return;
    setInserted(new Set(fresh));
    const timer = setTimeout(() => setInserted(new Set()), 400);
    return () => clearTimeout(timer);
  }, [pageIds, cursor]);

  const onRowKey = (
    event: KeyboardEvent<HTMLElement>,
    row: AnyRow,
    index: number,
  ) => {
    onRowKeyDown?.(event, row as TRow);
    if (event.defaultPrevented || event.target !== event.currentTarget) return;
    if (event.key === " " && selectable) {
      event.preventDefault();
      if (event.shiftKey && selectionMode === "multiple") {
        anchor.current = { prev: anchor.current.cur, cur: row.id };
        rangeTo(row.id, true);
      } else toggleRow(row.id, !selectedSet.has(row.id));
      return;
    }
    if (event.key === "Enter") {
      lastFocus.current = { id: row.id, index };
      if (onRowActivate) onRowActivate(row as TRow);
      else if (rowExpandable(row) && variant === "ledger")
        toggleExpanded(row.id);
    }
  };

  const ctx = useMemo<TableInternal>(
    () => ({
      selected: selectedIds,
      selectedCount: selectedIds.length,
      pageFullySelected,
      clearSelection,
      selecting: isSelecting,
      setSelecting,
      sort,
      setSort,
      sortableColumns: columns
        .filter((c) => c.sortable)
        .map((c) => ({ id: c.id, header: c.header })),
      columnVisibility: visibility,
      refreshing,
      pagination: {
        cursor,
        previousCursor,
        nextCursor,
        onCursorChange: onCursorChange ?? noop,
        pageSize,
        onPageSizeChange: setPageSize,
      },
      messages: m,
      columns: columns as unknown as readonly TableColumnAny[],
      setColumnVisibility: setVisibility,
    }),
    [
      selectedIds,
      pageFullySelected,
      clearSelection,
      isSelecting,
      sort,
      setSort,
      columns,
      visibility,
      refreshing,
      cursor,
      previousCursor,
      nextCursor,
      onCursorChange,
      pageSize,
      setPageSize,
      m,
      setVisibility,
    ],
  );

  const colSpan =
    visibleCols.length + (selectable ? 1 : 0) + (hasDetail ? 1 : 0);
  const detailId = (id: string) => `${uid}-detail-${id.replace(/\s+/g, "_")}`;

  const renderRow = (
    row: AnyRow,
    index: number,
    measure?: (el: Element | null) => void,
  ) => {
    const isSel = selectedSet.has(row.id);
    const expandable = rowExpandable(row);
    const isOpen = expandable && expandedSet.has(row.id);
    const label = getRowLabel(row as TRow);
    return (
      <tr
        key={`row-${row.id}`}
        ref={measure}
        role="row"
        tabIndex={-1}
        data-slot="table-row"
        data-row={twoLine ? "two-line" : undefined}
        data-row-id={row.id}
        data-index={
          virtual
            ? items.findIndex((i) => i.type === "row" && i.index === index)
            : undefined
        }
        data-selected={isSel ? "" : undefined}
        data-inserted={inserted.has(row.id) ? "" : undefined}
        data-state={
          expandable ? (isOpen ? "expanded" : "collapsed") : undefined
        }
        aria-selected={selectable ? isSel : undefined}
        aria-rowindex={virtual ? index + 2 : undefined}
        className={rowClasses}
        onKeyDown={(e) => onRowKey(e, row, index)}
        onFocus={(e) => {
          if (e.target === e.currentTarget)
            lastFocus.current = { id: row.id, index };
        }}
      >
        {hasDetail && (
          <td
            role="cell"
            data-slot="table-toggle-cell"
            data-wide={toggleAlways ? "on" : "off"}
            data-first=""
          >
            {expandable && (
              <IconButton
                variant="ghost"
                aria-label={(isOpen ? m.collapseRowLabel : m.expandRowLabel)(
                  label,
                )}
                aria-expanded={isOpen}
                aria-controls={isOpen ? detailId(row.id) : undefined}
                onClick={() => toggleExpanded(row.id)}
              >
                <Icon name={isOpen ? "chevron-up" : "chevron-down"} size={16} />
              </IconButton>
            )}
          </td>
        )}
        {selectable && (
          <td
            role="cell"
            data-slot="table-select-cell"
            data-first={hasDetail ? undefined : ""}
          >
            <Checkbox
              variant="selection"
              target={{ row: label }}
              reveal="hover"
              anySelected={isSelecting}
              messages={{ selectRowLabel: m.selectRowLabel }}
              checked={isSel}
              onCheckedChange={(on) => toggleRow(row.id, on)}
              onRangeToggle={(on) => rangeTo(row.id, on)}
            />
          </td>
        )}
        {visibleCols.map((c, ci) => {
          const common = {
            "data-priority": c.priority,
            "data-first":
              ci === 0 && !selectable && !hasDetail ? "" : undefined,
          };
          if (c.kind === "status") {
            return (
              <td
                key={c.id}
                role="cell"
                data-slot="table-status-cell"
                {...common}
              >
                <span aria-hidden="true" className="inline-flex">
                  {c.def.cell(row)}
                </span>
                <span className="sr-only">
                  {(
                    c.def as { statusLabel: (r: AnyRow) => string }
                  ).statusLabel(row)}
                </span>
              </td>
            );
          }
          if (c.kind === "actions") {
            return (
              <td
                key={c.id}
                role="cell"
                data-slot="table-actions-cell"
                className={revealClasses}
                {...common}
              >
                {c.def.cell(row)}
              </td>
            );
          }
          const Tag = c.identity ? "th" : "td";
          return (
            <Tag
              key={c.id}
              role={c.identity ? "rowheader" : "cell"}
              scope={c.identity ? "row" : undefined}
              data-slot="table-cell"
              data-identity={c.identity ? "" : undefined}
              data-fact={c.fact > 0 ? c.fact : undefined}
              data-align={c.kind === "numeric" ? "end" : undefined}
              style={
                c.fact > 0
                  ? ({ "--x-fact-shrink": c.fact } as CSSProperties)
                  : undefined
              }
              className={cn(
                "text-left font-normal",
                c.kind === "numeric" && "text-body-tabular",
                (c.def as { mono?: boolean }).mono && "text-mono",
              )}
              {...common}
            >
              <CellValue col={c} row={row} />
            </Tag>
          );
        })}
        {factCount > 1 && (
          <td role="cell" data-slot="table-more-cell">
            <Button
              variant="ghost"
              aria-label={m.moreFactsLabel(factCount - 1)}
              aria-expanded={isOpen}
              onClick={() => toggleExpanded(row.id)}
            >
              {m.moreFactsText(factCount - 1)}
            </Button>
          </td>
        )}
      </tr>
    );
  };

  const renderDetailRow = (
    row: AnyRow,
    measure?: (el: Element | null) => void,
    index?: number,
  ) => (
    <tr
      key={`detail-${row.id}`}
      ref={measure}
      role="row"
      id={detailId(row.id)}
      data-slot="table-row-detail"
      data-index={index}
      className="border-b border-border-default bg-bg-surface"
    >
      <td role="cell" colSpan={colSpan}>
        <DetailBody>{renderDetail?.(row as TRow)}</DetailBody>
      </td>
    </tr>
  );

  const renderNormal = () =>
    rows.map((row, index) => (
      <Fragment key={row.id}>
        {renderRow(row, index)}
        {rowExpandable(row) && expandedSet.has(row.id)
          ? renderDetailRow(row)
          : null}
      </Fragment>
    ));

  const renderVirtual = () => (
    <Suspense fallback={rows.slice(0, 30).map((row, i) => renderRow(row, i))}>
      <VirtualBody
        count={items.length}
        mode={scroll}
        scrollEl={scrollEl}
        estimate={density === "compact" ? 36 : 44}
        handleRef={virtualHandle}
        renderAt={(i, measure) => {
          const item = items[i];
          if (!item) return null;
          return item.type === "row"
            ? renderRow(item.row, item.index, measure)
            : renderDetailRow(item.row, measure, i);
        }}
      />
    </Suspense>
  );

  const actionsWidth = columns.find(
    (c) => c.kind === "actions" && c.width !== undefined,
  )?.width;

  const stickyOn = scroll === "self" || !overflowing;
  const headerSticky = stickyHeader && stickyOn && !(bulkOn && wide);
  const ScrollHost = scroll === "self" ? StickyScope : "div";

  const region = (slot: string, content: ReactNode) => (
    <tr role="row" data-slot={slot}>
      <td role="cell" colSpan={colSpan} data-slot="table-region-cell">
        {content}
      </td>
    </tr>
  );

  const body = (
    <>
      {status === "error" && error
        ? region(
            "table-error",
            <div className="p-3">
              <InlineAlert
                tone="error"
                action={
                  error.onRetry
                    ? { label: m.retryLabel, onClick: error.onRetry }
                    : undefined
                }
              >
                {error.message}
              </InlineAlert>
            </div>,
          )
        : null}
      {loading && noRows && showSkeleton
        ? Array.from({ length: skeletonCount }, (_, i) => (
            <tr
              key={i}
              role="row"
              aria-hidden="true"
              data-slot="table-skeleton-row"
              className="border-b border-border-default"
            >
              <td data-slot="table-skeleton-cell" role="presentation">
                <Skeleton variant="avatar" className="size-4" />
              </td>
              <td data-slot="table-skeleton-cell" role="presentation">
                <Skeleton className="w-[70%]" />
              </td>
              <td data-slot="table-skeleton-cell" role="presentation">
                <Skeleton className="w-[60%]" />
              </td>
              <td data-slot="table-skeleton-cell" role="presentation" />
            </tr>
          ))
        : null}
      {!loading && noRows && status !== "error" && empty
        ? region(
            "table-empty",
            empty.variant === "no-data" ? (
              empty.action ? (
                <EmptyState
                  variant="first-use"
                  title={empty.title}
                  description={empty.description}
                  action={empty.action}
                  className={emptyClasses}
                />
              ) : (
                <EmptyState
                  variant="all-clear"
                  icon="cube"
                  title={empty.title}
                  description={empty.description}
                  className={emptyClasses}
                />
              )
            ) : (
              <EmptyState
                variant="no-results"
                title={empty.title}
                description={m.activeFiltersText(empty.activeFilterCount)}
                action={{
                  label: m.clearFiltersLabel,
                  onSelect: empty.onClearFilters,
                }}
                className={emptyClasses}
              />
            ),
          )
        : null}
      {noRows ? null : virtual ? renderVirtual() : renderNormal()}
    </>
  );

  const bulkSlot = (
    <div data-slot="table-bulk-bar" data-dock={dock ? "on" : "off"}>
      {bulkBar}
    </div>
  );
  const headerHidden = noRows || dock || (bulkOn && wide);
  const headRow = (
    <tr
      role="row"
      data-slot="table-header-row"
      aria-rowindex={virtual ? 1 : undefined}
      className={headRowClasses}
    >
      {hasDetail && (
        <th
          role="columnheader"
          scope="col"
          data-slot="table-toggle-head"
          data-wide={toggleAlways ? "on" : "off"}
          data-first=""
        >
          <span className="sr-only">{m.detailsHeader}</span>
        </th>
      )}
      {selectable && (
        <th
          role="columnheader"
          scope="col"
          data-slot="table-select-head"
          data-first={hasDetail ? undefined : ""}
        >
          {selectionMode === "multiple" ? (
            <Checkbox
              variant="selection"
              target="page"
              reveal="always"
              messages={{ selectAllLabel: m.selectAllLabel }}
              checked={headState}
              onCheckedChange={toggleAll}
            />
          ) : (
            <span className="sr-only">{m.selectHeader}</span>
          )}
        </th>
      )}
      {visibleCols.map((c, ci) => {
        const sorted = sort?.key === c.id ? sort : null;
        const label = c.def.header;
        // Actions never sort. A status column sorts too, but shows only the arrow: its header words are for screen
        // readers, as the column is a narrow icon.
        const plain =
          c.kind === "actions" || (c.kind === "status" && !c.def.sortable);
        return (
          <th
            key={c.id}
            role="columnheader"
            scope="col"
            data-slot="table-head"
            data-kind={c.kind}
            data-priority={c.priority}
            data-align={c.kind === "numeric" ? "end" : undefined}
            data-sorted={sorted ? "" : undefined}
            data-first={ci === 0 && !selectable && !hasDetail ? "" : undefined}
            aria-sort={
              sorted
                ? sorted.direction === "asc"
                  ? "ascending"
                  : "descending"
                : undefined
            }
            className={cn(
              headClasses,
              "text-left font-normal",
              sorted && "text-fg-default text-small-strong",
            )}
          >
            {plain ? (
              <span className="sr-only">{label}</span>
            ) : c.def.sortable ? (
              <button
                type="button"
                data-slot="table-sort-button"
                data-sorted={sorted ? "" : undefined}
                className={sortButtonClasses}
                onClick={() => activateSort(c.id)}
              >
                {c.kind === "status" ? (
                  <span className="sr-only">{label}</span>
                ) : (
                  label
                )}
                <span aria-hidden="true" className={sortArrowClasses}>
                  <Icon
                    name={
                      sorted?.direction === "asc"
                        ? "chevron-up"
                        : "chevron-down"
                    }
                    size={12}
                  />
                </span>
              </button>
            ) : (
              label
            )}
          </th>
        );
      })}
    </tr>
  );

  return (
    <TableCtx value={ctx}>
      <div
        {...rest}
        ref={merged}
        data-slot="table"
        data-variant={variant}
        data-density={density}
        data-scroll={scroll}
        data-loading={ariaBusy ? "" : undefined}
        data-selecting={isSelecting ? "" : undefined}
        data-bulk={bulkOn ? "" : undefined}
        data-overflowing={overflowing ? "" : undefined}
        className={cn(tableVariants({ variant, density }), className)}
        style={style}
      >
        {toolbar !== undefined && toolbar !== null && (
          <div data-slot="table-toolbar" className={toolbarClasses}>
            {toolbar}
          </div>
        )}
        <div
          ref={widthRef}
          data-slot="table-inner"
          data-scroll={scroll}
          data-fade-start={fade.start ? "" : undefined}
          data-fade-end={fade.end ? "" : undefined}
          style={
            {
              "--x-table-cols-wide": templates.wideTracks,
              "--x-table-cols-mid": templates.midTracks,
              "--x-table-has-glyph": hasStatus ? 1 : 0,
              // An actions column that carries text buttons declares its width; the icon default stays 40 or 44.
              ...(actionsWidth
                ? { "--x-table-act-w": `${actionsWidth}px` }
                : {}),
            } as CSSProperties
          }
        >
          {bulkOn && !dock && bulkSlot}
          <ScrollHost
            ref={setScroll}
            data-slot="table-scroll"
            data-scroll={scroll}
            data-overflowing={overflowing ? "" : undefined}
            data-x-table-scrolls={overflowing ? "" : undefined}
            tabIndex={-1}
          >
            <table
              role="table"
              data-slot="table-element"
              aria-label={ariaLabel}
              aria-labelledby={ariaLabelledBy}
              aria-busy={ariaBusy ? true : undefined}
              aria-rowcount={virtual ? rows.length + 1 : undefined}
              aria-colcount={colSpan}
            >
              {caption !== undefined && (
                <caption data-slot="table-caption" className="sr-only">
                  {caption}
                </caption>
              )}
              {headerHidden ? (
                <thead
                  role="rowgroup"
                  data-slot="table-header"
                  data-hidden="on"
                  className="sr-only"
                >
                  {headRow}
                </thead>
              ) : (
                <StickyRegion
                  asChild
                  kind="column-header"
                  surface="subtle"
                  enabled={headerSticky}
                >
                  <thead role="rowgroup" data-slot="table-header">
                    {headRow}
                  </thead>
                </StickyRegion>
              )}
              <tbody role="rowgroup" data-slot="table-body">
                {body}
              </tbody>
            </table>
          </ScrollHost>
          {bulkOn && dock && bulkSlot}
        </div>
        {footer !== undefined && footer !== null && (
          <div
            data-slot="table-footer"
            className="border-t border-border-default"
          >
            {footer}
          </div>
        )}
      </div>
    </TableCtx>
  );
}
