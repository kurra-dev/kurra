import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderWithProviders } from "@/test/render";

import { Table } from "./table";
import { sortRows } from "./table-sort";
import type { TableColumn } from "./table.types";

interface Row {
  id: string;
  name: string | null;
  size: number | null;
  when: string | null;
}

const rows: Row[] = [
  { id: "a", name: "pull-10", size: 30, when: "2026-10-03T00:00:00Z" },
  { id: "b", name: "pull-2", size: null, when: null },
  { id: "c", name: "Alpha", size: 5, when: "2026-10-01T00:00:00Z" },
  { id: "d", name: null, size: 5, when: "2026-10-02T00:00:00Z" },
];

const ids = (list: readonly Row[]) => list.map((r) => r.id).join("");

describe("sortRows", () => {
  it("orders text naturally and without regard to case", () => {
    expect(
      ids(sortRows(rows, (r) => r.name, { key: "name", direction: "asc" })),
    ).toBe("cbad");
  });

  it("orders numbers and dates, and reverses them", () => {
    expect(
      ids(sortRows(rows, (r) => r.size, { key: "size", direction: "asc" })),
    ).toBe("cdab");
    expect(
      ids(sortRows(rows, (r) => r.size, { key: "size", direction: "desc" })),
    ).toBe("acdb");
    expect(
      ids(
        sortRows(rows, (r) => (r.when ? new Date(r.when) : null), {
          key: "when",
          direction: "desc",
        }),
      ),
    ).toBe("adcb");
  });

  it("puts empty values last whichever way it sorts, and keeps ties in their order", () => {
    // c and d tie on size 5: c stays before d in both directions.
    const asc = sortRows(rows, (r) => r.size, {
      key: "size",
      direction: "asc",
    });
    const desc = sortRows(rows, (r) => r.size, {
      key: "size",
      direction: "desc",
    });
    expect(asc.at(-1)?.id).toBe("b");
    expect(desc.at(-1)?.id).toBe("b");
    expect(ids(asc).indexOf("c")).toBeLessThan(ids(asc).indexOf("d"));
    expect(ids(desc).indexOf("c")).toBeLessThan(ids(desc).indexOf("d"));
  });

  it("leaves the order alone for a column with no sortValue", () => {
    expect(ids(sortRows(rows, undefined, { key: "x", direction: "asc" }))).toBe(
      "abcd",
    );
  });
});

const columns: TableColumn<Row>[] = [
  {
    id: "name",
    header: "Name",
    priority: 1,
    identity: true,
    sortable: true,
    sortValue: (r) => r.name,
    cell: (r) => r.name ?? "none",
  },
  {
    id: "size",
    header: "Size",
    priority: 1,
    kind: "numeric",
    sortable: true,
    sortValue: (r) => r.size,
    cell: (r) => String(r.size ?? "none"),
  },
];

const shown = () =>
  screen
    .getAllByRole("row")
    .filter((r) => r.getAttribute("data-slot") === "table-row")
    .map((r) => r.getAttribute("data-row-id"))
    .join("");

describe("Table clientSort", () => {
  it("sorts the rows by a header, then reverses, then returns to the given order", async () => {
    const { user } = renderWithProviders(
      <Table<Row>
        aria-label="Things"
        stickyHeader={false}
        clientSort
        columns={columns}
        rows={rows}
        getRowLabel={(r) => r.name ?? r.id}
      />,
    );
    expect(shown()).toBe("abcd");
    const header = screen.getByRole("button", { name: "Size" });
    await user.click(header);
    expect(shown()).toBe("cdab");
    await user.click(header);
    expect(shown()).toBe("acdb");
  });

  it("does not reorder rows when the caller sorts (no clientSort)", async () => {
    const { user } = renderWithProviders(
      <Table<Row>
        aria-label="Things"
        stickyHeader={false}
        columns={columns}
        rows={rows}
        getRowLabel={(r) => r.name ?? r.id}
      />,
    );
    await user.click(screen.getByRole("button", { name: "Size" }));
    expect(shown()).toBe("abcd");
  });
});
