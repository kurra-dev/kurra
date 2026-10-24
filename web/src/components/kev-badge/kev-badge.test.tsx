import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { KevBadge, kevBadgeVariants } from "./index";

const entries = (...cves: string[]) => cves.map((cve) => ({ cve }));
const badge = (container: HTMLElement) =>
  container.querySelector("[data-slot=kev-badge]")!;

describe("KevBadge", () => {
  it("says who lists it, with a glyph, never colour alone", () => {
    const { container } = renderWithProviders(
      <KevBadge entries={entries("CVE-2020-11023")} />,
    );
    expect(badge(container)).toHaveTextContent("Known exploited (CISA)");
    expect(badge(container).querySelector("svg")).not.toBeNull();
    expect(badge(container).textContent).not.toMatch(/blocked/i);
  });

  it("renders nothing for no entry, rather than a negative badge", () => {
    for (const e of [undefined, null, []]) {
      const { container, unmount } = renderWithProviders(
        <KevBadge entries={e} />,
      );
      expect(badge(container)).toBeNull();
      unmount();
    }
  });

  it("names the catalogue and the CVE to assistive technology", () => {
    const { container } = renderWithProviders(
      <KevBadge entries={entries("CVE-2020-11023")} />,
    );
    expect(badge(container).querySelector(".sr-only")?.textContent).toContain(
      "CISA Known Exploited Vulnerabilities list: CVE-2020-11023",
    );
  });

  it("counts the other entries visibly and in its spoken name", () => {
    const { container } = renderWithProviders(
      <KevBadge
        entries={entries("CVE-2020-11023", "CVE-2021-1", "CVE-2022-2")}
      />,
    );
    expect(badge(container)).toHaveTextContent("+2");
    expect(badge(container).querySelector(".sr-only")?.textContent).toContain(
      "CVE-2020-11023 and 2 more",
    );
    // The visible "+2" is hidden from assistive technology so it is not read twice.
    expect(
      badge(container).querySelector("[aria-hidden=true].tabular-nums"),
    ).toHaveTextContent("+2");
  });

  it("shows no count for a single entry", () => {
    const { container } = renderWithProviders(
      <KevBadge entries={entries("CVE-2020-11023")} />,
    );
    expect(badge(container).textContent).not.toContain("+");
  });

  it("explains itself in the tooltip on focus, attributing the claim to CISA", async () => {
    const { container, user } = renderWithProviders(
      <KevBadge entries={entries("CVE-2020-11023")} />,
    );
    await user.tab();
    expect(badge(container)).toHaveFocus();
    expect(
      await screen.findByRole("tooltip", {
        name: "CISA lists CVE-2020-11023 as exploited in the wild.",
      }),
    ).toBeInTheDocument();
  });

  it("is not focusable without its tooltip", () => {
    const { container } = renderWithProviders(
      <KevBadge entries={entries("CVE-2020-11023")} tip={false} />,
    );
    expect(badge(container)).not.toHaveAttribute("tabindex");
  });

  it("keeps the shape and forced-colours handling of the other pills", () => {
    const classes = kevBadgeVariants();
    expect(classes).toContain("forced-colors:bg-transparent");
    expect(classes).toContain("rounded-control");
    expect(classes).toContain("text-kev");
    expect(classes).toContain("bg-kev-bg");
    expect(classes).toContain("border-kev-bd");
  });

  it("uses a glyph that is not one of the reserved decision glyphs", () => {
    const { container } = renderWithProviders(
      <KevBadge entries={entries("CVE-2020-11023")} />,
    );
    expect(
      container.querySelector(
        "svg.lucide-circle-check, svg.lucide-square-pause, svg.lucide-circle-slash",
      ),
    ).toBeNull();
    expect(container.querySelector("svg.lucide-flame")).not.toBeNull();
  });

  it("has no axe violations", async () => {
    const { container } = renderWithProviders(
      <div>
        <KevBadge entries={entries("CVE-2020-11023")} />
        <KevBadge entries={entries("CVE-2020-11023", "CVE-2021-1")} />
        <KevBadge entries={entries("CVE-2020-11023")} tip={false} />
      </div>,
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("leaves no English outside the catalog", () => {
    const { container } = renderWithProviders(
      <div>
        <KevBadge entries={entries("CVE-2020-11023")} />
        <KevBadge entries={entries("CVE-2020-11023", "CVE-2021-1")} />
      </div>,
      { locale: "en-XA" },
    );
    expect(untranslatedText(container)).toEqual([]);
  });
});
