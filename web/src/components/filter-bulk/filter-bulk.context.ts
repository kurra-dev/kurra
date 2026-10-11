import { createContext, useContext } from "react";

import type { FilterBulkMessages } from "./filter-bulk.messages";
import type {
  BulkSelection,
  FilterBulkAction,
  FilterBulkTableProps,
} from "./filter-bulk.types";
import type { ReactNode } from "react";

export type FilterBulkInternal = {
  selection: BulkSelection;
  count: number;
  applying: boolean;
  actionId: string | null;
  clear: () => void;
  docked: boolean;
  width: number | null;
  total: number;
  pageIds: readonly string[];
  itemNoun: { one: string; other: string };
  messages: FilterBulkMessages;
  actions: readonly FilterBulkAction[];
  unavailable: { reason: ReactNode } | undefined;
  run: (action: FilterBulkAction) => void;
  selectAllMatching: () => void;
  tableProps: FilterBulkTableProps;
  failed: { action: FilterBulkAction; count: number; error: ReactNode } | null;
  retry: () => void;
};

export const FilterBulkCtx = createContext<FilterBulkInternal | null>(null);

export function useFilterBulkInternal(part: string): FilterBulkInternal {
  const ctx = useContext(FilterBulkCtx);
  if (!ctx) throw new Error(`${part} must be used inside <FilterBulk>.`);
  return ctx;
}

/** Selection state of the nearest `FilterBulk` (public). */
export function useFilterBulk(): {
  selection: BulkSelection;
  count: number;
  applying: boolean;
  clear: () => void;
} {
  const { selection, count, applying, clear } =
    useFilterBulkInternal("useFilterBulk");
  return { selection, count, applying, clear };
}
