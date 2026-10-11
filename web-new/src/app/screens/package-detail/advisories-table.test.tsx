import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import type { AdvisoryDetail } from "../../lib/types-package-detail";
import { AdvisoriesTable } from "./advisories-table";

const advisory = (
  id: string,
  title: string,
  severity: string,
): AdvisoryDetail => ({
  id,
  title,
  severity,
  url: `https://example.com/${id}`,
});

const list = [
  advisory("GHSA-10", "Bravo flaw", "low"),
  advisory("GHSA-2", "Charlie flaw", "critical"),
  advisory("GHSA-30", "Alpha flaw", "high"),
];

describe("AdvisoriesTable sorting", () => {
  it("lets every column be sorted", () => {
    renderWithProviders(<AdvisoriesTable advisories={list} />);
    expectEveryColumnSortable(screen.getByRole("table"));
  });

  it("sorts by id in natural order, and a second click reverses it", async () => {
    const user = userEvent.setup();
    renderWithProviders(<AdvisoriesTable advisories={list} />);
    const table = screen.getByRole("table");
    const titles = () =>
      [
        ...table.querySelectorAll('[data-slot="table-row"] [data-identity]'),
      ].map((el) => el.textContent);
    // Starts with the most severe first.
    expect(titles()).toEqual(["Charlie flaw", "Alpha flaw", "Bravo flaw"]);
    const idButton = () => within(table).getByRole("button", { name: /ID/ });
    await user.click(idButton());
    expect(titles()).toEqual(["Charlie flaw", "Bravo flaw", "Alpha flaw"]);
    await user.click(idButton());
    expect(titles()).toEqual(["Alpha flaw", "Bravo flaw", "Charlie flaw"]);
  });
});
