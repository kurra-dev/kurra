import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { axe, renderWithProviders } from "@/test/render";

import type { RowAdvisory } from "../../lib/types-advisories";
import { ADVISORIES_PER_PAGE, AdvisoryList } from "./advisory-list";

// The copy these tests look for, written out so an accidental change to a message fails here.
const t = {
  listLabel: (pkg: string) => `Advisories for ${pkg}`,
  advToggleShow: (id: string) => `Show details for ${id}`,
  advToggleHide: (id: string) => `Hide details for ${id}`,
  bySeverity: "Advisories by severity",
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
    <AdvisoryList
      advisories={advisories}
      total={total}
      caption="express@1.0.0"
    />,
  );

const items = () =>
  within(screen.getByRole("list", { name: t.listLabel("express@1.0.0") }))
    .getAllByRole("listitem")
    .filter((li) => li.getAttribute("data-slot") === "advisory-item");

describe("AdvisoryList", () => {
  it("one item per advisory: ids with aliases linking out, title linking out, severity, affected and fixed versions", () => {
    render([ghsa]);
    const [item] = items();
    expect(
      within(item!).getByRole("link", { name: /GHSA-wc9g-mqfw-jrwm/ }),
    ).toHaveAttribute(
      "href",
      "https://github.com/advisories/GHSA-wc9g-mqfw-jrwm",
    );
    expect(
      within(item!).getByRole("link", { name: /CVE-2024-29041/ }),
    ).toHaveAttribute(
      "href",
      "https://nvd.nist.gov/vuln/detail/CVE-2024-29041",
    );
    const title = within(item!).getByRole("heading", {
      name: /Cross-site Scripting/,
    });
    const link = within(title).getByRole("link");
    expect(link).toHaveAttribute("target", "_blank");
    expect(link.getAttribute("rel")).toContain("noopener");
    expect(within(item!).getByText("Moderate")).toBeInTheDocument();
    expect(within(item!).getByText("No EPSS score")).toBeInTheDocument();
    expect(within(item!).getByText(">= 1.0.0, < 1.11.1")).toBeInTheDocument();
    expect(within(item!).getByText("Fixed in 1.11.1")).toBeInTheDocument();
  });

  it("lists an image advisory's affected packages with their fixes", () => {
    render([
      {
        id: "CVE-2025-58050",
        title: "pcre2 overflow",
        severity: "high",
        packages: [
          {
            purl: "pkg:apk/alpine/pcre2@10.43-r1",
            name: "pcre2",
            version: "10.43-r1",
            fixed_in: "10.46-r0",
          },
          {
            purl: "pkg:apk/alpine/libpcre2-8@10.43-r1",
            name: "libpcre2-8",
            version: "10.43-r1",
          },
        ],
      },
    ]);
    const packages = document.querySelector('[data-slot="advisory-packages"]')!;
    expect(packages).toHaveTextContent("pcre2 10.43-r1");
    expect(packages).toHaveTextContent("Fixed in 10.46-r0");
    expect(packages).toHaveTextContent("libpcre2-8 10.43-r1");
    expect(packages).toHaveTextContent("No fix released");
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
    expect(document.querySelector('[data-slot="advisory-detail"]')).toBeNull();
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

  it("narrows to one severity with a control that counts each level, and has none with one level", async () => {
    const { user, unmount } = render([
      ghsa,
      { id: "CVE-2026-1", title: "Bad", severity: "critical" },
      { id: "CVE-2026-2", title: "Worse", severity: "critical" },
    ]);
    const control = screen.getByRole("radiogroup", { name: t.bySeverity });
    expect(control).toHaveTextContent(/All\s*3/);
    expect(control).toHaveTextContent(/Critical\s*2/);
    expect(control).toHaveTextContent(/Moderate\s*1/);
    await user.click(within(control).getByRole("radio", { name: /Critical/ }));
    expect(items()).toHaveLength(2);
    expect(screen.queryByText("Cross-site Scripting in Express")).toBeNull();
    await user.click(within(control).getByRole("radio", { name: /All/ }));
    expect(items()).toHaveLength(3);
    unmount();

    render([ghsa]);
    expect(screen.queryByRole("radiogroup", { name: t.bySeverity })).toBeNull();
  });

  it("pages a long list, and a severity starts on its first page", async () => {
    const many: RowAdvisory[] = Array.from(
      { length: ADVISORIES_PER_PAGE + 5 },
      (_, i) => ({
        id: `CVE-2026-${1000 + i}`,
        title: `Advisory ${i}`,
        severity: i < ADVISORIES_PER_PAGE ? "high" : "low",
      }),
    );
    const { user } = render(many);
    expect(items()).toHaveLength(ADVISORIES_PER_PAGE);
    const nav = screen.getByRole("navigation");
    expect(nav).toHaveTextContent(`1 to ${ADVISORIES_PER_PAGE} of 25`);
    await user.click(within(nav).getByRole("button", { name: /next/i }));
    expect(items()).toHaveLength(5);
    expect(screen.getByText(`Advisory ${ADVISORIES_PER_PAGE}`)).toBeVisible();
    await user.click(screen.getByRole("radio", { name: /High/ }));
    expect(items()).toHaveLength(ADVISORIES_PER_PAGE);
    expect(screen.queryByRole("navigation")).toBeNull();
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
