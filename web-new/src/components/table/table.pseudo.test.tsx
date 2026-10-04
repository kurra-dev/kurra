import { describe, expect, it } from "vitest";
import { screen } from "@testing-library/react";

import { renderWithProviders } from "@/test/render";
import { untranslatedText } from "@/test/pseudo";

import {
  Table,
  TableColumnChooser,
  TableSelectToggle,
  TableSortMenu,
  type TableColumn,
} from "./index";

type Row = { id: string; name: string; size: number | null };

const rows: Row[] = [
  { id: "a", name: "lodash-es", size: 1024 },
  { id: "b", name: "requests", size: null },
];

const columns: TableColumn<Row>[] = [
  {
    id: "name",
    header: "Package",
    priority: 1,
    identity: true,
    sortable: true,
    cell: (r) => r.name,
  },
  { id: "size", header: "Size", priority: 2, cell: (r) => r.size },
  { id: "license", header: "License", priority: 3, cell: () => "MIT" },
];

const allow = [
  /^lodash-es/,
  /^requests/,
  /^Packages$/,
  /^Package$/,
  /^Size$/,
  /^License$/,
];

describe("table under the pseudo-locale", () => {
  it("renders rows, selection, details and the toolbar controls from the catalog", async () => {
    const { container, user } = renderWithProviders(
      <Table<Row>
        aria-label="Packages"
        columns={columns}
        rows={rows}
        getRowLabel={(r) => r.name}
        selectionMode="multiple"
        defaultSelected={["a"]}
        renderDetail={(r) => <span>{r.id}</span>}
        toolbar={
          <>
            <TableSortMenu />
            <TableSelectToggle />
            <TableColumnChooser />
          </>
        }
      />,
      { locale: "en-XA" },
    );
    await screen.findByRole("table");
    expect(untranslatedText(container, { allow })).toEqual([]);

    await user.click(screen.getAllByRole("button")[0] as HTMLElement);
    expect(untranslatedText(document.body, { allow })).toEqual([]);
  });

  it("renders the filtered empty state and the error alert from the catalog", async () => {
    const { container } = renderWithProviders(
      <Table<Row>
        aria-label="Packages"
        columns={columns}
        rows={[]}
        getRowLabel={(r) => r.name}
        empty={{
          variant: "no-match",
          title: "ƒïłťéŕś",
          activeFilterCount: 2,
          onClearFilters: () => undefined,
        }}
      />,
      { locale: "en-XA" },
    );
    await screen.findByRole("table");
    expect(untranslatedText(container, { allow })).toEqual([]);
  });
});
