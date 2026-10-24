import { describe, expect, it } from "vitest";

import type { EpssReading } from "@/lib/epss";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { EpssMeter } from "./index";

const reading: EpssReading = {
  cve: "CVE-2026-1234",
  probability: 0.95,
  percentile: 0.98,
  tier: "very_high",
  score_date: "2026-10-22",
};

describe("EpssMeter", () => {
  it("is named by the narrative and repeats both numbers as text", () => {
    const { container, getByRole } = renderWithProviders(
      <EpssMeter reading={reading} />,
    );
    expect(getByRole("img")).toHaveAccessibleName(
      "The estimated chance of CVE-2026-1234 being exploited in the next 30 days is 95%. That is more likely than 98% of tracked vulnerabilities.",
    );
    expect(container).toHaveTextContent("Probability 95%");
    expect(container).toHaveTextContent("Percentile 98%");
  });

  it("draws the fill at the probability and the mark at the percentile", () => {
    const { container } = renderWithProviders(<EpssMeter reading={reading} />);
    const fill = container.querySelector<HTMLElement>(
      "[data-slot=epss-meter-fill]",
    )!;
    const mark = container.querySelector<HTMLElement>(
      "[data-slot=epss-meter-mark]",
    )!;
    expect(fill.style.width).toContain("95%");
    expect(mark.style.insetInlineStart).toContain("98%");
  });

  it("states a bottom-percentile reading without claiming 0%", () => {
    const { container } = renderWithProviders(
      <EpssMeter
        reading={{
          ...reading,
          probability: 0.0004,
          percentile: 0.002,
          tier: "very_low",
        }}
      />,
    );
    expect(container).toHaveTextContent("Probability less than 1%");
    expect(container).toHaveTextContent("Percentile less than 1%");
  });

  it("has no axe violations and no uncatalogued English", async () => {
    const { container } = renderWithProviders(<EpssMeter reading={reading} />, {
      locale: "en-XA",
    });
    expect(await axe(container)).toHaveNoViolations();
    expect(untranslatedText(container)).toEqual([]);
  });
});
