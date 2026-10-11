import {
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
  type DragEvent,
  type KeyboardEvent,
  type PointerEvent,
  type ReactNode,
} from "react";

import { Checkbox } from "@/components/checkbox";
import { EmptyState } from "@/components/empty-state";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import { InlineEdit } from "@/components/inline-edit";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/popover";
import { Skeleton, useSkeleton } from "@/components/skeleton";
import { Switch } from "@/components/switch";
import {
  EMPTY_VALUE,
  useAnnounce,
  useControllableState,
  useCoarsePointer,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { numberFormat } from "@/lib/i18n";
import { cn } from "@/lib/utils";

import { ChooserPopover } from "./data-grid-chooser";
import { DataGridCtx, type DataGridInternal } from "./data-grid-context";
import {
  FULL_PX,
  MAX_COL,
  MIN_RESIZE_COLUMNS,
  NARROW_PX,
  clamp,
  defaultVisibility,
  isColumnVisible,
  isThenable,
  minWidthOf,
  orderColumns,
  sameVisibility,
  trackMin,
  trackOf,
  type AnyColumn,
  type AnyRow,
} from "./data-grid-model";
import { NarrowForm } from "./data-grid-narrow";
import type { VirtualHandle } from "./data-grid-virtual";
import { useGridMessages } from "./data-grid.messages";
import {
  dataGridVariants,
  sortArrowClasses,
  sortButtonClasses,
  statusClasses,
  toolbarClasses,
} from "./data-grid.variants";
import type {
  DataGridLooseProps,
  DataGridProps,
  GridCellRef,
  GridRange,
  GridSort,
} from "./data-grid.types";

import "./data-grid.css";

const VirtualRows = lazy(() => import("./data-grid-virtual"));

const NUMBER = numberFormat();
const NONE: readonly string[] = [];
const NO_SIZES: Readonly<Record<string, number>> = {};
const MAX_MATRIX_COLUMNS = 12;
const MAX_MATRIX_ROWS = 40;
const MIN_ROWS = 6;
const MIN_COLUMNS = 3;
const DEFAULT_OVERSCAN = 8;
const SKELETON_ROWS = 6;
const STEP = 8;
const STEP_SHIFT = 32;
const FALLBACK_PAGE = 10;

type Pos = { r: number; c: number };

const flag = (on: boolean) => (on ? "" : undefined);
const escapeId = (id: string) =>
  typeof CSS !== "undefined" && CSS.escape ? CSS.escape(id) : id;

function DefaultContent({
  column,
  row,
}: {
  column: AnyColumn;
  row: AnyRow;
}): ReactNode {
  const v = column.getValue?.(row);
  const text =
    v === null || v === undefined || v === ""
      ? EMPTY_VALUE
      : typeof v === "number"
        ? NUMBER.format(v)
        : v;
  return <span data-slot="data-grid-text">{text}</span>;
}

type HandleProps = {
  column: AnyColumn;
  width: number;
  min: number;
  max: number;
  dragging: boolean;
  label: string;
  readout: string;
  onResize: (next: number) => void;
  onDragChange: (dragging: boolean) => void;
  focusCell: () => void;
};

// GRD-04: a separator that resizes by pointer or by arrow keys (8 px, 32 with Shift).
function ResizeHandle({
  width,
  min,
  max,
  dragging,
  label,
  readout,
  onResize,
  onDragChange,
  focusCell,
}: HandleProps) {
  const start = useRef<{ x: number; width: number } | null>(null);
  const onPointerDown = (event: PointerEvent<HTMLSpanElement>) => {
    if (event.button !== 0) return;
    event.preventDefault();
    event.stopPropagation();
    start.current = { x: event.clientX, width };
    event.currentTarget.setPointerCapture?.(event.pointerId);
    onDragChange(true);
  };
  const onPointerMove = (event: PointerEvent<HTMLSpanElement>) => {
    const s = start.current;
    if (!s) return;
    onResize(clamp(s.width + event.clientX - s.x, min, max));
  };
  const end = (event: PointerEvent<HTMLSpanElement>) => {
    if (!start.current) return;
    start.current = null;
    event.currentTarget.releasePointerCapture?.(event.pointerId);
    onDragChange(false);
  };
  const onKeyDown = (event: KeyboardEvent<HTMLSpanElement>) => {
    const step = event.shiftKey ? STEP_SHIFT : STEP;
    if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
      event.preventDefault();
      event.stopPropagation();
      const sign = event.key === "ArrowRight" ? 1 : -1;
      onResize(clamp(width + sign * step, min, max));
    } else if (event.key === "Enter" || event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      focusCell();
    }
  };
  return (
    <span
      role="separator"
      aria-orientation="vertical"
      aria-valuenow={width}
      aria-valuemin={min}
      aria-valuemax={max}
      aria-label={label}
      tabIndex={-1}
      data-slot="data-grid-resize-handle"
      data-dragging={flag(dragging)}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={end}
      onPointerCancel={end}
      onKeyDown={onKeyDown}
    >
      {dragging ? (
        <span data-slot="data-grid-resize-readout">{readout}</span>
      ) : null}
    </span>
  );
}

export function DataGrid<TRow extends { id: string }>(
  props: DataGridProps<TRow>,
) {
  const {
    variant = "selection",
    density = "comfortable",
    status = "ready",
    error,
    control,
    isChecked: isCheckedProp,
    onCheckedChange: onCheckedChangeProp,
    unavailable: unavailableProp,
    onCommit: onCommitProp,
    onCancel,
    selectionMode = "none",
    selected: selectedProp,
    defaultSelected,
    onSelectedChange,
    sort: sortProp,
    defaultSort,
    onSortChange,
    range: rangeProp,
    defaultRange,
    onRangeChange,
    columnVisibility: visibilityProp,
    defaultColumnVisibility,
    onColumnVisibilityChange,
    columnSizing: sizingProp,
    defaultColumnSizing,
    onColumnSizingChange,
    columnOrder: orderProp,
    defaultColumnOrder,
    onColumnOrderChange,
    virtualize = false,
    columns: columnsProp,
    rows: rowsProp,
    getRowLabel: getRowLabelProp,
    totalRowCount = null,
    renderNarrow,
    rangeMenu,
    toolbar,
    footer,
    messages: messagesProp,
    "aria-label": ariaLabel,
    "aria-labelledby": ariaLabelledBy,
    className,
    style,
    ref,
    ...rest
  } = props as unknown as DataGridLooseProps<TRow>;

  const isChecked = isCheckedProp as unknown as
    ((row: AnyRow, column: AnyColumn) => boolean) | undefined;
  const onCheckedChange = onCheckedChangeProp;
  const unavailable = unavailableProp as unknown as
    | ((row: AnyRow, column: AnyColumn) => { reason: ReactNode } | undefined)
    | undefined;
  const onCommit = onCommitProp;
  const columns = columnsProp as unknown as readonly AnyColumn[];
  const rows = rowsProp as unknown as readonly AnyRow[];
  const getRowLabel = getRowLabelProp as unknown as (row: AnyRow) => string;
  const defaultMessages = useGridMessages();
  const m = useMemo(
    () => ({ ...defaultMessages, ...messagesProp }),
    [defaultMessages, messagesProp],
  );
  const announce = useAnnounce();
  const uid = useId();
  const coarse = useCoarsePointer();
  const compact = density === "compact";
  const selectable = selectionMode === "multiple";
  const offset = selectable ? 1 : 0;

  if (import.meta.env.DEV) {
    if (variant === "matrix") {
      if (columns.length > MAX_MATRIX_COLUMNS || rows.length > MAX_MATRIX_ROWS)
        throw new Error(
          `A matrix DataGrid holds at most ${MAX_MATRIX_COLUMNS} columns and ${MAX_MATRIX_ROWS} rows (GRD-08); filter or page with keyset pagination.`,
        );
    }
    if (rows.length < MIN_ROWS || columns.length < MIN_COLUMNS)
      warnOnce(
        "data-grid-small",
        "A DataGrid under 6 rows or 3 columns is a Table (GRD-01).",
      );
    for (const c of columns) {
      if (c.sparkline && compact)
        throw new Error(
          `DataGrid column "${c.id}" declares a sparkline in a compact row (E-02); use density="comfortable".`,
        );
    }
  }

  // State (CC-22). The `name` values are developer-facing prop names used in warnings.
  /* eslint-disable lingui/no-unlocalized-strings */
  const [selected, setSelected] = useControllableState<readonly string[]>({
    value: selectedProp,
    defaultValue: defaultSelected,
    fallback: NONE,
    onChange: onSelectedChange,
    name: "DataGrid selected",
  });
  const [sort, setSort] = useControllableState<GridSort | null>({
    value: sortProp,
    defaultValue: defaultSort,
    fallback: null,
    onChange: onSortChange,
    name: "DataGrid sort",
  });
  const [range, setRange] = useControllableState<GridRange | null>({
    value: rangeProp,
    defaultValue: defaultRange,
    fallback: null,
    onChange: onRangeChange,
    name: "DataGrid range",
  });
  const defaultVis = useMemo(() => defaultVisibility(columns), [columns]);
  const [visibility, setVisibility] = useControllableState<
    Readonly<Record<string, boolean>>
  >({
    value: visibilityProp,
    defaultValue: defaultColumnVisibility,
    fallback: defaultVis,
    onChange: onColumnVisibilityChange,
    name: "DataGrid columnVisibility",
  });
  const [sizing, setSizing] = useControllableState<
    Readonly<Record<string, number>>
  >({
    value: sizingProp,
    defaultValue: defaultColumnSizing,
    fallback: NO_SIZES,
    onChange: onColumnSizingChange,
    name: "DataGrid columnSizing",
  });
  const [order, setOrder] = useControllableState<readonly string[]>({
    value: orderProp,
    defaultValue: defaultColumnOrder,
    fallback: NONE,
    onChange: onColumnOrderChange,
    name: "DataGrid columnOrder",
  });
  /* eslint-enable lingui/no-unlocalized-strings */

  // Container width (GRD-07): a behavior switch, there is no CSS-only fallback (CC-33).
  const rootRef = useRef<HTMLDivElement>(null);
  const mergedRoot = useMergedRef<HTMLDivElement>(rootRef, ref);
  const [width, setWidth] = useState<number | null>(null);
  useLayoutEffect(() => {
    const el = rootRef.current;
    if (!el) return;
    const initial = el.getBoundingClientRect().width;
    setWidth(initial > 0 ? initial : null);
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver((entries) => {
      const entry = entries[entries.length - 1];
      const w =
        entry?.contentBoxSize?.[0]?.inlineSize ??
        entry?.contentRect?.width ??
        0;
      setWidth(w > 0 ? w : null);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  const narrow = width !== null && width < NARROW_PX;
  const mid = width !== null && width >= NARROW_PX && width < FULL_PX;

  // Columns in order, then visibility, then the tier (P3 leaves the view under 960).
  const ordered = useMemo(() => orderColumns(columns, order), [columns, order]);
  const userVisible = useMemo(
    () => ordered.filter((c) => isColumnVisible(c, visibility)),
    [ordered, visibility],
  );
  const dataCols = useMemo(
    () => (mid ? userVisible.filter((c) => c.priority !== 3) : userVisible),
    [userVisible, mid],
  );
  const hiddenColumnCount = ordered.length - userVisible.length;
  const resizeOn =
    !coarse &&
    !narrow &&
    !(mid && dataCols.length + offset < MIN_RESIZE_COLUMNS);
  const reorderOn = !coarse;
  const colCount = dataCols.length + offset;
  const rowCount = rows.length + 1;

  // Reset compares with the column defaults (defaultVisible, columns order, column width), not with the initial state.
  const differsFromDefault =
    !sameVisibility(columns, visibility, defaultVis) ||
    order.join("\u0000") !== NONE.join("\u0000") ||
    Object.entries(sizing).some(
      ([id, w]) => columns.find((c) => c.id === id)?.width !== w,
    );

  const resetColumns = useCallback(() => {
    setVisibility(defaultVis);
    setOrder(NONE);
    setSizing(NO_SIZES);
  }, [setVisibility, setOrder, setSizing, defaultVis]);

  // The grid adds its own chooser above 8 available columns unless the consumer placed one.
  const [placed, setPlaced] = useState(0);
  const registerChooser = useCallback(() => {
    setPlaced((n) => n + 1);
    return () => setPlaced((n) => n - 1);
  }, []);
  const autoChooser = ordered.length > 8 && placed === 0;

  // Tracks.
  const minOf = useCallback(
    (c: AnyColumn) => minWidthOf(c, compact, coarse),
    [compact, coarse],
  );
  const tracks = useMemo(() => {
    const cells = dataCols.map((c) => trackOf(c, sizing[c.id], minOf(c)));
    const mins = dataCols.reduce(
      (sum, c) => sum + trackMin(c, sizing[c.id], minOf(c)),
      0,
    );
    return { template: cells.join(" "), min: mins };
  }, [dataCols, sizing, minOf]);

  // Measured widths feed aria-valuenow on separators.
  const bodyRef = useRef<HTMLDivElement>(null);
  const [bodyEl, setBodyEl] = useState<HTMLDivElement | null>(null);
  const setBody = useCallback((node: HTMLDivElement | null) => {
    bodyRef.current = node;
    setBodyEl(node);
  }, []);
  const [measured, setMeasured] =
    useState<Readonly<Record<string, number>>>(NO_SIZES);
  const [scrolled, setScrolled] = useState(false);
  useLayoutEffect(() => {
    const el = bodyRef.current;
    if (!el) return;
    const next: Record<string, number> = {};
    let changed = false;
    for (const c of dataCols) {
      const head = el.querySelector<HTMLElement>(
        `[data-slot="data-grid-head"][data-column-id="${escapeId(c.id)}"]`,
      );
      const w = head ? Math.round(head.getBoundingClientRect().width) : 0;
      if (w > 0) next[c.id] = w;
      if (measured[c.id] !== next[c.id]) changed = true;
    }
    if (changed) setMeasured(next);
  }, [dataCols, sizing, width, measured, selectable]);
  const widthOf = (c: AnyColumn) =>
    sizing[c.id] ?? measured[c.id] ?? c.width ?? minOf(c);

  // Selection.
  const pageIds = useMemo(() => rows.map((r) => r.id), [rows]);
  const selectedSet = useMemo(() => new Set(selected), [selected]);
  const selectedCount = pageIds.filter((id) => selectedSet.has(id)).length;
  const allSelected = pageIds.length > 0 && selectedCount === pageIds.length;
  const toggleRow = useCallback(
    (id: string, on: boolean) =>
      setSelected(
        on
          ? selectedSet.has(id)
            ? selected
            : [...selected, id]
          : selected.filter((x) => x !== id),
      ),
    [selected, selectedSet, setSelected],
  );
  const toggleAll = useCallback(
    (on: boolean) =>
      setSelected(
        on
          ? [...selected, ...pageIds.filter((id) => !selectedSet.has(id))]
          : selected.filter((id) => !pageIds.includes(id)),
      ),
    [selected, pageIds, selectedSet, setSelected],
  );

  // Status strip, mirrored to the live region (polite) on change.
  const strip =
    selectedCount > 0 || hiddenColumnCount > 0
      ? m.statusStrip(selectedCount, hiddenColumnCount)
      : "";
  const lastStrip = useRef(strip);
  useEffect(() => {
    if (lastStrip.current === strip) return;
    lastStrip.current = strip;
    if (strip) announce(strip, { key: "data-grid:status" });
  }, [strip, announce]);

  // Roving focus.
  const [active, setActive] = useState<Pos>({
    r: rows.length > 0 ? 1 : 0,
    c: 0,
  });
  const ar = clamp(active.r, 0, Math.max(0, rowCount - 1));
  const ac = clamp(active.c, 0, Math.max(0, colCount - 1));
  const wantFocus = useRef(0);
  const [, tick] = useState(0);
  const virtualHandle = useRef<VirtualHandle | null>(null);
  const [editing, setEditing] = useState<Pos | null>(null);

  const cellAt = useCallback(
    (r: number, c: number) =>
      bodyRef.current?.querySelector<HTMLElement>(
        `[data-r="${r}"][data-c="${c}"]`,
      ) ?? null,
    [],
  );
  const focusCell = useCallback(
    (r: number, c: number) => {
      const el = cellAt(r, c);
      if (!el) return false;
      (el.querySelector<HTMLElement>("[data-grid-control]") ?? el).focus();
      return true;
    },
    [cellAt],
  );
  const moveTo = useCallback(
    (r: number, c: number) => {
      const next = {
        r: clamp(r, 0, rowCount - 1),
        c: clamp(c, 0, colCount - 1),
      };
      setActive(next);
      wantFocus.current = 6;
      if (next.r > 0) virtualHandle.current?.scrollToIndex(next.r - 1);
    },
    [rowCount, colCount],
  );
  useLayoutEffect(() => {
    if (wantFocus.current <= 0) return;
    if (focusCell(ar, ac)) {
      wantFocus.current = 0;
    } else {
      wantFocus.current -= 1;
      requestAnimationFrame(() => tick((n) => n + 1));
    }
  });

  const pageStep = () => {
    const body = bodyRef.current;
    const first = body?.querySelector<HTMLElement>(
      '[data-slot="data-grid-row"]',
    );
    const h = first?.getBoundingClientRect().height ?? 0;
    const view = body?.clientHeight ?? 0;
    return h > 0 && view > 0
      ? Math.max(1, Math.floor(view / h) - 1)
      : FALLBACK_PAGE;
  };

  // Range (GRD-04: Shift+Arrow is the keyboard route of range drag).
  const rowIndexById = useMemo(
    () => new Map(rows.map((r, i) => [r.id, i])),
    [rows],
  );
  const colIndexById = useMemo(
    () => new Map(dataCols.map((c, i) => [c.id, i])),
    [dataCols],
  );
  const box = useMemo(() => {
    if (!range) return null;
    const r0 = rowIndexById.get(range.anchor.rowId);
    const r1 = rowIndexById.get(range.focus.rowId);
    const c0 = colIndexById.get(range.anchor.columnId);
    const c1 = colIndexById.get(range.focus.columnId);
    if (
      r0 === undefined ||
      r1 === undefined ||
      c0 === undefined ||
      c1 === undefined
    )
      return null;
    return {
      r0: Math.min(r0, r1),
      r1: Math.max(r0, r1),
      c0: Math.min(c0, c1),
      c1: Math.max(c0, c1),
    };
  }, [range, rowIndexById, colIndexById]);
  const inRange = (rowIdx: number, colIdx: number) =>
    box !== null &&
    rowIdx >= box.r0 &&
    rowIdx <= box.r1 &&
    colIdx >= box.c0 &&
    colIdx <= box.c1;
  const refAt = (r: number, c: number): GridCellRef | null => {
    const row = rows[r - 1];
    const col = dataCols[c - offset];
    return row && col ? { rowId: row.id, columnId: col.id } : null;
  };

  const startEdit = (r: number, c: number) => {
    const row = rows[r - 1];
    const col = dataCols[c - offset];
    if (!row || !col) return;
    if ((col.sensitivity ?? "none") !== "none") {
      (col as { onRequestEdit?: (row: AnyRow) => void }).onRequestEdit?.(row);
      return;
    }
    if (variant === "editable" && isEditable(col, c - offset))
      setEditing({ r, c });
  };
  const isEditable = (col: AnyColumn, dataIndex: number) =>
    variant === "editable" &&
    (col.sensitivity ?? "none") === "none" &&
    col.getValue !== undefined &&
    dataIndex > 0;

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (editing || event.defaultPrevented) return;
    const target = event.target as HTMLElement;
    const cellEl = target.closest<HTMLElement>("[data-r]");
    if (!cellEl) return;
    const r = Number(cellEl.dataset.r);
    const c = Number(cellEl.dataset.c);
    const onCell = target === cellEl;
    const mod = event.ctrlKey || event.metaKey;
    const go = (nr: number, nc: number) => {
      event.preventDefault();
      if (event.shiftKey && r > 0 && nr > 0 && nc >= offset && c >= offset) {
        const from = range?.anchor ?? refAt(r, c);
        const to = refAt(
          clamp(nr, 1, rowCount - 1),
          clamp(nc, offset, colCount - 1),
        );
        if (from && to) setRange({ anchor: from, focus: to });
      } else if (range) {
        setRange(null);
      }
      moveTo(nr, nc);
    };
    switch (event.key) {
      case "ArrowUp":
        return go(r - 1, c);
      case "ArrowDown":
        return go(r + 1, c);
      case "ArrowLeft":
        return go(r, c - 1);
      case "ArrowRight":
        return go(r, c + 1);
      case "Home":
        return go(mod ? 0 : r, 0);
      case "End":
        return go(mod ? rowCount - 1 : r, colCount - 1);
      case "PageUp":
        return go(r - pageStep(), c);
      case "PageDown":
        return go(r + pageStep(), c);
      case "a":
      case "A":
        if (mod && selectable) {
          event.preventDefault();
          toggleAll(true);
        }
        return;
      case " ":
        if (onCell && r > 0 && selectable && variant !== "matrix") {
          event.preventDefault();
          const row = rows[r - 1];
          if (row) toggleRow(row.id, !selectedSet.has(row.id));
        }
        return;
      case "Enter":
        if (r === 0) {
          const col = dataCols[c - offset];
          const handle = cellEl.querySelector<HTMLElement>(
            '[data-slot="data-grid-resize-handle"]',
          );
          if (col && handle && (!col.sortable || event.shiftKey || onCell)) {
            event.preventDefault();
            handle.focus();
          }
        } else if (onCell) {
          event.preventDefault();
          if (menuOpen && variant !== "editable")
            bodyRef.current?.parentElement?.ownerDocument
              .querySelector<HTMLElement>(
                '[data-slot="data-grid-range-menu"] :is(button, a[href], input, [tabindex]:not([tabindex="-1"]))',
              )
              ?.focus();
          else startEdit(r, c);
        }
        return;
      case "Escape":
        if (range) {
          event.preventDefault();
          setRange(null);
        }
        return;
      default:
    }
  };

  const onFocus = (event: React.FocusEvent<HTMLDivElement>) => {
    const el = (event.target as HTMLElement).closest<HTMLElement>("[data-r]");
    if (!el) return;
    const next = { r: Number(el.dataset.r), c: Number(el.dataset.c) };
    setActive((prev) => (prev.r === next.r && prev.c === next.c ? prev : next));
  };

  // Sorting, resizing, reordering.
  const activateSort = (id: string) =>
    setSort(
      sort?.key === id
        ? { key: id, direction: sort.direction === "asc" ? "desc" : "asc" }
        : { key: id, direction: "asc" },
    );
  const [dragging, setDragging] = useState<{
    id: string;
    width: number;
  } | null>(null);
  const resize = (id: string, next: number) => {
    setSizing({ ...sizing, [id]: next });
    setDragging((d) => (d && d.id === id ? { id, width: next } : d));
  };
  const dragId = useRef<string | null>(null);
  const reorder = (from: string, to: string) => {
    if (from === to) return;
    const ids = ordered.map((c) => c.id);
    const i = ids.indexOf(from);
    ids.splice(i, 1);
    ids.splice(ids.indexOf(to), 0, from);
    setOrder(ids);
  };

  // Matrix controls (GRD-09), promises block re-activation (CC-23).
  const [pending, setPending] = useState<ReadonlySet<string>>(new Set());
  const [, rethrow] = useState<undefined>();
  const settle = (key: string) =>
    setPending((prev) => {
      const next = new Set(prev);
      next.delete(key);
      return next;
    });
  const commitChecked = (
    cell: GridCellRef,
    on: boolean,
    swallow: boolean,
  ): void | Promise<void> => {
    const key = `${cell.rowId}\u0000${cell.columnId}`;
    if (pending.has(key)) return;
    const result = onCheckedChange?.(cell, on);
    if (!isThenable(result)) return;
    setPending((prev) => new Set(prev).add(key));
    const done = Promise.resolve(result).then(
      () => settle(key),
      (err: unknown) => {
        settle(key);
        if (!swallow)
          rethrow(() => {
            throw err;
          });
        else throw err;
      },
    );
    return swallow ? (done as Promise<void>) : undefined;
  };

  const renderMatrixControl = (
    row: AnyRow,
    col: AnyColumn,
    tabIndex: 0 | -1,
  ) => {
    const label = m.matrixCellLabel(getRowLabel(row), col.header);
    const cell = { rowId: row.id, columnId: col.id };
    const un = unavailable?.(row, col);
    const checked = isChecked?.(row, col) ?? false;
    if (control === "switch")
      return (
        <Switch
          aria-label={label}
          checked={checked}
          tabIndex={tabIndex}
          data-grid-control=""
          onCheckedChange={(on) => commitChecked(cell, on, true)}
          {...(un ? { unavailable: un } : {})}
        />
      );
    return (
      <Checkbox
        variant="selection"
        target={{ row: getRowLabel(row) }}
        aria-label={label}
        checked={checked}
        tabIndex={tabIndex}
        data-grid-control=""
        className="size-5 border-border-control"
        onCheckedChange={(on) => void commitChecked(cell, on, false)}
        {...(un ? { unavailable: un } : {})}
      />
    );
  };

  const renderContent = (row: AnyRow, col: AnyColumn): ReactNode => {
    if (variant === "matrix" && col !== dataCols[0]) {
      const un = unavailable?.(row, col);
      const label = m.matrixCellLabel(getRowLabel(row), col.header);
      // Outside the grid (narrow form) the control is a plain labelled control.
      return control === "switch" ? (
        <Switch
          aria-label={label}
          checked={isChecked?.(row, col) ?? false}
          onCheckedChange={(on) =>
            onCheckedChange?.({ rowId: row.id, columnId: col.id }, on)
          }
          {...(un ? { unavailable: un } : {})}
        />
      ) : (
        <Checkbox
          variant="selection"
          target={{ row: getRowLabel(row) }}
          aria-label={label}
          checked={isChecked?.(row, col) ?? false}
          onCheckedChange={(on) =>
            void onCheckedChange?.({ rowId: row.id, columnId: col.id }, on)
          }
          {...(un ? { unavailable: un } : {})}
        />
      );
    }
    if (col.renderCell) return col.renderCell(row, { readOnly: true });
    return <DefaultContent column={col} row={row} />;
  };

  // Loading, error, empty (CC-43).
  const loading = status === "loading";
  const { busy, showSkeleton } = useSkeleton({ loading });
  const noRows = rows.length === 0;

  // Virtualization.
  const virtual = virtualize !== false && !noRows;
  const [headH, setHeadH] = useState(0);
  useLayoutEffect(() => {
    if (!virtual) return;
    const h = bodyRef.current
      ?.querySelector<HTMLElement>('[data-slot="data-grid-header-row"]')
      ?.getBoundingClientRect().height;
    if (h && h !== headH) setHeadH(h);
  }, [virtual, headH, density, rows.length]);
  const rowEstimate = coarse ? 52 : compact ? 36 : 44;

  const ctx = useMemo<DataGridInternal>(
    () => ({
      columnVisibility: visibility,
      hiddenColumnCount,
      resetColumns,
      messages: m,
      columns: columns as unknown as DataGridInternal["columns"],
      order,
      differsFromDefault,
      setColumnVisibility: setVisibility,
      setColumnOrder: setOrder,
      registerChooser,
      announce: (message) =>
        announce(message, { key: "data-grid:column-order" }),
      focusActiveCell: () => {
        wantFocus.current = 6;
        tick((n) => n + 1);
      },
    }),
    [
      visibility,
      hiddenColumnCount,
      resetColumns,
      m,
      columns,
      order,
      differsFromDefault,
      setVisibility,
      setOrder,
      registerChooser,
      announce,
    ],
  );

  // A page change replaces the rows: focus returns to the same cell (roving state is positional).
  const hadFocus = useRef(false);
  useLayoutEffect(() => {
    const el = bodyRef.current;
    if (!el || !hadFocus.current) return;
    const current = document.activeElement;
    if (!current || current === document.body || !el.contains(current))
      focusCell(ar, ac);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only when the rows change
  }, [rows]);

  const rootProps = {
    ...rest,
    ref: mergedRoot,
    "data-slot": "data-grid",
    "data-variant": variant,
    "data-density": density,
    "data-loading": flag(busy),
    "data-selecting": flag(selectedCount > 0),
    className: cn(dataGridVariants({ variant, density }), className),
    style,
  };

  const toolbarNode =
    toolbar !== undefined && toolbar !== null ? toolbar : null;
  const toolbarSlot =
    toolbarNode !== null || autoChooser ? (
      <div data-slot="data-grid-toolbar" className={toolbarClasses}>
        {toolbarNode}
        {autoChooser ? <ChooserPopover /> : null}
      </div>
    ) : null;
  const footerSlot =
    footer !== undefined && footer !== null ? (
      <div data-slot="data-grid-footer">{footer}</div>
    ) : null;

  if (narrow) {
    const matrixNarrow =
      variant === "matrix" && renderNarrow
        ? renderNarrow({
            rows: rows as never,
            columns: dataCols as never,
            getRowLabel,
          })
        : null;
    return (
      <DataGridCtx value={ctx}>
        <div {...rootProps} data-narrow="">
          {toolbarSlot}
          {matrixNarrow ?? (
            <NarrowForm
              columns={dataCols}
              rows={rows}
              getRowLabel={getRowLabel}
              renderContent={renderContent}
              messages={m}
              status={status}
              error={error}
              ariaLabel={ariaLabel}
              ariaLabelledBy={ariaLabelledBy}
              density={density}
              sort={sort}
              onSortChange={setSort}
              selectionMode={selectionMode}
              selected={selected}
              onSelectedChange={setSelected}
              editor={
                variant === "editable" && onCommit
                  ? { onCommit, onCancel }
                  : undefined
              }
            />
          )}
          {footerSlot}
        </div>
      </DataGridCtx>
    );
  }

  const firstData = dataCols[0];
  const headerRow = (
    <div
      role="row"
      data-slot="data-grid-header-row"
      data-surface="subtle"
      aria-rowindex={virtual ? 1 : undefined}
    >
      {selectable ? (
        <div
          role="columnheader"
          data-slot="data-grid-select-cell"
          data-frozen=""
          data-r={0}
          data-c={0}
          aria-colindex={1}
          tabIndex={-1}
        >
          <Checkbox
            variant="selection"
            target="page"
            reveal="always"
            messages={{ selectAllLabel: m.selectAllLabel }}
            checked={
              allSelected ? true : selectedCount > 0 ? "indeterminate" : false
            }
            onCheckedChange={toggleAll}
            tabIndex={ar === 0 && ac === 0 ? 0 : -1}
            data-grid-control=""
          />
        </div>
      ) : null}
      {dataCols.map((c, i) => {
        const cIdx = i + offset;
        const sorted = sort?.key === c.id ? sort : null;
        const isActive = ar === 0 && ac === cIdx;
        const canResize = resizeOn && c.resizable !== false;
        const center = variant === "matrix" && i > 0;
        return (
          <div
            key={c.id}
            role="columnheader"
            data-slot="data-grid-head"
            data-column-id={c.id}
            data-r={0}
            data-c={cIdx}
            data-frozen={flag(i === 0)}
            data-frozen-last={flag(i === 0)}
            data-sorted={flag(sorted !== null)}
            data-align={
              c.kind === "numeric" ? "end" : center ? "center" : undefined
            }
            aria-colindex={ordered.indexOf(c) + 1 + offset}
            aria-labelledby={`${uid}-h-${c.id}`}
            aria-sort={
              sorted
                ? sorted.direction === "asc"
                  ? "ascending"
                  : "descending"
                : undefined
            }
            tabIndex={c.sortable ? -1 : isActive ? 0 : -1}
            draggable={reorderOn && ordered.length > 1 ? true : undefined}
            onDragStart={(e: DragEvent) => {
              dragId.current = c.id;
              if (e.dataTransfer) e.dataTransfer.effectAllowed = "move";
            }}
            onDragOver={(e: DragEvent) => {
              if (dragId.current) e.preventDefault();
            }}
            onDrop={(e: DragEvent) => {
              e.preventDefault();
              if (dragId.current) reorder(dragId.current, c.id);
              dragId.current = null;
            }}
          >
            {c.sortable ? (
              <button
                type="button"
                data-slot="data-grid-sort-button"
                data-grid-control=""
                data-sorted={flag(sorted !== null)}
                tabIndex={isActive ? 0 : -1}
                className={sortButtonClasses}
                onClick={() => activateSort(c.id)}
              >
                <span id={`${uid}-h-${c.id}`}>{c.header}</span>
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
              <span data-slot="data-grid-text" id={`${uid}-h-${c.id}`}>
                {c.header}
              </span>
            )}
            {canResize ? (
              <ResizeHandle
                column={c}
                width={widthOf(c)}
                min={minOf(c)}
                max={c.maxWidth ?? MAX_COL}
                dragging={dragging?.id === c.id}
                label={m.resizeLabel(c.header)}
                readout={m.resizeReadout(dragging?.width ?? widthOf(c))}
                onResize={(next) => resize(c.id, next)}
                onDragChange={(on) =>
                  setDragging(on ? { id: c.id, width: widthOf(c) } : null)
                }
                focusCell={() => focusCell(0, cIdx)}
              />
            ) : null}
          </div>
        );
      })}
    </div>
  );

  const renderRow = (
    rowIdx: number,
    measure?: (el: Element | null) => void,
  ) => {
    const row = rows[rowIdx];
    if (!row) return null;
    const r = rowIdx + 1;
    const isSel = selectable && selectedSet.has(row.id);
    const label = getRowLabel(row);
    return (
      <div
        key={row.id}
        ref={measure}
        role="row"
        data-slot="data-grid-row"
        data-index={rowIdx}
        data-row-id={row.id}
        data-selected={flag(isSel)}
        aria-selected={selectable ? isSel : undefined}
        aria-rowindex={virtual ? rowIdx + 2 : undefined}
      >
        {selectable ? (
          <div
            role="gridcell"
            data-slot="data-grid-select-cell"
            data-frozen=""
            data-r={r}
            data-c={0}
            aria-colindex={1}
            tabIndex={-1}
          >
            <Checkbox
              variant="selection"
              target={{ row: label }}
              reveal="always"
              messages={{ selectRowLabel: m.selectRowLabel }}
              checked={isSel}
              onCheckedChange={(on) => toggleRow(row.id, on)}
              tabIndex={ar === r && ac === 0 ? 0 : -1}
              data-grid-control=""
            />
          </div>
        ) : null}
        {dataCols.map((c, i) => {
          const cIdx = i + offset;
          const isActive = ar === r && ac === cIdx;
          const first = c === firstData;
          const matrixControl = variant === "matrix" && !first;
          const editable = isEditable(c, i);
          const isEditing = editing?.r === r && editing.c === cIdx;
          const cellKey = `${row.id}\u0000${c.id}`;
          const anchor =
            menuOpen &&
            range?.focus.rowId === row.id &&
            range.focus.columnId === c.id ? (
              <PopoverTrigger asChild>
                <span
                  aria-hidden="true"
                  data-slot="data-grid-range-anchor"
                  className="pointer-events-none absolute inset-0"
                />
              </PopoverTrigger>
            ) : null;
          const readOnly = variant === "matrix" ? first : !editable;
          const common = {
            "data-r": r,
            "data-c": cIdx,
            "data-column-id": c.id,
            "aria-colindex": ordered.indexOf(c) + 1 + offset,
            "aria-readonly": readOnly ? (true as const) : undefined,
            "data-readonly": flag(readOnly),
            "data-selected": flag(inRange(rowIdx, i)),
            "data-align":
              c.kind === "numeric"
                ? "end"
                : variant === "matrix" && !first
                  ? "center"
                  : undefined,
            "data-mono": flag(c.mono === true),
            "data-loading": flag(pending.has(cellKey)),
            tabIndex: matrixControl ? -1 : isActive ? 0 : -1,
          };
          if (first) {
            return (
              <div
                key={c.id}
                {...common}
                role="rowheader"
                data-slot="data-grid-row-header"
                data-frozen=""
                data-frozen-last=""
              >
                {anchor}
                {renderContent(row, c)}
              </div>
            );
          }
          return (
            <div
              key={c.id}
              {...common}
              role="gridcell"
              data-slot="data-grid-cell"
              data-editing={flag(isEditing)}
            >
              {anchor}
              {matrixControl ? (
                renderMatrixControl(row, c, isActive ? 0 : -1)
              ) : isEditing ? (
                <InlineEdit
                  label={m.editRowLabel(`${label}, ${c.header}`)}
                  editing
                  value={String(c.getValue?.(row) ?? "")}
                  inputRef={(el) => {
                    if (el && document.activeElement !== el) {
                      el.focus();
                      el.select();
                    }
                  }}
                  onEditingChange={(on) => {
                    if (!on) {
                      setEditing(null);
                      wantFocus.current = 6;
                    }
                  }}
                  onCommit={(value) =>
                    onCommit?.({ rowId: row.id, columnId: c.id }, value)
                  }
                  onCancel={onCancel}
                />
              ) : (
                renderContent(row, c)
              )}
            </div>
          );
        })}
      </div>
    );
  };

  const colSpan = Math.max(1, colCount);
  const region = (slot: string, content: ReactNode) => (
    <div role="row" data-slot={slot}>
      <div role="gridcell" aria-colspan={colSpan} data-slot="data-grid-region">
        {content}
      </div>
    </div>
  );

  const ariaRowCount = totalRowCount === null ? -1 : totalRowCount + 1;
  const bodyStyle = {
    "--x-data-grid-cols": `${selectable ? "var(--x-data-grid-sel-w) " : ""}${tracks.template}`,
    "--x-data-grid-min": `calc(${selectable ? "var(--x-data-grid-sel-w)" : "0px"} + ${tracks.min}px)`,
    "--x-data-grid-frozen-left": selectable
      ? "var(--x-data-grid-sel-w)"
      : "0px",
  } as CSSProperties;

  const menuOpen = rangeMenu !== undefined && range !== null && box !== null;
  const gridBody = (
    <div
      ref={setBody}
      role="grid"
      data-slot="data-grid-body"
      data-virtual={flag(virtual)}
      data-scrolled={flag(scrolled)}
      aria-label={ariaLabel}
      aria-labelledby={ariaLabelledBy}
      aria-rowcount={ariaRowCount}
      aria-colcount={ordered.length + offset}
      aria-multiselectable={selectable ? true : undefined}
      aria-busy={busy ? true : undefined}
      style={bodyStyle}
      onKeyDown={onKeyDown}
      onFocus={(e) => {
        hadFocus.current = true;
        onFocus(e);
      }}
      onBlur={(e) => {
        if (
          e.relatedTarget instanceof Node &&
          !e.currentTarget.contains(e.relatedTarget)
        )
          hadFocus.current = false;
      }}
      onScroll={(e) => setScrolled(e.currentTarget.scrollLeft > 0)}
    >
      {headerRow}
      {status === "error" && error
        ? region(
            "data-grid-error",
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
        ? Array.from({ length: SKELETON_ROWS }, (_, i) => (
            <div
              key={i}
              role="row"
              aria-hidden="true"
              data-slot="data-grid-row"
              data-skeleton=""
            >
              {selectable ? <div data-slot="data-grid-select-cell" /> : null}
              {dataCols.map((c) => (
                <div key={c.id} data-slot="data-grid-cell">
                  <Skeleton className="w-[70%]" />
                </div>
              ))}
            </div>
          ))
        : null}
      {!loading && noRows && status !== "error"
        ? region(
            "data-grid-empty",
            <EmptyState
              variant="all-clear"
              icon="cube"
              title={m.emptyLabel}
              description={m.emptyDescription}
              className="min-h-0 rounded-none border-0"
            />,
          )
        : null}
      {noRows ? null : virtual ? (
        <Suspense fallback={null}>
          <VirtualRows
            count={rows.length}
            scrollEl={bodyEl}
            estimate={rowEstimate}
            overscan={
              virtualize
                ? (virtualize.overscan ?? DEFAULT_OVERSCAN)
                : DEFAULT_OVERSCAN
            }
            margin={headH}
            handleRef={virtualHandle}
            renderAt={(index, measure) => renderRow(index, measure)}
          />
        </Suspense>
      ) : (
        rows.map((_, i) => renderRow(i))
      )}
    </div>
  );

  return (
    <DataGridCtx value={ctx}>
      <div {...rootProps}>
        {toolbarSlot}
        {rangeMenu ? (
          <Popover open={menuOpen}>
            {gridBody}
            {menuOpen && range ? (
              <PopoverContent
                aria-label={m.rangeMenuLabel}
                onOpenAutoFocus={(e) => e.preventDefault()}
                onCloseAutoFocus={(e) => e.preventDefault()}
                onFocusOutside={(e) => e.preventDefault()}
                onInteractOutside={(e) => e.preventDefault()}
                onEscapeKeyDown={(e) => {
                  e.preventDefault();
                  setRange(null);
                  focusCell(ar, ac);
                }}
              >
                <div data-slot="data-grid-range-menu">{rangeMenu(range)}</div>
              </PopoverContent>
            ) : null}
          </Popover>
        ) : (
          gridBody
        )}
        {strip ? (
          <div data-slot="data-grid-status" className={statusClasses}>
            {strip}
          </div>
        ) : null}
        {footerSlot}
      </div>
    </DataGridCtx>
  );
}
