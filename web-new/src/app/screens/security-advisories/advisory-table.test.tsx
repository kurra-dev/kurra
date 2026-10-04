import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { axe, renderWithProviders } from "@/test/render";

import type { RowAdvisory } from "../../lib/types-advisories";
import {
  advisoryIds,
  fixedIn,
  formatRange,
  type JoinRanges,
} from "./advisory-fields";
import { AdvisoryTable } from "./advisory-table";

// The copy these tests look for, written out so an accidental change to a message fails here.
const t = {
  advisoryTableLabel: (pkg: string) => `Advisories for ${pkg}`,
  advToggleShow: (id: string) => `Show details for ${id}`,
  advToggleHide: (id: string) => `Hide details for ${id}`,
  cvssScoreOutOf: (score: string) => `${score} out of 10`,
  cvssScoreFromSource: "Score given by the advisory source",
  cvssScoreCalculated: "Calculated from the vector",
  cvssMetrics: "Metrics",
  copyVector: "Copy CVSS vector",
  cvssNoBreakdown: (v: string) =>
    `A breakdown is available only for CVSS 3.x vectors. This vector is CVSS ${v}.`,
  cvssSeverityOnly: (level: string) =>
    `The advisory source gives severity ${level} and no score.`,
  detailPublished: "Published",
  detailCwes: "Weaknesses",
  advisoryTruncated: (shown: number) =>
    shown === 1
      ? "Showing the most severe advisory. The package page lists all of them."
      : `Showing the ${shown} most severe advisories. The package page lists all of them.`,
};

const joinWithOr: JoinRanges = (ranges) => ranges.join(" or ");

// Shaped like GHSA-wc9g-mqfw-jrwm as npm's advisories/bulk and this API return it.
const ghsa: RowAdvisory = {
  id: "1096482",
  title: "Cross-site Scripting in Express",
  url: "https://github.com/advisories/GHSA-wc9g-mqfw-jrwm",
  severity: "moderate",
  aliases: ["GHSA-wc9g-mqfw-jrwm", "CVE-2024-29041"],
  vulnerable_versions: ">=1.0.0 <1.11.1",
  cwes: ["CWE-79"],
  cvss: {
    version: "3.1",
    vector: "CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N",
    score: 6.1,
  },
  published: "2024-03-25T21:12:00Z",
  modified: "2024-04-10T08:00:00Z",
};

const render = (advisories: RowAdvisory[], total = advisories.length) =>
  renderWithProviders(
    <AdvisoryTable
      advisories={advisories}
      total={total}
      caption="express@1.0.0"
    />,
  );

describe("advisory fields", () => {
  it("leads with the GHSA id, then CVE, and links each to its page", () => {
    expect(advisoryIds(ghsa)).toEqual([
      {
        id: "GHSA-wc9g-mqfw-jrwm",
        href: "https://github.com/advisories/GHSA-wc9g-mqfw-jrwm",
      },
      {
        id: "CVE-2024-29041",
        href: "https://nvd.nist.gov/vuln/detail/CVE-2024-29041",
      },
    ]);
  });

  it("keeps npm's numeric id only when nothing else names the advisory", () => {
    expect(advisoryIds({ id: "42" })).toEqual([{ id: "42" }]);
  });

  it("formats ranges and derives the fixed version", () => {
    expect(formatRange(">=1.0.0 <1.11.1", joinWithOr)).toBe(
      ">= 1.0.0, < 1.11.1",
    );
    expect(formatRange("<2.0.0 || >=3.0.0 <3.1.0", joinWithOr)).toBe(
      "< 2.0.0 or >= 3.0.0, < 3.1.0",
    );
    expect(formatRange("", joinWithOr)).toBeUndefined();
    expect(fixedIn(ghsa, joinWithOr)).toBe("1.11.1");
    expect(fixedIn({ id: "1", patched_versions: ">=2.3.4" }, joinWithOr)).toBe(
      ">= 2.3.4",
    );
    expect(
      fixedIn(
        { id: "1", vulnerable_versions: "<2.0.0 || >=3.0.0 <3.1.0" },
        joinWithOr,
      ),
    ).toBeUndefined();
  });
});

describe("AdvisoryTable", () => {
  it("one row per advisory: ids with aliases linking out, name linking out, severity, affected and fixed versions", () => {
    render([ghsa]);
    const table = screen.getByRole("table", {
      name: t.advisoryTableLabel("express@1.0.0"),
    });
    const row = within(table).getAllByRole("row")[1]!;
    const ghsaLink = within(row).getByRole("link", {
      name: /GHSA-wc9g-mqfw-jrwm/,
    });
    expect(ghsaLink).toHaveAttribute(
      "href",
      "https://github.com/advisories/GHSA-wc9g-mqfw-jrwm",
    );
    expect(
      within(row).getByRole("link", { name: /CVE-2024-29041/ }),
    ).toHaveAttribute(
      "href",
      "https://nvd.nist.gov/vuln/detail/CVE-2024-29041",
    );
    const name = within(row).getByRole("link", {
      name: /Cross-site Scripting/,
    });
    expect(name).toHaveAttribute("target", "_blank");
    expect(name.getAttribute("rel")).toContain("noopener");
    expect(within(row).getByText("Moderate")).toBeInTheDocument();
    expect(within(row).getByText(">= 1.0.0, < 1.11.1")).toBeInTheDocument();
    expect(within(row).getByText("Fixed in 1.11.1")).toBeInTheDocument();
  });

  it("toggles the CVSS breakdown with aria-expanded", async () => {
    const { user } = render([ghsa]);
    const toggle = screen.getByRole("button", {
      name: t.advToggleShow("GHSA-wc9g-mqfw-jrwm"),
    });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    await user.click(toggle);
    const hide = screen.getByRole("button", {
      name: t.advToggleHide("GHSA-wc9g-mqfw-jrwm"),
    });
    expect(hide).toHaveAttribute("aria-expanded", "true");
    expect(
      document.getElementById(hide.getAttribute("aria-controls")!),
    ).not.toBeNull();
    await user.click(hide);
    expect(screen.queryByRole("list", { name: t.cvssMetrics })).toBeNull();
    expect(
      screen.getByRole("button", {
        name: t.advToggleShow("GHSA-wc9g-mqfw-jrwm"),
      }),
    ).toHaveAttribute("aria-expanded", "false");
  });

  it("opens a score, rating, the eight metrics in words, the vector with a copy button, CWEs and dates", async () => {
    const { user } = render([ghsa]);
    await user.click(
      screen.getByRole("button", {
        name: t.advToggleShow("GHSA-wc9g-mqfw-jrwm"),
      }),
    );
    expect(screen.getByLabelText(t.cvssScoreOutOf("6.1"))).toHaveTextContent(
      "6.1",
    );
    // The rating beside the score says Moderate, never the CVSS standard's word Medium.
    const detail = document.querySelector<HTMLElement>(
      '[data-slot="advisory-detail"]',
    )!;
    expect(within(detail).getByText("Moderate")).toBeInTheDocument();
    expect(within(detail).queryByText("Medium")).toBeNull();
    expect(screen.getByText(t.cvssScoreFromSource)).toBeInTheDocument();
    const metrics = screen.getByLabelText(t.cvssMetrics);
    for (const [term, value] of [
      ["Attack vector", "Network"],
      ["Attack complexity", "Low"],
      ["Privileges required", "None"],
      ["User interaction", "Required"],
      ["Scope", "Changed"],
      ["Confidentiality", "Low"],
      ["Integrity", "Low"],
      ["Availability", "None"],
    ])
      expect(within(metrics).getByText(term!).parentElement).toHaveTextContent(
        value!,
      );
    expect(
      screen.getByText("CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N"),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: t.copyVector }),
    ).toBeInTheDocument();
    expect(screen.getByText("CWE-79")).toBeInTheDocument();
    // Dates are the shared Timestamp (the person's zone), so they are told by their instant.
    expect(
      document.querySelector('time[datetime="2024-03-25T21:12:00Z"]'),
    ).not.toBeNull();
    expect(
      document.querySelector('time[datetime="2024-04-10T08:00:00Z"]'),
    ).not.toBeNull();
  });

  it("calculates the score from the vector when the source gave none", async () => {
    const { user } = render([
      { ...ghsa, cvss: { vector: ghsa.cvss!.vector, version: "3.1" } },
    ]);
    await user.click(screen.getByRole("button", { name: /^Show details for/ }));
    expect(screen.getByLabelText(t.cvssScoreOutOf("6.1"))).toBeInTheDocument();
    expect(screen.getByText(t.cvssScoreCalculated)).toBeInTheDocument();
  });

  it("shows a v4 or v2 vector as given, with its score, and no breakdown", async () => {
    const v4 =
      "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N";
    const { user } = render([
      {
        id: "9",
        title: "x",
        severity: "high",
        cvss: { version: "4.0", vector: v4, score: 8.7 },
      },
    ]);
    await user.click(screen.getByRole("button", { name: /^Show details for/ }));
    expect(screen.getByText(v4)).toBeInTheDocument();
    expect(screen.getByLabelText(t.cvssScoreOutOf("8.7"))).toBeInTheDocument();
    expect(screen.getByText(t.cvssNoBreakdown("4.0"))).toBeInTheDocument();
    expect(screen.queryByLabelText(t.cvssMetrics)).toBeNull();
  });

  it("with no CVSS shows only the severity, and nothing the source did not give", async () => {
    const { user } = render([{ id: "5", title: "Old row", severity: "low" }]);
    await user.click(screen.getByRole("button", { name: /^Show details for/ }));
    expect(screen.getByText(t.cvssSeverityOnly("Low"))).toBeInTheDocument();
    expect(screen.queryByText(t.detailPublished)).toBeNull();
    expect(screen.queryByText(t.detailCwes)).toBeNull();
  });

  it("notes a truncated list", () => {
    render([ghsa], 12);
    expect(screen.getByText(t.advisoryTruncated(1))).toBeInTheDocument();
  });

  it("has no axe violations, closed and open", async () => {
    const { container, user } = render([
      ghsa,
      { id: "5", title: "Old row", severity: "low" },
    ]);
    expect(await axe(container)).toHaveNoViolations();
    await user.click(
      screen.getAllByRole("button", { name: /^Show details for/ })[0]!,
    );
    expect(await axe(container)).toHaveNoViolations();
  });
});
