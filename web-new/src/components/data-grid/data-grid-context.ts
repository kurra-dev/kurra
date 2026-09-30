import { createContext, use } from "react";

import type { GridMessages } from "./data-grid.messages";
import type { DataGridContext, GridColumn } from "./data-grid.types";

export type DataGridInternal = DataGridContext & {
  messages: GridMessages;
  columns: readonly GridColumn<never>[];
  order: readonly string[];
  differsFromDefault: boolean;
  setColumnVisibility: (v: Readonly<Record<string, boolean>>) => void;
  setColumnOrder: (order: readonly string[]) => void;
  /** A consumer-placed chooser registers so the grid does not add its own (GRD-05). */
  registerChooser: () => () => void;
  announce: (message: string) => void;
  /** Puts focus back on the active cell (after the chooser closes, GRD focus behavior). */
  focusActiveCell: () => void;
};

export const DataGridCtx = createContext<DataGridInternal | null>(null);

export function useDataGrid(): DataGridContext {
  const ctx = use(DataGridCtx);
  if (!ctx)
    throw new Error("useDataGrid() must be called inside a <DataGrid>.");
  return ctx;
}

export function useDataGridInternal(part: string): DataGridInternal {
  const ctx = use(DataGridCtx);
  if (!ctx) throw new Error(`<${part}> must be rendered inside a <DataGrid>.`);
  return ctx;
}
