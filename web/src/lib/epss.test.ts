import { describe, expect, it } from "vitest";

import {
  EPSS_TIERS,
  compareProbability,
  displayPercent,
  isElevated,
  isStale,
  patchPriority,
  percentileReading,
  probabilityReading,
  type EpssReading,
  type EpssTier,
} from "./epss";

describe("displayPercent", () => {
  it.each<[number, EpssTier, number]>([
    // 0.57 * 100 is 56.99999999999999; a bare floor would show 56.
    [0.57, "high", 57],
    [0.9, "very_high", 90],
    [0.8999999, "high", 89],
    [0.5, "high", 50],
    [0.4999999, "moderate", 49],
    [0.2, "moderate", 20],
    [0.1999999, "low", 19],
    [0.05, "low", 5],
    [0.0499999, "very_low", 4],
    [0.00999999, "very_low", 0],
    [0.995, "very_high", 99],
    [1, "very_high", 100],
  ])("%s under %s shows %s", (p, tier, want) => {
    expect(displayPercent(p, tier)).toBe(want);
  });

  it("clamps into the tier, so the number cannot contradict it", () => {
    // 0.899999999 rounds to 90.000000 and would read 90% under High.
    expect(displayPercent(0.899999999, "high")).toBe(89);
    expect(displayPercent(0.499999999, "moderate")).toBe(49);
    expect(displayPercent(0.199999999, "low")).toBe(19);
    expect(displayPercent(0.049999999, "very_low")).toBe(4);
    expect(displayPercent(0.9, "high")).toBe(89);
    expect(displayPercent(0.2, "very_high")).toBe(90);
    expect(displayPercent(0.3, "very_low")).toBe(4);
  });
});

describe("probabilityReading", () => {
  it("reads a number inside its tier", () => {
    expect(probabilityReading(0.95, "very_high")).toEqual({
      kind: "percent",
      value: 95,
    });
    expect(probabilityReading(0.3, "moderate")).toEqual({
      kind: "percent",
      value: 30,
    });
    expect(probabilityReading(0.03, "very_low")).toEqual({
      kind: "percent",
      value: 3,
    });
  });

  it("reads 99.5% and up as over 99%", () => {
    expect(probabilityReading(0.995, "very_high")).toEqual({
      kind: "over99",
    });
    expect(probabilityReading(0.9999, "very_high")).toEqual({
      kind: "over99",
    });
    expect(probabilityReading(0.994, "very_high")).toEqual({
      kind: "percent",
      value: 99,
    });
  });

  it("never reads below 1% as 0%", () => {
    expect(probabilityReading(0.00999999, "very_low")).toEqual({
      kind: "under1",
    });
    expect(probabilityReading(0, "very_low")).toEqual({ kind: "under1" });
  });
});

describe("percentileReading", () => {
  it("floors without a tier clamp", () => {
    expect(percentileReading(0.98)).toEqual({ kind: "more-than", value: 98 });
    expect(percentileReading(0.57)).toEqual({ kind: "more-than", value: 57 });
  });

  it("is among the least likely below the 1st percentile", () => {
    expect(percentileReading(0)).toEqual({ kind: "least-likely" });
    expect(percentileReading(0.00999999)).toEqual({ kind: "least-likely" });
  });

  it("claims only at least as likely at the 1st percentile", () => {
    expect(percentileReading(0.01)).toEqual({ kind: "at-least", value: 1 });
  });

  it("tops out at 99", () => {
    expect(percentileReading(1)).toEqual({ kind: "more-than", value: 99 });
  });
});

describe("patchPriority", () => {
  const rows: [string, EpssTier, string][] = [
    ["critical", "very_high", "patch_first"],
    ["critical", "high", "patch_first"],
    ["critical", "moderate", "severe_unlikely"],
    ["critical", "low", "severe_unlikely"],
    ["critical", "very_low", "severe_unlikely"],
    ["high", "very_high", "patch_first"],
    ["high", "high", "patch_first"],
    ["high", "moderate", "severe_unlikely"],
    ["high", "low", "severe_unlikely"],
    ["high", "very_low", "severe_unlikely"],
    ["moderate", "very_high", "likely_limited"],
    ["moderate", "high", "likely_limited"],
    ["moderate", "moderate", "low"],
    ["moderate", "low", "low"],
    ["moderate", "very_low", "low"],
    ["low", "very_high", "likely_limited"],
    ["low", "high", "likely_limited"],
    ["low", "moderate", "low"],
    ["low", "low", "low"],
    ["low", "very_low", "low"],
  ];
  it.each(rows)("%s severity at %s is %s", (severity, tier, want) => {
    expect(patchPriority(severity, tier)).toBe(want);
  });

  it("is patch first for an entry on the known-exploited list, whatever else is known", () => {
    expect(patchPriority("low", "very_low", true)).toBe("patch_first");
    expect(patchPriority("moderate", "low", true)).toBe("patch_first");
    // No score and an unrecognised severity would otherwise give no line at all.
    expect(patchPriority("high", undefined, true)).toBe("patch_first");
    expect(patchPriority("something else", null, true)).toBe("patch_first");
    expect(patchPriority(undefined, undefined, true)).toBe("patch_first");
    // The flag defaults off, so every existing call keeps its answer.
    expect(patchPriority("high", undefined)).toBeNull();
    expect(patchPriority("low", "very_low", false)).toBe("low");
  });

  it("uses the source's own severity words", () => {
    expect(patchPriority("MEDIUM", "very_high")).toBe("likely_limited");
    expect(patchPriority("Important", "high")).toBe("patch_first");
  });

  it("gives no line when either side is unknown", () => {
    expect(patchPriority("high", undefined)).toBeNull();
    expect(patchPriority("high", null)).toBeNull();
    expect(patchPriority(undefined, "very_high")).toBeNull();
    expect(patchPriority("catastrophic", "very_high")).toBeNull();
  });

  it("covers every tier", () => {
    for (const tier of EPSS_TIERS)
      expect(patchPriority("high", tier)).not.toBeNull();
  });
});

describe("isElevated", () => {
  it("is the top two tiers, 50% and up", () => {
    expect(EPSS_TIERS.filter(isElevated)).toEqual(["very_high", "high"]);
    expect(isElevated(undefined)).toBe(false);
  });
});

describe("compareProbability", () => {
  const at = (probability: number): EpssReading => ({
    cve: "CVE-2026-1",
    probability,
    percentile: 0.5,
    tier: "moderate",
    score_date: "2026-10-22",
  });
  it("orders by probability", () => {
    expect(compareProbability(at(0.2), at(0.1))).toBeGreaterThan(0);
    expect(compareProbability(at(0.1), at(0.2))).toBeLessThan(0);
  });
  it("treats unscored as equal, for the caller to place", () => {
    expect(compareProbability(undefined, at(0.1))).toBe(0);
    expect(compareProbability(undefined, undefined)).toBe(0);
  });
});

describe("isStale", () => {
  const now = Date.parse("2026-10-24T12:00:00Z");
  it("flags data older than three days", () => {
    expect(isStale("2026-10-24T00:00:00Z", now)).toBe(false);
    expect(isStale("2026-10-21T12:00:00Z", now)).toBe(false);
    expect(isStale("2026-10-21T11:59:00Z", now)).toBe(true);
    expect(isStale("2026-10-22", now)).toBe(false);
    expect(isStale("2026-10-20", now)).toBe(true);
  });
  it("treats an unparseable date as stale", () => {
    expect(isStale("nope", now)).toBe(true);
  });
});
