import type { GridColumn } from "./data-grid.types";

export type AnyRow = { id: string };
export type AnyColumn = GridColumn<AnyRow>;

export const MIN_COL_COMPACT = 80;
export const MIN_COL_COMFORTABLE = 96;
export const MAX_COL = 800;
export const FULL_PX = 960;
export const NARROW_PX = 720;
export const MIN_RESIZE_COLUMNS = 4;

export function orderColumns(
  columns: readonly AnyColumn[],
  order: readonly string[],
): AnyColumn[] {
  const byId = new Map(columns.map((c) => [c.id, c]));
  const out: AnyColumn[] = [];
  for (const id of order) {
    const c = byId.get(id);
    if (c) {
      out.push(c);
      byId.delete(id);
    }
  }
  for (const c of columns) if (byId.has(c.id)) out.push(c);
  return out;
}

export function defaultVisibility(
  columns: readonly AnyColumn[],
): Readonly<Record<string, boolean>> {
  const out: Record<string, boolean> = {};
  for (const c of columns) if (c.defaultVisible === false) out[c.id] = false;
  return out;
}

export function isColumnVisible(
  c: AnyColumn,
  visibility: Readonly<Record<string, boolean>>,
): boolean {
  if (c.priority === 1) return true;
  return visibility[c.id] ?? c.defaultVisible !== false;
}

export function sameVisibility(
  columns: readonly AnyColumn[],
  a: Readonly<Record<string, boolean>>,
  b: Readonly<Record<string, boolean>>,
): boolean {
  return columns.every((c) => isColumnVisible(c, a) === isColumnVisible(c, b));
}

export function minWidthOf(c: AnyColumn, compact: boolean, coarse: boolean) {
  return (
    c.minWidth ??
    (compact && !coarse ? MIN_COL_COMPACT : MIN_COL_COMFORTABLE)
  );
}

export function trackOf(
  c: AnyColumn,
  size: number | undefined,
  minWidth: number,
): string {
  if (size !== undefined) return `${size}px`;
  if (c.width !== undefined)
    return c.maxWidth !== undefined
      ? `minmax(${c.width}px, ${c.maxWidth}px)`
      : `${c.width}px`;
  return `minmax(${minWidth}px, 1fr)`;
}

export function trackMin(
  c: AnyColumn,
  size: number | undefined,
  minWidth: number,
): number {
  return size ?? c.width ?? minWidth;
}

export const clamp = (n: number, lo: number, hi: number) =>
  Math.min(hi, Math.max(lo, n));

export const isThenable = (v: unknown): v is PromiseLike<void> =>
  typeof v === "object" &&
  v !== null &&
  typeof (v as { then?: unknown }).then === "function";
