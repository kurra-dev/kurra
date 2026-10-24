import { describe, expect, it } from "vitest";

import type { EpssReading } from "@/lib/epss";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { LikelihoodImpact } from "./index";

const reading = (
  tier: EpssReading["tier"],
  probability: number,
): EpssReading => ({
  cve: "CVE-2026-1234",
  probability,
  percentile: 0.9,
  tier,
  score_date: "2026-10-22",
});

describe("LikelihoodImpact", () => {
  it("labels severity How bad and likelihood How likely, then says what to do", () => {
    const { container } = renderWithProviders(
      <LikelihoodImpact
        severity="critical"
        reading={reading("very_high", 0.95)}
      />,
    );
    expect(container).toHaveTextContent("How bad");
    expect(container).toHaveTextContent("How likely");
    expect(
      container.querySelector("[data-slot=severity-pill]"),
    ).toHaveTextContent("Critical");
    expect(
      container.querySelector("[data-slot=likelihood-impact-priority]"),
    ).toHaveTextContent("Patch first");
  });

  it.each([
    ["moderate", "very_high", 0.95, "Likely to be attacked, limited impact"],
    ["moderate", "high", 0.7, "Likely to be attacked, limited impact"],
    ["high", "moderate", 0.3, "Severe but unlikely; schedule it"],
    ["high", "low", 0.1, "Severe but unlikely; schedule it"],
    ["low", "very_low", 0.001, "Low priority"],
  ] as const)("%s severity at %s", (severity, tier, p, line) => {
    const { container } = renderWithProviders(
      <LikelihoodImpact severity={severity} reading={reading(tier, p)} />,
    );
    expect(
      container.querySelector("[data-slot=likelihood-impact-priority]"),
    ).toHaveTextContent(line);
  });

  it("says patch first and why for an entry on the known-exploited list", () => {
    const { container } = renderWithProviders(
      <LikelihoodImpact
        severity="low"
        reading={reading("very_low", 0.001)}
        kev
      />,
    );
    expect(
      container.querySelector("[data-slot=likelihood-impact-priority]"),
    ).toHaveTextContent("Patch first");
    expect(
      container.querySelector("[data-slot=likelihood-impact-reason]"),
    ).toHaveTextContent("Listed as exploited in the wild by CISA.");
  });

  it("gives a known-exploited advisory its line even with no score and an unknown severity", () => {
    const { container } = renderWithProviders(
      <LikelihoodImpact severity="mystery" reading={undefined} kev />,
    );
    expect(container).toHaveTextContent("No EPSS score");
    expect(
      container.querySelector("[data-slot=likelihood-impact-priority]"),
    ).toHaveTextContent("Patch first");
  });

  it("has no reason line when the advisory is not on the list", () => {
    const { container } = renderWithProviders(
      <LikelihoodImpact severity="high" reading={reading("high", 0.7)} />,
    );
    expect(
      container.querySelector("[data-slot=likelihood-impact-reason]"),
    ).toBeNull();
  });

  it("has no priority line without a score", () => {
    const { container } = renderWithProviders(
      <LikelihoodImpact severity="high" reading={undefined} />,
    );
    expect(container).toHaveTextContent("No EPSS score");
    expect(
      container.querySelector("[data-slot=likelihood-impact-priority]"),
    ).toBeNull();
  });

  it("has no axe violations and no uncatalogued English", async () => {
    const { container } = renderWithProviders(
      <LikelihoodImpact severity="high" reading={reading("high", 0.7)} />,
      { locale: "en-XA" },
    );
    expect(await axe(container)).toHaveNoViolations();
    expect(untranslatedText(container)).toEqual([]);
  });
});
