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
  tier: "very_high" | "high" | "moderate" | "low" | "very_low",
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

describe("AdvisoriesTable column widths", () => {
  it("fixes the exploit signals column so the advisory title takes the free width", () => {
    renderWithProviders(<AdvisoriesTable advisories={list} />);
    const inner = document.querySelector<HTMLElement>(
      '[data-slot="table-inner"]',
    )!;
    const tracks = inner.style.getPropertyValue("--x-table-cols-wide");
    expect(tracks).toContain("184px");
    expect(tracks).not.toContain("1fr");
    expect(tracks.match(/fr\b/g)).toHaveLength(1);
  });

  it("orders the columns ID, Severity, Advisory, Exploit signals", () => {
    renderWithProviders(<AdvisoriesTable advisories={list} />);
    expect(
      screen.getAllByRole("columnheader").map((h) => h.textContent?.trim()),
    ).toEqual([
      expect.stringMatching(/^ID/),
      expect.stringMatching(/^Severity/),
      expect.stringMatching(/^Advisory/),
      expect.stringMatching(/^Exploit signals/),
    ]);
  });
});

describe("AdvisoriesTable exploit likelihood", () => {
  const mixed = [
    advisory("GHSA-1", "Unscored one", "high"),
    scored("GHSA-2", "Mid", 0.3, "moderate"),
    scored("GHSA-3", "Top", 0.95, "very_high"),
    advisory("GHSA-4", "Unscored two", "high"),
    scored("GHSA-5", "Low", 0.001, "very_low"),
  ];
  const titles = () =>
    [
      ...screen
        .getByRole("table")
        .querySelectorAll('[data-slot="table-row"] [data-identity]'),
    ].map((el) => el.textContent);
  const header = () =>
    within(screen.getByRole("table")).getByRole("button", {
      name: /Exploit signals/,
    });

  it("shows the tier and percent, and No EPSS score where there is none", () => {
    renderWithProviders(<AdvisoriesTable advisories={mixed} />);
    const table = screen.getByRole("table");
    expect(within(table).getByText("95%")).toBeInTheDocument();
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

describe("AdvisoriesTable exploit signals", () => {
  const known = (
    id: string,
    title: string,
    ransomware: boolean,
  ): AdvisoryDetail => ({
    ...advisory(id, title, "low"),
    kev: [
      {
        cve: `CVE-2026-${id.replace(/\D/g, "")}`,
        vulnerability_name: `${title} vulnerability`,
        vendor_project: "Vendor",
        product: "Product",
        date_added: "2025-01-23",
        due_date: "2025-02-13",
        required_action: "Apply updates.",
        known_ransomware_use: ransomware,
        reference_urls: [],
      },
    ],
  });
  const titles = () =>
    [
      ...screen
        .getByRole("table")
        .querySelectorAll('[data-slot="table-row"] [data-identity]'),
    ].map((el) => el.textContent);
  const header = () =>
    within(screen.getByRole("table")).getByRole("button", {
      name: /Exploit signals/,
    });
  const mixed = [
    advisory("GHSA-1", "Neither", "high"),
    scored("GHSA-2", "Likely", 0.95, "very_high"),
    known("GHSA-3", "Plain KEV, no score", false),
    {
      ...known("GHSA-4", "Plain KEV, likely", false),
      epss: scored("GHSA-4", "x", 0.99, "very_high").epss,
    },
    known("GHSA-5", "Ransomware KEV, no score", true),
  ];

  it("names the column Exploit signals and shows the badge only where an entry exists", () => {
    renderWithProviders(<AdvisoriesTable advisories={mixed} />);
    const table = screen.getByRole("table");
    expect(header()).toBeInTheDocument();
    expect(table.querySelectorAll("[data-slot=kev-badge]")).toHaveLength(3);
    expect(table).not.toHaveTextContent("Not on KEV");
  });

  it("keeps the exploit-likelihood pill's spoken prefix as Exploit likelihood", () => {
    renderWithProviders(<AdvisoriesTable advisories={mixed} />);
    const pill = screen
      .getByRole("table")
      .querySelector("[data-slot=exploit-likelihood] .sr-only");
    expect(pill?.textContent).toContain("Exploit likelihood");
  });

  it("ranks ransomware-linked entries above plain ones above likelihood-only, neither last, either way", async () => {
    const user = userEvent.setup();
    renderWithProviders(<AdvisoriesTable advisories={mixed} />);
    await user.click(header());
    // Ascending: the least significant scored row first, rows with neither signal still last.
    expect(titles()).toEqual([
      "Likely",
      "Plain KEV, no score",
      "Plain KEV, likely",
      "Ransomware KEV, no score",
      "Neither",
    ]);
    await user.click(header());
    expect(titles()).toEqual([
      "Ransomware KEV, no score",
      "Plain KEV, likely",
      "Plain KEV, no score",
      "Likely",
      "Neither",
    ]);
  });

  it("says under the title when an advisory is against a bundled component or a match the source is less sure of", () => {
    renderWithProviders(
      <AdvisoriesTable
        advisories={[
          {
            ...advisory("BREW-a-1", "Small sessions", "high"),
            component: "Mojo::Base",
            confidence: "medium",
          },
          { ...advisory("BREW-a-2", "Own code", "low"), confidence: "high" },
        ]}
      />,
    );
    const bundled = screen.getByRole("row", { name: /Small sessions/ });
    expect(bundled).toHaveTextContent(
      "In the bundled Mojo::Base · Medium-confidence match",
    );
    // A high-confidence finding against the package itself needs no note.
    const own = screen.getByRole("row", { name: /Own code/ });
    expect(own).not.toHaveTextContent(/bundled|confidence/);
  });

  it("says under an image advisory's title which packages inside the image it affects and what fixes them", () => {
    renderWithProviders(
      <AdvisoriesTable
        advisories={[
          {
            ...advisory("CVE-2026-1", "Heap overflow", "critical"),
            packages: [
              {
                purl: "pkg:deb/debian/libssl3@3.0.11-1?distro=debian-12",
                name: "libssl3",
                version: "3.0.11-1",
                fixed_in: "3.0.15-1",
              },
              {
                purl: "pkg:deb/debian/zlib1g@1.2.13",
                name: "zlib1g",
                version: "1.2.13",
              },
            ],
          },
        ]}
      />,
    );
    expect(
      screen.getByRole("row", { name: /Heap overflow/ }),
    ).toHaveTextContent(
      "Affects libssl3 3.0.11-1, fixed in 3.0.15-1; zlib1g 1.2.13",
    );
  });

  it("does not render a catalogue link as an anchor in the table cell", () => {
    renderWithProviders(<AdvisoriesTable advisories={mixed} />);
    expect(
      screen.getByRole("table").querySelector("[data-slot=kev-badge] a"),
    ).toBeNull();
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
