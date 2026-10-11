import type { SortValue, TableSort } from "./table.types";

const text = new Intl.Collator(undefined, {
  numeric: true,
  sensitivity: "base",
});

const isEmpty = (v: SortValue) =>
  v === null ||
  v === undefined ||
  v === "" ||
  (typeof v === "number" && Number.isNaN(v)) ||
  (v instanceof Date && Number.isNaN(v.getTime()));

const asNumber = (v: Exclude<SortValue, null | undefined | string>) =>
  v instanceof Date ? v.getTime() : Number(v);

function compare(a: SortValue, b: SortValue): number {
  if (typeof a === "string" || typeof b === "string")
    return text.compare(String(a), String(b));
  return asNumber(a as never) - asNumber(b as never);
}

/**
 * The rows ordered by one column's `sortValue`. Stable, so equal rows keep the order they came in; empty values come
 * last whichever way the column is sorted. A column without `sortValue` leaves the order alone.
 */
export function sortRows<TRow>(
  rows: readonly TRow[],
  sortValue: ((row: TRow) => SortValue) | undefined,
  sort: TableSort,
): readonly TRow[] {
  if (!sortValue) return rows;
  const sign = sort.direction === "asc" ? 1 : -1;
  return rows
    .map((row, at) => ({ row, at, value: sortValue(row) }))
    .sort((x, y) => {
      const xe = isEmpty(x.value);
      const ye = isEmpty(y.value);
      if (xe || ye) return xe === ye ? x.at - y.at : xe ? 1 : -1;
      return sign * compare(x.value, y.value) || x.at - y.at;
    })
    .map((x) => x.row);
}
