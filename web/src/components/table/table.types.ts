import type { ComponentProps, KeyboardEvent, ReactNode } from "react";
import type { VariantProps } from "class-variance-authority";

import type { EmptyStateAction } from "@/components/empty-state";

import type { TableMessages } from "./table.messages";
import type { tableVariants } from "./table.variants";

export type TableVariant = "ledger" | "registry";
export type TablePriority = 1 | 2 | 3;
export type SortDirection = "asc" | "desc";
export type TableSort = { key: string; direction: SortDirection };
export type TablePageSize = 25 | 50 | 100;
/** What a column sorts by: text, a number, a date, a flag or nothing (empty values always sort last). */
export type SortValue = string | number | boolean | Date | null | undefined;

export type TableColumnBase<TRow> = {
  id: string;
  header: string;
  cell: (row: TRow) => ReactNode;
  sortable?: boolean;
  /** With `clientSort` on the table: the value this column sorts by. */
  sortValue?: (row: TRow) => SortValue;
  width?: number;
  minWidth?: number;
  identity?: boolean;
  sparkline?: boolean;
};

type Hideable =
  | { priority: 1 | 2; hiddenByDefault?: never }
  | { priority: 3; hiddenByDefault?: boolean };

export type TableColumn<TRow> = TableColumnBase<TRow> &
  (
    | (Hideable & {
        kind?: "text";
        mono?: boolean;
        truncate?: "end" | "middle";
      })
    | (Hideable & { kind: "numeric" })
    | {
        kind: "status";
        priority: 1;
        statusLabel: (row: TRow) => string;
        hiddenByDefault?: never;
      }
    | {
        kind: "actions";
        priority: 1;
        sortable?: never;
        hiddenByDefault?: never;
      }
  );

export type TableStatus =
  | { status?: "ready" | "loading"; error?: never }
  | { status: "error"; error: { message: ReactNode; onRetry?: () => void } };

export type TableEmpty =
  | {
      variant: "no-data";
      title: string;
      description: string;
      action?: EmptyStateAction;
    }
  | {
      variant: "no-match";
      title: string;
      activeFilterCount: number;
      onClearFilters: () => void;
    };

export type TableName =
  | {
      caption: string;
      "aria-label"?: never;
      "aria-labelledby"?: never;
    }
  | {
      caption?: never;
      "aria-label": string;
      "aria-labelledby"?: never;
    }
  | {
      caption?: never;
      "aria-label"?: never;
      "aria-labelledby": string;
    };

export type TablePagination = {
  cursor: string | null;
  previousCursor: string | null;
  nextCursor: string | null;
  onCursorChange: (cursor: string | null) => void;
  pageSize: TablePageSize;
  onPageSizeChange: (size: TablePageSize) => void;
};

export type TableVariants = VariantProps<typeof tableVariants>;

type TableSelectionProps =
  | {
      selectionMode?: "none";
      selected?: never;
      defaultSelected?: never;
      onSelectedChange?: never;
    }
  | {
      selectionMode: "single" | "multiple";
      selected?: readonly string[];
      defaultSelected?: readonly string[];
      onSelectedChange?: (ids: readonly string[]) => void;
    };

export type TableBaseProps<TRow extends { id: string }> = Omit<
  ComponentProps<"div">,
  "children" | "role" | "onSelect"
> & {
  columns: readonly TableColumn<TRow>[];
  rows: readonly TRow[];
  getRowLabel: (row: TRow) => string;
  renderDetail?: (row: TRow) => ReactNode;
  /** With `renderDetail`: whether this row has a detail to open. Every row does when this is left off. */
  canExpand?: (row: TRow) => boolean;
  /**
   * When the row detail toggle shows. `auto`: always on a ledger, only below 960px (where columns fold into the detail)
   * on a registry table. `always`: at every width, for a registry table whose rows have no page of their own and whose
   * detail holds facts the columns don't.
   */
  detailToggle?: "auto" | "always";
  empty?: TableEmpty;
  refreshing?: boolean;
  /** Skeleton row count; default `min(pageSize, 8)` (TBL-17). */
  skeletonRows?: number;
  /**
   * Sort the rows given here when a sortable column's header is used, by that column's `sortValue`. For a list held in
   * memory; leave it off when the server decides the order (the caller then sorts, through `sort` and `onSortChange`).
   */
  clientSort?: boolean;
  sort?: TableSort | null;
  defaultSort?: TableSort | null;
  onSortChange?: (sort: TableSort | null) => void;
  expanded?: readonly string[];
  defaultExpanded?: readonly string[];
  onExpandedChange?: (ids: readonly string[]) => void;
  columnVisibility?: Readonly<Record<string, boolean>>;
  defaultColumnVisibility?: Readonly<Record<string, boolean>>;
  onColumnVisibilityChange?: (
    visibility: Readonly<Record<string, boolean>>,
  ) => void;
  pageSize?: TablePageSize;
  defaultPageSize?: TablePageSize;
  onPageSizeChange?: (size: TablePageSize) => void;
  cursor?: string | null;
  previousCursor?: string | null;
  nextCursor?: string | null;
  onCursorChange?: (cursor: string | null) => void;
  rowShortcuts?: boolean;
  virtualize?: boolean | "auto";
  scroll?: "page" | "self";
  /** The column header pins to the top of its scroller while its rows scroll. Default on; off keeps it where the table puts it. */
  stickyHeader?: boolean;
  toolbar?: ReactNode;
  bulkBar?: ReactNode;
  footer?: ReactNode;
  onRowActivate?: (row: TRow) => void;
  onRowKeyDown?: (event: KeyboardEvent<HTMLElement>, row: TRow) => void;
  messages?: Partial<TableMessages>;
};

export type TableProps<TRow extends { id: string }> = TableBaseProps<TRow> &
  TableVariants &
  TableStatus &
  TableName &
  TableSelectionProps;

/** The loosened shape the implementation destructures (the unions are checked at the call site). */
export type TableLooseProps<TRow extends { id: string }> =
  TableBaseProps<TRow> &
    TableVariants & {
      status?: "ready" | "loading" | "error";
      error?: { message: ReactNode; onRetry?: () => void };
      caption?: string;
      "aria-label"?: string;
      "aria-labelledby"?: string;
      selectionMode?: "none" | "single" | "multiple";
      selected?: readonly string[];
      defaultSelected?: readonly string[];
      onSelectedChange?: (ids: readonly string[]) => void;
    };

export type TableContext = {
  selected: readonly string[];
  selectedCount: number;
  pageFullySelected: boolean;
  clearSelection: () => void;
  selecting: boolean;
  setSelecting: (selecting: boolean) => void;
  sort: TableSort | null;
  setSort: (sort: TableSort | null) => void;
  sortableColumns: readonly { id: string; header: string }[];
  columnVisibility: Readonly<Record<string, boolean>>;
  refreshing: boolean;
  pagination: TablePagination;
};

export type TableColumnAny = TableColumn<never>;
