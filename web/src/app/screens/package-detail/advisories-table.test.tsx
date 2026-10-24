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

const scored = (
  id: string,
  title: string,
  probability: number,
  tier: "critical_threat" | "high_watch" | "routine" | "negligible",
): AdvisoryDetail => ({
  ...advisory(id, title, "high"),
  epss: {
    cve: `CVE-2026-${id.replace(/\D/g, "")}`,
    probability,
    percentile: 0.5,
    tier,
    score_date: "2026-10-22",
  },
});

describe("AdvisoriesTable exploit likelihood", () => {
  const mixed = [
    advisory("GHSA-1", "Unscored one", "high"),
    scored("GHSA-2", "Mid", 0.2, "high_watch"),
    scored("GHSA-3", "Top", 0.85, "critical_threat"),
    advisory("GHSA-4", "Unscored two", "high"),
    scored("GHSA-5", "Low", 0.001, "negligible"),
  ];
  const titles = () =>
    [
      ...screen
        .getByRole("table")
        .querySelectorAll('[data-slot="table-row"] [data-identity]'),
    ].map((el) => el.textContent);
  const header = () =>
    within(screen.getByRole("table")).getByRole("button", {
      name: /Exploit likelihood/,
    });

  it("shows the tier and percent, and No EPSS score where there is none", () => {
    renderWithProviders(<AdvisoriesTable advisories={mixed} />);
    const table = screen.getByRole("table");
    expect(within(table).getByText("85%")).toBeInTheDocument();
    expect(within(table).getAllByText("No EPSS score")).toHaveLength(2);
    expect(within(table).queryByText("0%")).toBeNull();
  });

  it("sorts ascending and descending with unscored rows last either way", async () => {
    const user = userEvent.setup();
    renderWithProviders(<AdvisoriesTable advisories={mixed} />);
    await user.click(header());
    expect(titles()).toEqual([
      "Low",
      "Mid",
      "Top",
      "Unscored one",
      "Unscored two",
    ]);
    await user.click(header());
    expect(titles()).toEqual([
      "Top",
      "Mid",
      "Low",
      "Unscored one",
      "Unscored two",
    ]);
  });

  it("stays sorted by severity until the column is chosen", () => {
    renderWithProviders(<AdvisoriesTable advisories={list} />);
    expect(titles()).toEqual(["Charlie flaw", "Alpha flaw", "Bravo flaw"]);
  });
});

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
