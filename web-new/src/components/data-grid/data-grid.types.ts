import type { ComponentProps, ReactNode } from "react";

import type { AccessibleName } from "@/lib/types";

import type { GridMessages } from "./data-grid.messages";

export type GridSort = { key: string; direction: "asc" | "desc" };
export type GridCellRef = { rowId: string; columnId: string };
export type GridRange = { anchor: GridCellRef; focus: GridCellRef };
export type GridDensity = "comfortable" | "compact";

type GridColumnBase<TRow> = {
  id: string;
  header: string;
  priority: 1 | 2 | 3;
  kind?: "text" | "numeric" | "status";
  /** Text in the monospace face (identifiers, timestamps). */
  mono?: boolean;
  /** A sparkline column: comfortable density only (E-02). */
  sparkline?: boolean;
  /** Fixed track in px; with `maxWidth` the track is `minmax(width, maxWidth)`. */
  width?: number;
  maxWidth?: number;
  minWidth?: number;
  sortable?: boolean;
  resizable?: boolean;
  defaultVisible?: boolean;
  getValue?: (row: TRow) => string | number | null;
  renderCell?: (row: TRow, ctx: { readOnly: boolean }) => ReactNode;
};

export type GridColumn<TRow> = GridColumnBase<TRow> &
  (
    | {
        sensitivity: "secret" | "verdict" | "confirmation";
        onRequestEdit?: (row: TRow) => void;
      }
    | { sensitivity?: "none" }
  );

export type GridStatus =
  | { status?: "ready"; error?: never }
  | { status: "loading"; error?: never }
  | { status: "error"; error: { message: ReactNode; onRetry?: () => void } };

export type GridNarrowContext<TRow> = {
  rows: readonly TRow[];
  columns: readonly GridColumn<TRow>[];
  getRowLabel: (row: TRow) => string;
};

type GridVariantProps<TRow> =
  | { variant?: "selection" }
  | {
      variant: "matrix";
      control: "switch" | "checkbox";
      isChecked: (row: TRow, column: GridColumn<TRow>) => boolean;
      onCheckedChange: (
        cell: GridCellRef,
        checked: boolean,
      ) => void | Promise<void>;
      unavailable?: (
        row: TRow,
        column: GridColumn<TRow>,
      ) => { reason: ReactNode } | undefined;
    }
  | {
      variant: "editable";
      onCommit: (cell: GridCellRef, value: string) => void | Promise<void>;
      onCancel?: () => void;
    };

export type DataGridProps<TRow extends { id: string }> = Omit<
  ComponentProps<"div">,
  "children" | "role" | "onSelect"
> &
  GridStatus &
  AccessibleName &
  GridVariantProps<TRow> & {
    density?: GridDensity;
    columns: readonly GridColumn<TRow>[];
    rows: readonly TRow[];
    getRowLabel: (row: TRow) => string;
    totalRowCount?: number | null;
    selectionMode?: "none" | "multiple";
    selected?: readonly string[];
    defaultSelected?: readonly string[];
    onSelectedChange?: (ids: readonly string[]) => void;
    sort?: GridSort | null;
    defaultSort?: GridSort | null;
    onSortChange?: (sort: GridSort | null) => void;
    range?: GridRange | null;
    defaultRange?: GridRange | null;
    onRangeChange?: (range: GridRange | null) => void;
    columnVisibility?: Readonly<Record<string, boolean>>;
    defaultColumnVisibility?: Readonly<Record<string, boolean>>;
    onColumnVisibilityChange?: (v: Readonly<Record<string, boolean>>) => void;
    columnSizing?: Readonly<Record<string, number>>;
    defaultColumnSizing?: Readonly<Record<string, number>>;
    onColumnSizingChange?: (s: Readonly<Record<string, number>>) => void;
    columnOrder?: readonly string[];
    defaultColumnOrder?: readonly string[];
    onColumnOrderChange?: (order: readonly string[]) => void;
    virtualize?: false | { overscan?: number };
    renderNarrow?: (ctx: GridNarrowContext<TRow>) => ReactNode;
    rangeMenu?: (range: GridRange) => ReactNode;
    toolbar?: ReactNode;
    footer?: ReactNode;
    messages?: Partial<GridMessages>;
  };

/** The loosened shape the implementation destructures (the unions are checked at the call site). */
export type DataGridLooseProps<TRow extends { id: string }> = Omit<
  DataGridProps<TRow>,
  | "variant"
  | "status"
  | "error"
  | "aria-label"
  | "aria-labelledby"
  | "control"
  | "isChecked"
  | "onCheckedChange"
  | "unavailable"
  | "onCommit"
  | "onCancel"
> & {
  variant?: "selection" | "matrix" | "editable";
  status?: "ready" | "loading" | "error";
  error?: { message: ReactNode; onRetry?: () => void };
  "aria-label"?: string;
  "aria-labelledby"?: string;
  control?: "switch" | "checkbox";
  isChecked?: (row: TRow, column: GridColumn<TRow>) => boolean;
  onCheckedChange?: (
    cell: GridCellRef,
    checked: boolean,
  ) => void | Promise<void>;
  unavailable?: (
    row: TRow,
    column: GridColumn<TRow>,
  ) => { reason: ReactNode } | undefined;
  onCommit?: (cell: GridCellRef, value: string) => void | Promise<void>;
  onCancel?: () => void;
};

export type DataGridContext = {
  columnVisibility: Readonly<Record<string, boolean>>;
  hiddenColumnCount: number;
  resetColumns: () => void;
};
