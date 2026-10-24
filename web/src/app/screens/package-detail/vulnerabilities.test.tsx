import { act, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";

import { revealAdvisory } from "./advisory-reveal";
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
