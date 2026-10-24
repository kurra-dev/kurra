import type { ReactNode } from "react";
import { renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { I18nProvider } from "@/lib/i18n";

import { EPSS_TIERS, type EpssReading } from "./epss";
import { useEpssMessages } from "./epss.messages";

const wrapper = ({ children }: { children?: ReactNode }) => (
  <I18nProvider syncDocument={false}>{children}</I18nProvider>
);
const messages = () =>
  renderHook(() => useEpssMessages(), { wrapper }).result.current;

const reading = (over: Partial<EpssReading> = {}): EpssReading => ({
  cve: "CVE-2026-1234",
  probability: 0.85,
  percentile: 0.98,
  tier: "critical_threat",
  score_date: "2026-10-22",
  ...over,
});

describe("percent", () => {
  it("words each form", () => {
    const m = messages();
    expect(m.percent(0.85, "critical_threat")).toBe("85%");
    expect(m.percent(0.57, "critical_threat")).toBe("57%");
    expect(m.percent(0.995, "critical_threat")).toBe("over 99%");
    expect(m.percent(0.004, "negligible")).toBe("less than 1%");
  });
});

describe("narrative", () => {
  it("says how likely and where it ranks", () => {
    expect(messages().narrative(reading())).toBe(
      "The estimated chance of CVE-2026-1234 being exploited in the next 30 days is 85%. That is more likely than 98% of tracked vulnerabilities.",
    );
  });

  it("does not claim more likely than 0%", () => {
    const text = messages().narrative(
      reading({ probability: 0.0004, percentile: 0.002, tier: "negligible" }),
    );
    expect(text).toContain("is less than 1%.");
    expect(text).toContain("among the least likely 1% of tracked");
    expect(text).not.toMatch(/more likely than 0/);
  });

  it("is hedged at the first percentile", () => {
    expect(
      messages().narrative(
        reading({ probability: 0.01, percentile: 0.01, tier: "routine" }),
      ),
    ).toContain("at least as likely as 1% of tracked");
  });
});

describe("tierCopy", () => {
  it("uses likelihood language only", () => {
    const m = messages();
    for (const tier of EPSS_TIERS) {
      const c = m.tierCopy(tier);
      const all = `${c.label} ${c.meaning} ${c.action}`;
      expect(c.label).not.toBe("");
      expect(c.meaning).not.toBe("");
      expect(c.action).not.toBe("");
      expect(all).not.toMatch(/danger|block|in the wild/i);
    }
    expect(m.tierCopy("critical_threat").action).toBe("Fix first.");
    expect(m.tierCopy("negligible").meaning).toContain("Under 1%");
  });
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
