import { act, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";

import type {
  AdvisoryDetail,
  ImageEvaluation,
} from "../../lib/types-package-detail";
import { revealAdvisory, showLayerAdvisories } from "./advisory-reveal";
import { VulnerabilitiesSection } from "./vulnerabilities";

const scrollIntoView = vi.fn();
beforeEach(() => {
  scrollIntoView.mockClear();
  Element.prototype.scrollIntoView = scrollIntoView;
});

function status(count: number) {
  return {
    status: "checked" as const,
    checked_at: new Date().toISOString(),
    advisories: Array.from({ length: count }, (_, i) => ({
      id: `GHSA-${i + 1}`,
      title: `Advisory ${i + 1}`,
      severity: "high",
      url: `https://example.com/${i + 1}`,
    })),
  };
}

const titles = () =>
  screen.getAllByText(/^Advisory \d+$/).map((el) => el.textContent);

describe("VulnerabilitiesSection sources", () => {
  const recent = new Date().toISOString();

  it("credits FIRST and dates the advisory data under the table", async () => {
    renderWithProviders(
      <VulnerabilitiesSection
        vulnerabilities={{
          ...status(2),
          epss_as_of: recent.slice(0, 10),
          epss_synced_at: recent,
          osv_checked_at: recent,
        }}
      />,
    );
    const footer = (await screen.findByText(/EPSS scores from/)).closest(
      "[data-slot=epss-footer]",
    )!;
    expect(
      within(footer as HTMLElement).getByRole("link", { name: /FIRST\.org/ }),
    ).toHaveAttribute("href", "https://www.first.org/epss");
    expect(footer).toHaveTextContent("Advisory data as of");
    expect(footer).not.toHaveTextContent("Data may be out of date.");
  });

  it("warns when the scores or the advisory data are older than three days", async () => {
    renderWithProviders(
      <VulnerabilitiesSection
        vulnerabilities={{
          ...status(2),
          epss_as_of: recent.slice(0, 10),
          epss_synced_at: recent,
          osv_checked_at: "2020-01-01T00:00:00Z",
        }}
      />,
    );
    expect(
      await screen.findByText("Data may be out of date."),
    ).toBeInTheDocument();
  });

  it("shows no source line without any date", async () => {
    renderWithProviders(<VulnerabilitiesSection vulnerabilities={status(2)} />);
    await screen.findByText("Advisory 1");
    expect(document.querySelector("[data-slot=epss-footer]")).toBeNull();
  });
});

describe("VulnerabilitiesSection paging", () => {
  it("shows every advisory and no pager at five or fewer", async () => {
    renderWithProviders(<VulnerabilitiesSection vulnerabilities={status(5)} />);
    await screen.findByText("Advisory 5");
    expect(titles()).toHaveLength(5);
    expect(screen.queryByRole("navigation")).toBeNull();
  });

  it("shows five at a time with a range and Previous/Next once there are more", async () => {
    const { user } = renderWithProviders(
      <VulnerabilitiesSection vulnerabilities={status(12)} />,
    );
    await screen.findByText("Advisory 1");
    expect(titles()).toEqual([1, 2, 3, 4, 5].map((n) => `Advisory ${n}`));
    const nav = screen.getByRole("navigation", { name: "Pagination" });
    expect(within(nav).getByText("1 to 5 of 12")).toBeInTheDocument();
    expect(
      within(nav).getByRole("button", { name: "Previous page" }),
    ).toBeDisabled();

    await user.click(within(nav).getByRole("button", { name: "Next page" }));
    expect(titles()).toEqual([6, 7, 8, 9, 10].map((n) => `Advisory ${n}`));
    expect(within(nav).getByText("6 to 10 of 12")).toBeInTheDocument();

    await user.click(within(nav).getByRole("button", { name: "Next page" }));
    expect(titles()).toEqual(["Advisory 11", "Advisory 12"]);
    expect(within(nav).getByText("11 to 12 of 12")).toBeInTheDocument();
    expect(
      within(nav).getByRole("button", { name: "Next page" }),
    ).toBeDisabled();

    await user.click(
      within(nav).getByRole("button", { name: "Previous page" }),
    );
    expect(within(nav).getByText("6 to 10 of 12")).toBeInTheDocument();
  });

  it("keeps the total in the panel count", async () => {
    renderWithProviders(
      <VulnerabilitiesSection vulnerabilities={status(12)} />,
    );
    await screen.findByText("Advisory 1");
    expect(screen.getByText("12")).toBeInTheDocument();
  });

  it("reveals an advisory on another page, then scrolls to it", async () => {
    renderWithProviders(
      <VulnerabilitiesSection vulnerabilities={status(12)} />,
    );
    await screen.findByText("Advisory 1");
    act(() => revealAdvisory("GHSA-11"));
    expect(await screen.findByText("Advisory 11")).toBeInTheDocument();
    expect(screen.queryByText("Advisory 1")).toBeNull();
    expect(scrollIntoView).toHaveBeenCalledTimes(1);
    expect(scrollIntoView.mock.contexts[0]).toBe(
      document.querySelector('[data-row-id="advisory-GHSA-11"]'),
    );
  });

  it("starts with the most severe first and sorts the whole list from a column header, not only the page", async () => {
    const severities = ["low", "critical", "moderate", "high"];
    const v = status(12);
    v.advisories.forEach((a, i) => {
      a.severity = severities[i % severities.length]!;
    });
    const { user } = renderWithProviders(
      <VulnerabilitiesSection vulnerabilities={v} />,
    );
    await screen.findByText("Advisory 2");
    // Critical ones are advisories 2, 6 and 10; they lead, before the high ones.
    expect(titles().slice(0, 3)).toEqual([
      "Advisory 2",
      "Advisory 6",
      "Advisory 10",
    ]);

    const header = screen.getByRole("columnheader", { name: /Advisory/ });
    await user.click(within(header).getByRole("button"));
    // Ascending by title, natural order: 1, 2, 3, 4, 5 on the first page; the last page holds 11 and 12.
    expect(titles()).toEqual([1, 2, 3, 4, 5].map((n) => `Advisory ${n}`));
    await user.click(within(header).getByRole("button"));
    expect(titles()[0]).toBe("Advisory 12");
  });

  it("returns to the first page when the sort changes", async () => {
    const { user } = renderWithProviders(
      <VulnerabilitiesSection vulnerabilities={status(12)} />,
    );
    await screen.findByText("Advisory 1");
    await user.click(screen.getByRole("button", { name: "Next page" }));
    expect(screen.getByText("6 to 10 of 12")).toBeInTheDocument();
    const header = screen.getByRole("columnheader", { name: /^ID/ });
    await user.click(within(header).getByRole("button"));
    expect(screen.getByText("1 to 5 of 12")).toBeInTheDocument();
  });

  it("scrolls without changing page when the advisory is already shown", async () => {
    renderWithProviders(
      <VulnerabilitiesSection vulnerabilities={status(12)} />,
    );
    await screen.findByText("Advisory 1");
    act(() => revealAdvisory("GHSA-3"));
    expect(titles()[0]).toBe("Advisory 1");
    expect(scrollIntoView).toHaveBeenCalledTimes(1);
  });
});

describe("VulnerabilitiesSection known exploited", () => {
  const recent = new Date().toISOString();
  const kevEntry = (cve: string) => ({
    cve,
    vulnerability_name: "JQuery Cross-Site Scripting (XSS) Vulnerability",
    vendor_project: "JQuery",
    product: "JQuery",
    date_added: "2025-01-23",
    due_date: "2025-02-13",
    required_action: "Apply mitigations per vendor instructions.",
    known_ransomware_use: false,
    reference_urls: ["https://nvd.nist.gov/vuln/detail/" + cve],
  });
  const withKev = () => {
    const s = status(3);
    s.advisories[1] = {
      ...s.advisories[1]!,
      kev: [kevEntry("CVE-2020-11023")],
    } as (typeof s.advisories)[1];
    return s;
  };

  it("lists the entry of each advisory that has one under the table, and no others", async () => {
    renderWithProviders(<VulnerabilitiesSection vulnerabilities={withKev()} />);
    const entries = await screen.findByRole("region", {
      name: "Known exploited (CISA)",
    });
    expect(entries).toHaveTextContent("Advisory 2");
    expect(entries).toHaveTextContent("GHSA-2");
    expect(entries).toHaveTextContent("CVE-2020-11023");
    expect(entries).toHaveTextContent("Required action (CISA)");
    expect(entries).not.toHaveTextContent("Advisory 1");
    expect(entries).not.toHaveTextContent("Advisory 3");
  });

  it("adds nothing for a version with no entry", async () => {
    renderWithProviders(<VulnerabilitiesSection vulnerabilities={status(3)} />);
    await screen.findByText("Advisory 1");
    expect(document.querySelector("[data-slot=kev-entries]")).toBeNull();
  });

  it("credits CISA in the source line when the catalogue date is known", async () => {
    renderWithProviders(
      <VulnerabilitiesSection
        vulnerabilities={{
          ...withKev(),
          kev_as_of: recent.slice(0, 10),
          kev_synced_at: recent,
        }}
      />,
    );
    const footer = (await screen.findByText(/KEV catalog from/)).closest(
      "[data-slot=epss-footer]",
    )!;
    expect(
      within(footer as HTMLElement).getByRole("link", { name: /^CISA/ }),
    ).toHaveAttribute(
      "href",
      "https://www.cisa.gov/known-exploited-vulnerabilities-catalog",
    );
  });
});

describe("VulnerabilitiesSection severity breakdown", () => {
  function mixed() {
    const v = status(12);
    const severities = ["critical", "high", "high", "low"];
    v.advisories.forEach((a, i) => {
      a.severity = severities[i % severities.length]!;
    });
    return v; // 3 critical (1, 5, 9), 6 high, 3 low
  }

  it("counts each severity in the heading, most severe first, and filters the table by one", async () => {
    const { user } = renderWithProviders(
      <VulnerabilitiesSection vulnerabilities={mixed()} />,
    );
    await screen.findByText("Advisory 1");
    const levels = within(
      screen.getByRole("radiogroup", { name: "Show advisories by severity" }),
    )
      .getAllByRole("radio")
      .map((r) => r.getAttribute("aria-label") ?? r.textContent);
    expect(levels).toHaveLength(4);
    expect(levels.join("|")).toMatch(/All.*12.*Critical.*3.*High.*6.*Low.*3/);

    await user.click(screen.getByRole("radio", { name: /Critical/ }));
    expect(titles()).toEqual(["Advisory 1", "Advisory 5", "Advisory 9"]);
    expect(screen.queryByRole("button", { name: "Next page" })).toBeNull();

    await user.click(screen.getByRole("radio", { name: /All/ }));
    expect(screen.getByText("1 to 5 of 12")).toBeInTheDocument();
  });

  it("shows no breakdown when every advisory has the same severity", async () => {
    renderWithProviders(<VulnerabilitiesSection vulnerabilities={status(7)} />);
    await screen.findByText("Advisory 1");
    expect(screen.queryByRole("radiogroup")).toBeNull();
  });

  it("starts a newly chosen severity on its first page", async () => {
    const { user } = renderWithProviders(
      <VulnerabilitiesSection vulnerabilities={mixed()} />,
    );
    await screen.findByText("Advisory 1");
    await user.click(screen.getByRole("button", { name: "Next page" }));
    await user.click(screen.getByRole("radio", { name: /High/ }));
    expect(screen.getByText("1 to 5 of 6")).toBeInTheDocument();
  });

  it("clears the severity when a revealed advisory is hidden by it", async () => {
    const { user } = renderWithProviders(
      <VulnerabilitiesSection vulnerabilities={mixed()} />,
    );
    await screen.findByText("Advisory 1");
    await user.click(screen.getByRole("radio", { name: /Critical/ }));
    act(() => revealAdvisory("GHSA-12"));
    expect(await screen.findByText("Advisory 12")).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: /All/ })).toBeChecked();
  });

  it("says how many of an image's affected packages have a fix", async () => {
    const v = mixed();
    const pkg = (name: string, fixed_in?: string) => ({
      purl: `pkg:apk/alpine/${name}@1.0-r0`,
      name,
      version: "1.0-r0",
      fixed_in,
    });
    const advisories: AdvisoryDetail[] = v.advisories;
    advisories[0]!.packages = [pkg("pcre2", "1.1-r0"), pkg("zlib")];
    advisories[1]!.packages = [pkg("zlib", "1.2-r0"), pkg("musl")];
    renderWithProviders(
      <VulnerabilitiesSection vulnerabilities={{ ...v, advisories }} />,
    );
    expect(
      await screen.findByText("2 of 3 affected packages have a fix"),
    ).toBeInTheDocument();
  });
});

describe("VulnerabilitiesSection layer filter", () => {
  const L1 = `sha256:${"1".repeat(64)}`;
  const L2 = `sha256:${"2".repeat(64)}`;
  // Advisories 1 and 3 affect a package in L1; 2 and 3 one in L2.
  function layered() {
    const v = status(4);
    const pkg = (name: string, layer: string) => ({
      purl: `pkg:apk/alpine/${name}@1.0-r0`,
      name,
      version: "1.0-r0",
      layer,
    });
    const advisories: AdvisoryDetail[] = v.advisories;
    advisories[0]!.severity = "critical";
    advisories[0]!.packages = [pkg("musl", L1)];
    advisories[1]!.packages = [pkg("zlib", L2)];
    advisories[2]!.packages = [pkg("musl", L1), pkg("zlib", L2)];
    return { ...v, advisories };
  }

  it("shows only the layer's advisories behind a removable filter, with the layer's severity counts", async () => {
    const { user } = renderWithProviders(
      <VulnerabilitiesSection vulnerabilities={layered()} />,
    );
    await screen.findByText("Advisory 4");
    act(() => showLayerAdvisories({ digest: L1, step: 3 }));
    expect(titles()).toEqual(["Advisory 1", "Advisory 3"]);
    expect(scrollIntoView).toHaveBeenCalled();
    const levels = within(
      screen.getByRole("radiogroup", { name: "Show advisories by severity" }),
    )
      .getAllByRole("radio")
      .map((r) => r.getAttribute("aria-label") ?? r.textContent);
    expect(levels.join("|")).toMatch(/All.*2.*Critical.*1.*High.*1/);

    const filters = screen.getByRole("list", { name: "Advisory filters" });
    expect(filters).toHaveTextContent("Layer of step 3");
    await user.click(
      within(filters).getByRole("button", { name: /Layer of step 3/ }),
    );
    expect(titles()).toHaveLength(4);
    expect(screen.queryByRole("list", { name: "Advisory filters" })).toBeNull();
  });

  it("clears a picked severity when a layer is shown", async () => {
    const { user } = renderWithProviders(
      <VulnerabilitiesSection vulnerabilities={layered()} />,
    );
    await screen.findByText("Advisory 4");
    await user.click(screen.getByRole("radio", { name: /Critical/ }));
    act(() => showLayerAdvisories({ digest: L2, step: 4 }));
    expect(titles()).toEqual(["Advisory 2", "Advisory 3"]);
  });

  it("clears the layer when a revealed advisory is hidden by it", async () => {
    renderWithProviders(<VulnerabilitiesSection vulnerabilities={layered()} />);
    await screen.findByText("Advisory 4");
    act(() => showLayerAdvisories({ digest: L1, step: 3 }));
    act(() => revealAdvisory("GHSA-4"));
    expect(await screen.findByText("Advisory 4")).toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "Advisory filters" })).toBeNull();
  });

  it("names a package once when it is listed for more than one layer", async () => {
    const v = layered();
    v.advisories[1]!.packages = [
      ...v.advisories[1]!.packages!,
      { ...v.advisories[1]!.packages![0]!, layer: L1 },
    ];
    renderWithProviders(<VulnerabilitiesSection vulnerabilities={v} />);
    const row = (await screen.findByText("Advisory 2")).closest(
      '[data-slot="table-row"]',
    ) as HTMLElement;
    expect(row.textContent?.match(/zlib/g)).toHaveLength(1);
  });
});

describe("VulnerabilitiesSection container image", () => {
  it("says why an image has no result yet, never that it is clean", async () => {
    const cases = [
      ["pending", "sbom_pending", /SBOM is still being generated/],
      ["pending", "queued", /queued to be checked/],
      ["not_evaluated", "no_sbom", /No SBOM was generated.*doesn't mean/],
      ["not_evaluated", "sbom_failed", /couldn't be generated.*doesn't mean/],
    ] as const;
    for (const [state, reason, text] of cases) {
      const { unmount } = renderWithProviders(
        <VulnerabilitiesSection
          vulnerabilities={{
            status: "not_checked",
            reason: "English text the panel does not show",
            image: { state, reason },
          }}
        />,
      );
      expect(await screen.findByText(text)).toBeInTheDocument();
      expect(screen.queryByText(/No known advisories/)).toBeNull();
      unmount();
    }
  });

  it("notes a re-check and lists the packages not checked, by reason, on request", async () => {
    const image: ImageEvaluation = {
      state: "stale",
      awaiting: ["pkg:apk/wolfi/glibc@2.40-r1"],
      unevaluated: [
        {
          code: "covered_by_os_package",
          detail: "python3-jwt",
          purls: ["pkg:pypi/pyjwt@2.3.0"],
        },
        {
          code: "covered_by_os_package",
          detail: "python3-cryptography",
          purls: ["pkg:pypi/cryptography@3.4.8"],
        },
        {
          code: "generic_binary",
          detail: "node",
          purls: ["pkg:generic/node@22.1.0"],
        },
      ],
    };
    const v = { ...status(2), image };
    const { user } = renderWithProviders(
      <VulnerabilitiesSection vulnerabilities={v} />,
    );
    expect(
      await screen.findByText(/advisory data changed since this image/),
    ).toBeInTheDocument();
    const section = screen
      .getByRole("heading", { name: /Packages not checked/ })
      .closest("section")!;
    const reasons = within(section as HTMLElement)
      .getAllByRole("listitem")
      .map((li) => li.textContent);
    expect(reasons).toEqual([
      "1 package waits for its advisory data to finish syncing",
      "2 packages installed by operating system packages, which are checked instead",
      "1 program found by its files, not installed by a package manager",
    ]);
    expect(screen.queryByText("pyjwt 2.3.0")).toBeNull();

    await user.click(screen.getByRole("button", { name: "Show packages" }));
    expect(screen.getByText("pyjwt 2.3.0")).toBeInTheDocument();
    expect(screen.getByText("(python3-jwt)")).toBeInTheDocument();
    expect(screen.getByText("glibc 2.40-r1")).toBeInTheDocument();
    // A program's detail would only repeat its name.
    expect(screen.queryByText("(node)")).toBeNull();
  });

  it("lists the packages not checked under an image with no advisories too", async () => {
    renderWithProviders(
      <VulnerabilitiesSection
        vulnerabilities={{
          ...status(0),
          image: {
            state: "evaluated",
            unevaluated: [
              {
                code: "no_advisory_source",
                detail: "amzn",
                purls: ["pkg:rpm/amzn/bash@5.2"],
              },
            ],
          },
        }}
      />,
    );
    expect(await screen.findByText(/No known advisories/)).toBeInTheDocument();
    expect(
      screen.getByText("1 package from a source with no advisory data"),
    ).toBeInTheDocument();
  });
});
