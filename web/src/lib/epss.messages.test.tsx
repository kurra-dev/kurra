import type { ReactNode } from "react";
import { renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { I18nProvider } from "@/lib/i18n";

import { EPSS_TIERS, type EpssReading, type EpssTier } from "./epss";
import { useEpssMessages } from "./epss.messages";

const wrapper = ({ children }: { children?: ReactNode }) => (
  <I18nProvider syncDocument={false}>{children}</I18nProvider>
);
const messages = () =>
  renderHook(() => useEpssMessages(), { wrapper }).result.current;

const reading = (over: Partial<EpssReading> = {}): EpssReading => ({
  cve: "CVE-2026-1234",
  probability: 0.95,
  percentile: 0.98,
  tier: "very_high",
  score_date: "2026-10-22",
  ...over,
});

describe("percent", () => {
  it("words each form", () => {
    const m = messages();
    expect(m.percent(0.95, "very_high")).toBe("95%");
    expect(m.percent(0.57, "high")).toBe("57%");
    expect(m.percent(0.995, "very_high")).toBe("over 99%");
    expect(m.percent(0.004, "very_low")).toBe("less than 1%");
  });
});

describe("narrative", () => {
  it("says how likely and where it ranks", () => {
    expect(messages().narrative(reading())).toBe(
      "The estimated chance of CVE-2026-1234 being exploited in the next 30 days is 95%. That is more likely than 98% of tracked vulnerabilities.",
    );
  });

  it("does not claim more likely than 0%", () => {
    const text = messages().narrative(
      reading({ probability: 0.0004, percentile: 0.002, tier: "very_low" }),
    );
    expect(text).toContain("is less than 1%.");
    expect(text).toContain("among the least likely 1% of tracked");
    expect(text).not.toMatch(/more likely than 0/);
  });

  it("is hedged at the first percentile", () => {
    expect(
      messages().narrative(
        reading({ probability: 0.01, percentile: 0.01, tier: "very_low" }),
      ),
    ).toContain("at least as likely as 1% of tracked");
  });
});

describe("tierCopy", () => {
  it("uses likelihood language only", () => {
    const m = messages();
    for (const tier of EPSS_TIERS) {
      const c = m.tierCopy(tier);
      const all = `${c.label} ${c.range} ${c.meaning} ${c.action}`;
      expect(c.label).not.toBe("");
      expect(c.range).not.toBe("");
      expect(c.meaning).not.toBe("");
      expect(c.action).not.toBe("");
      expect(all).not.toMatch(
        /danger|block|threat|critical|in the wild|exploited in/i,
      );
    }
  });

  it.each<[EpssTier, string, string, string, string]>([
    [
      "very_high",
      "Very high",
      "90% or more",
      "Very high likelihood of exploitation (90% or more in the next 30 days).",
      "Fix first.",
    ],
    [
      "high",
      "High",
      "50-89%",
      "High likelihood (50-89% in the next 30 days).",
      "Fix soon.",
    ],
    [
      "moderate",
      "Moderate",
      "20-49%",
      "Moderate likelihood (20-49%).",
      "Plan the fix.",
    ],
    [
      "low",
      "Low",
      "5-19%",
      "Low likelihood (5-19%).",
      "Handle in normal maintenance.",
    ],
    [
      "very_low",
      "Very low",
      "under 5%",
      "Very low likelihood (under 5%).",
      "Low priority.",
    ],
  ])(
    "words %s as label, range, meaning and action",
    (tier, label, range, meaning, action) => {
      const m = messages();
      expect(m.tierCopy(tier)).toEqual({ label, range, meaning, action });
      expect(m.tierWithRange(tier)).toBe(`${label}, ${range}`);
    },
  );
});

describe("elevatedCount", () => {
  it("is hedged and plural-aware", () => {
    const m = messages();
    expect(m.elevatedCount(1)).toBe(
      "1 advisory with a high exploit-likelihood score",
    );
    expect(m.elevatedCount(3)).toBe(
      "3 advisories with a high exploit-likelihood score",
    );
  });
});
