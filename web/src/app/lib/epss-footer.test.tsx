import { describe, expect, it } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { EpssFooter } from "./epss-footer";

const daysAgo = (n: number) =>
  new Date(Date.now() - n * 24 * 60 * 60 * 1000).toISOString();
const footer = (container: HTMLElement) =>
  container.querySelector("[data-slot=epss-footer]");

describe("EpssFooter", () => {
  it("renders nothing when no source date is known", () => {
    const { container } = renderWithProviders(<EpssFooter />);
    expect(footer(container)).toBeNull();
  });

  it("credits FIRST with the score date", () => {
    const { container } = renderWithProviders(
      <EpssFooter epssAsOf="2026-10-22" epssSyncedAt={daysAgo(0)} />,
    );
    // An external link also carries visually hidden "opens in a new tab" text, so the sentence is matched around it.
    expect(footer(container)).toHaveTextContent(
      /EPSS scores from FIRST\.org.*, as of Oct 22, 2026\./,
    );
    expect(footer(container)).not.toHaveTextContent("KEV");
  });

  it("shows a known-exploited line on its own, crediting CISA and saying it is matched by CVE id", () => {
    const { container } = renderWithProviders(
      <EpssFooter kevAsOf="2026-10-23" kevSyncedAt={daysAgo(0)} />,
    );
    expect(footer(container)).toHaveTextContent(
      /KEV catalog from CISA.*, as of Oct 23, 2026, matched by CVE id\./,
    );
    const link = footer(container)!.querySelector("a")!;
    expect(link).toHaveTextContent(/^CISA/);
    expect(link.getAttribute("href")).toBe(
      "https://www.cisa.gov/known-exploited-vulnerabilities-catalog",
    );
    expect(footer(container)).not.toHaveTextContent("EPSS");
  });

  it("shows nothing about the catalogue when its date is unknown, rather than saying it is unavailable", () => {
    const { container } = renderWithProviders(
      <EpssFooter epssAsOf="2026-10-22" epssSyncedAt={daysAgo(0)} />,
    );
    expect(footer(container)).not.toHaveTextContent(/KEV|CISA|unavailable/);
  });

  it("shows every source it has, in one line", () => {
    const { container } = renderWithProviders(
      <EpssFooter
        epssAsOf="2026-10-22"
        epssSyncedAt={daysAgo(0)}
        kevAsOf="2026-10-23"
        kevSyncedAt={daysAgo(0)}
        osvCheckedAt={daysAgo(0)}
      />,
    );
    const text = footer(container)!.textContent ?? "";
    expect(text).toContain("EPSS scores from FIRST.org");
    expect(text).toContain("KEV catalog from CISA");
    expect(text).toContain("Advisory data as of");
    expect(text).not.toContain("out of date");
  });

  it("warns that data may be out of date when the catalogue sync has not confirmed it for over three days", () => {
    const { container } = renderWithProviders(
      <EpssFooter kevAsOf="2026-10-19" kevSyncedAt={daysAgo(5)} />,
    );
    expect(
      container.querySelector("[data-slot=epss-footer-stale]"),
    ).toHaveTextContent("Data may be out of date.");
  });

  it("does not warn when a catalogue that is days old was confirmed recently", () => {
    // The catalogue's own date can be old (CISA adds entries on working days); what matters is the sync.
    const { container } = renderWithProviders(
      <EpssFooter kevAsOf="2026-10-19" kevSyncedAt={daysAgo(0)} />,
    );
    expect(container.querySelector("[data-slot=epss-footer-stale]")).toBeNull();
  });

  it("has no axe violations and no uncatalogued English", async () => {
    const { container } = renderWithProviders(
      <EpssFooter
        epssAsOf="2026-10-22"
        epssSyncedAt={daysAgo(0)}
        kevAsOf="2026-10-23"
        kevSyncedAt={daysAgo(5)}
        osvCheckedAt={daysAgo(0)}
      />,
      { locale: "en-XA" },
    );
    expect(await axe(container)).toHaveNoViolations();
    expect(untranslatedText(container)).toEqual([]);
  });
});
