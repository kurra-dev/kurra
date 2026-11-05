import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { Table } from "@/components/table";
import { renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import type { BlockedEntry } from "../../lib/types-blocked";
import type { GovernanceOverride } from "../../lib/types-shell";
import { packageIdentity } from "./blocked-logic";
import { useBlockedColumns } from "./columns";
import { useOverrideColumns } from "./override-columns";
import { toRow, type OverrideRow } from "./override-state";
import type { OverrideView } from "./overrides.messages";

const entry = (
  name: string,
  extra: Partial<BlockedEntry> = {},
): BlockedEntry => ({
  id: name,
  tenant_id: "t1",
  ecosystem: "npm",
  hosted: false,
  name,
  version: "1.0.0",
  gate: "governance",
  status: "active",
  block_count: 1,
  first_blocked_at: "2026-10-01T00:00:00Z",
  last_blocked_at: "2026-10-02T00:00:00Z",
  reasons: [],
  reference_ids: [],
  ...extra,
});

function Ledger({
  rows,
  onOpenHref,
}: {
  rows: BlockedEntry[];
  onOpenHref?: (href: string) => void;
}) {
  const columns = useBlockedColumns("UTC", {
    onOpenEntry: () => {},
    onOpenHref,
  });
  return (
    <Table
      variant="ledger"
      aria-label="Blocked packages"
      columns={columns}
      rows={rows}
      clientSort
      getRowLabel={packageIdentity}
    />
  );
}

const override = (
  name: string,
  extra: Partial<GovernanceOverride> = {},
): OverrideRow =>
  toRow({
    decision: "allow",
    ecosystem: "npm",
    hosted: false,
    name,
    scope: "all",
    accepted_advisory_ids: [],
    set_at: "2026-10-01T00:00:00Z",
    ...extra,
  });

function Overrides({
  rows,
  view,
}: {
  rows: OverrideRow[];
  view: OverrideView;
}) {
  const columns = useOverrideColumns({
    view,
    zone: "UTC",
    onOpenHref: () => {},
    canWrite: false,
    onRemoveException: () => {},
    onClear: () => {},
  });
  return (
    <Table
      variant="ledger"
      aria-label="Overrides"
      columns={columns}
      rows={rows}
      clientSort
      getRowLabel={(r) => r.name}
    />
  );
}

const names = (table: HTMLElement) =>
  within(table)
    .getAllByRole("link")
    .map((el) => el.textContent);

describe("blocked packages ledger columns", () => {
  const rows = [
    entry("bravo", { block_count: 5, status: "excepted" }),
    entry("alpha", { block_count: 9, status: "active" }),
    entry("charlie", { block_count: 2, status: "resolved" }),
  ];

  it("has a sort button on every column", () => {
    renderWithProviders(<Ledger rows={rows} />);
    expectEveryColumnSortable(
      screen.getByRole("table", { name: "Blocked packages" }),
    );
  });

  it("sorts by blocked pulls as a number and reverses on a second click", async () => {
    const { user } = renderWithProviders(<Ledger rows={rows} />);
    const table = screen.getByRole("table", { name: "Blocked packages" });
    expect(names(table)).toEqual([
      "bravo@1.0.0",
      "alpha@1.0.0",
      "charlie@1.0.0",
    ]);
    await user.click(
      within(table).getByRole("button", { name: "Blocked pulls" }),
    );
    expect(names(table)).toEqual([
      "charlie@1.0.0",
      "bravo@1.0.0",
      "alpha@1.0.0",
    ]);
    await user.click(
      within(table).getByRole("button", { name: "Blocked pulls" }),
    );
    expect(names(table)).toEqual([
      "alpha@1.0.0",
      "bravo@1.0.0",
      "charlie@1.0.0",
    ]);
  });

  it("marks a hosted entry and links it to the hosted package", () => {
    renderWithProviders(
      <Ledger
        rows={[entry("same"), entry("same", { id: "h", hosted: true })]}
        onOpenHref={() => {}}
      />,
    );
    const table = screen.getByRole("table", { name: "Blocked packages" });
    const [mirror, hosted] = within(table).getAllByRole("row").slice(1);
    expect(within(hosted!).getByText("Hosted")).toBeInTheDocument();
    expect(within(mirror!).queryByText("Hosted")).toBeNull();
    const href = (row: HTMLElement) =>
      new URLSearchParams(
        within(row).getByRole("link").getAttribute("href")!.split("?")[1],
      );
    expect(href(hosted!).get("hosted")).toBe("true");
    expect(href(hosted!).get("ecosystem")).toBe("npm");
    expect(href(mirror!).has("hosted")).toBe(false);
  });

  it("sorts by status with active blocks first", async () => {
    const { user } = renderWithProviders(<Ledger rows={rows} />);
    const table = screen.getByRole("table", { name: "Blocked packages" });
    await user.click(within(table).getByRole("button", { name: "Status" }));
    expect(names(table)).toEqual([
      "alpha@1.0.0",
      "charlie@1.0.0",
      "bravo@1.0.0",
    ]);
  });
});

describe("overrides columns", () => {
  const rows = [
    override("bravo", {
      expires_at: "2026-12-01T00:00:00Z",
      set_at: "2026-10-03T00:00:00Z",
    }),
    override("alpha", { set_at: "2026-10-01T00:00:00Z" }),
    override("charlie", {
      expires_at: "2026-11-01T00:00:00Z",
      set_at: "2026-10-02T00:00:00Z",
    }),
  ];

  it("has a sort button on every column of both views", () => {
    const exceptions = renderWithProviders(
      <Overrides rows={rows} view="exceptions" />,
    );
    expectEveryColumnSortable(screen.getByRole("table", { name: "Overrides" }));
    exceptions.unmount();
    renderWithProviders(<Overrides rows={rows} view="manual" />);
    expectEveryColumnSortable(screen.getByRole("table", { name: "Overrides" }));
  });

  it("shows a hosted package's override as its own, marked row", () => {
    renderWithProviders(
      <Overrides
        rows={[override("same"), override("same", { hosted: true })]}
        view="manual"
      />,
    );
    const table = screen.getByRole("table", { name: "Overrides" });
    const body = within(table).getAllByRole("row").slice(1);
    expect(body).toHaveLength(2);
    expect(within(table).getAllByText("Hosted")).toHaveLength(1);
    const hosted = body.find((r) => within(r).queryByText("Hosted"))!;
    expect(within(hosted).getByRole("link").getAttribute("href")).toContain(
      "hosted=true",
    );
  });

  it("sorts expiry by date with never-expiring last in both directions", async () => {
    const { user } = renderWithProviders(
      <Overrides rows={rows} view="exceptions" />,
    );
    const table = screen.getByRole("table", { name: "Overrides" });
    expect(names(table)).toEqual(["bravo", "alpha", "charlie"]);
    await user.click(within(table).getByRole("button", { name: "Expires" }));
    expect(names(table)).toEqual(["charlie", "bravo", "alpha"]);
    await user.click(within(table).getByRole("button", { name: "Expires" }));
    expect(names(table)).toEqual(["bravo", "charlie", "alpha"]);
  });
});
