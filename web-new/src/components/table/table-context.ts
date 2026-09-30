import { createContext, use } from "react";

import type { TableMessages } from "./table.messages";
import type { TableColumnAny, TableContext } from "./table.types";

export type TableInternal = TableContext & {
  messages: TableMessages;
  columns: readonly TableColumnAny[];
  setColumnVisibility: (visibility: Readonly<Record<string, boolean>>) => void;
};

export const TableCtx = createContext<TableInternal | null>(null);

export function useTable(): TableContext {
  const ctx = use(TableCtx);
  if (!ctx) throw new Error("useTable() must be called inside a <Table>.");
  return ctx;
}

export function useTableInternal(part: string): TableInternal {
  const ctx = use(TableCtx);
  if (!ctx) throw new Error(`<${part}> must be rendered inside a <Table>.`);
  return ctx;
}
