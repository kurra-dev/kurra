import type { ComponentProps, ReactNode } from "react";

import type { FilterBulkMessages } from "./filter-bulk.messages";

export type BulkSelection =
  | { mode: "ids"; ids: readonly string[] }
  | { mode: "all-matching"; total: number };

export type FilterBulkAction = {
  id: string;
  label: string;
  doneLabel: string;
  alreadyLabel: string;
  variant: "secondary" | "danger";
  pinned?: boolean;
  effect: ReactNode;
  /** Always confirm, whatever the count (an action that takes a reason in `confirmFields`). */
  confirm?: boolean;
};

export type BulkResult =
  | {
      status: "applied";
      changed: number;
      skipped: number;
      undo: () => Promise<void>;
    }
  | { status: "unchanged"; skipped: number }
  | {
      status: "failed";
      changed: number;
      failedIds: readonly string[];
      error: ReactNode;
      undo?: () => Promise<void>;
    };

type FilterTuple =
  | readonly []
  | readonly [ReactNode]
  | readonly [ReactNode, ReactNode]
  | readonly [ReactNode, ReactNode, ReactNode]
  | readonly [ReactNode, ReactNode, ReactNode, ReactNode];

export type FilterBulkTableProps = {
  ref: (el: HTMLElement | null) => void;
  selectionMode: "multiple";
  selected: readonly string[];
  onSelectedChange: (ids: readonly string[]) => void;
  status: "ready" | "loading" | "error";
  "data-loading"?: "";
};

export type FilterBulkProps = ComponentProps<"div"> & {
  selection?: BulkSelection;
  defaultSelection?: BulkSelection;
  onSelectionChange?: (selection: BulkSelection) => void;
  status?: "ready" | "loading" | "error";
  pageIds: readonly string[];
  total: number;
  resetKey: string;
  actions: readonly FilterBulkAction[];
  perform: (
    action: FilterBulkAction,
    selection: BulkSelection,
  ) => Promise<BulkResult>;
  onUndone?: (action: FilterBulkAction) => void;
  onError?: (error: unknown) => void;
  unavailable?: { reason: ReactNode };
  confirmThreshold?: number;
  /** Extra input(s) in an action's confirmation (a reason, say); the caller keeps their value for `perform`. */
  confirmFields?: (action: FilterBulkAction) => ReactNode;
  itemNoun: { one: string; other: string };
  filtersSummary: ReactNode;
  messages?: Partial<FilterBulkMessages>;
};

export type FilterBulkToolbarProps = {
  /** The "N versions" text at the toolbar's end; false when the page shows its counts elsewhere. Default true. */
  showResultCount?: boolean;
  search: ReactNode;
  filters?: FilterTuple;
  moreFilters?: ReactNode;
  sort?: ReactNode;
  activeFilters?: readonly {
    id: string;
    label: string;
    onRemove: () => void;
  }[];
  onClearFilters?: () => void;
} & Omit<ComponentProps<"div">, "children">;

export type FilterBulkTablePartProps = {
  children: (t: FilterBulkTableProps) => ReactNode;
} & Omit<ComponentProps<"div">, "children">;
