import { describe, expect, it } from "vitest";
import { cleanup, fireEvent, screen } from "@testing-library/react";

import { Table, type TableColumn } from "@/components/table";
import { untranslatedText } from "@/test/pseudo";
import { renderWithProviders } from "@/test/render";

import {
  FilterBulk,
  FilterBulkBar,
  FilterBulkTable,
  FilterBulkToolbar,
  type BulkResult,
  type FilterBulkAction,
} from "./index";

type Row = { id: string; name: string };
const rows: Row[] = ["a", "b", "c", "d"].map((id) => ({
  id,
  name: `pkg-${id}`,
}));
const columns: TableColumn<Row>[] = [
  {
    id: "name",
    header: "Ñåmé",
    priority: 1,
    identity: true,
    cell: (r) => r.name,
  },
];

const actions: FilterBulkAction[] = [
  {
    id: "allow",
    label: "Åĺĺöŵ",
    doneLabel: "Åĺĺöŵéď",
    alreadyLabel: "åĺĺöŵéď",
    variant: "secondary",
    pinned: true,
    effect: "Éffëçť",
  },
];

const noun = { one: "ṽéŕšîöñ", other: "ṽéŕšîöñš" };
const allow = [/^pkg-/];

function Host({
  total,
  perform,
  defaultSelection,
}: {
  total: number;
  perform: () => Promise<BulkResult>;
  defaultSelection: { mode: "ids"; ids: string[] };
}) {
  return (
    <FilterBulk
      pageIds={rows.map((r) => r.id)}
      total={total}
      resetKey="k"
      actions={actions}
      perform={perform}
      itemNoun={noun}
      filtersSummary="Fïłťéŕš"
      defaultSelection={defaultSelection}
    >
      <FilterBulkToolbar search={<span>šéåŕçĥ</span>} aria-label="Fïłťéŕš" />
      <FilterBulkBar />
      <FilterBulkTable>
        {(t) => (
          <Table
            {...t}
            {...{ status: "ready" as const }}
            caption="Çåþťîöñ"
            variant="ledger"
            columns={columns}
            rows={rows}
            getRowLabel={(r) => r.name}
          />
        )}
      </FilterBulkTable>
    </FilterBulk>
  );
}

describe("filter and bulk under the pseudo-locale", () => {
  it("renders the toolbar count and the bar from the catalog", async () => {
    const { container } = renderWithProviders(
      <Host
        total={1284}
        perform={async () => ({ status: "unchanged", skipped: 1 })}
        defaultSelection={{ mode: "ids", ids: ["a", "b"] }}
      />,
      { locale: "en-XA" },
      // The catalog loads asynchronously.
    );
    await screen.findByRole("button", { name: "Åĺĺöŵ" });
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("renders the failure alert from the catalog", async () => {
    const { container } = renderWithProviders(
      <Host
        total={4}
        perform={async () => ({
          status: "failed",
          changed: 0,
          failedIds: ["a"],
          error: "Ëŕŕöŕ",
        })}
        defaultSelection={{ mode: "ids", ids: ["a"] }}
      />,
      { locale: "en-XA", toast: true },
    );
    fireEvent.click(await screen.findByRole("button", { name: "Åĺĺöŵ" }));
    await screen.findByRole("alert");
    // "Error:" is the alert's own prefix, which the inline alert owns.
    expect(
      untranslatedText(container, { allow: [...allow, /^Error:$/] }),
    ).toEqual([]);
    cleanup();
  });
});
