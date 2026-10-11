import { describe, expect, it } from "vitest";
import { screen } from "@testing-library/react";

import { renderWithProviders } from "@/test/render";
import { untranslatedText } from "@/test/pseudo";

import { DataGrid, DataGridColumnChooser, type GridColumn } from "./index";

type Row = { id: string; name: string };

const columns: GridColumn<Row>[] = [
  { id: "name", header: "Name", priority: 1, getValue: (r) => r.name },
  { id: "a", header: "Alpha", priority: 2, getValue: () => "x" },
  { id: "b", header: "Beta", priority: 2, getValue: () => "y" },
];

const rows: Row[] = Array.from({ length: 6 }, (_, i) => ({
  id: `r${i}`,
  name: `row-${i}`,
}));

const allow = [/^row-\d/, /^Name$/, /^Alpha$/, /^Beta$/, /^Activity$/];

describe("data grid under the pseudo-locale", () => {
  it("renders the grid, status line and column chooser from the catalog", async () => {
    const { container, user } = renderWithProviders(
      <DataGrid<Row>
        aria-label="Activity"
        columns={columns}
        rows={rows}
        getRowLabel={(r) => r.name}
        selectionMode="multiple"
        defaultSelected={["r0", "r1"]}
        defaultColumnVisibility={{ b: false }}
        toolbar={<DataGridColumnChooser />}
      />,
      { locale: "en-XA" },
    );
    await screen.findByRole("grid");
    expect(untranslatedText(container, { allow })).toEqual([]);

    await user.click(screen.getAllByRole("button")[0] as HTMLElement);
    expect(untranslatedText(document.body, { allow })).toEqual([]);
  });

  it("renders the empty state from the catalog", async () => {
    const { container } = renderWithProviders(
      <DataGrid<Row>
        aria-label="Activity"
        columns={columns}
        rows={[]}
        getRowLabel={(r) => r.name}
      />,
      { locale: "en-XA" },
    );
    await screen.findByRole("grid");
    expect(untranslatedText(container, { allow })).toEqual([]);
  });
});
