import { expect } from "vitest";

/**
 * Every column of a rendered table can be sorted from its header: each header has a sort button, except the actions
 * column, which has nothing to sort. Names the headers that do not, so a new column added without `sortable` fails here.
 */
export function expectEveryColumnSortable(table: HTMLElement) {
  const heads = [
    ...table.querySelectorAll<HTMLElement>('[data-slot="table-head"]'),
  ];
  expect(heads.length, "the table has column headers").toBeGreaterThan(0);
  const missing = heads
    .filter((h) => h.dataset.kind !== "actions")
    .filter((h) => !h.querySelector('[data-slot="table-sort-button"]'))
    .map((h) => h.textContent?.trim() || h.dataset.kind || "unnamed");
  expect(missing, "columns with no sort button").toEqual([]);
}
