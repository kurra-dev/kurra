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
    [0.57, "critical_threat", 57],
    [0.5, "critical_threat", 50],
    [0.4999999, "high_watch", 49],
    [0.1, "high_watch", 10],
    [0.09999999, "routine", 9],
    [0.01, "routine", 1],
    [0.00999999, "negligible", 0],
    [0.995, "critical_threat", 99],
    [1, "critical_threat", 100],
  ])("%s under %s shows %s", (p, tier, want) => {
    expect(displayPercent(p, tier)).toBe(want);
  });

  it("clamps into the tier, so the number cannot contradict it", () => {
    // 0.499999999 rounds to 50.000000 and would read 50% under High watch.
    expect(displayPercent(0.499999999, "high_watch")).toBe(49);
    expect(displayPercent(0.099999999, "routine")).toBe(9);
    expect(displayPercent(0.5, "high_watch")).toBe(49);
    expect(displayPercent(0.2, "critical_threat")).toBe(50);
    expect(displayPercent(0.3, "negligible")).toBe(0);
  });
});

describe("probabilityReading", () => {
  it("reads a number inside its tier", () => {
    expect(probabilityReading(0.85, "critical_threat")).toEqual({
      kind: "percent",
      value: 85,
    });
  });

  it("reads 99.5% and up as over 99%", () => {
    expect(probabilityReading(0.995, "critical_threat")).toEqual({
      kind: "over99",
    });
    expect(probabilityReading(0.9999, "critical_threat")).toEqual({
      kind: "over99",
    });
    expect(probabilityReading(0.994, "critical_threat")).toEqual({
      kind: "percent",
      value: 99,
    });
  });

  it("never reads negligible as 0%", () => {
    expect(probabilityReading(0.00999999, "negligible")).toEqual({
      kind: "under1",
    });
    expect(probabilityReading(0, "negligible")).toEqual({ kind: "under1" });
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
    ["critical", "critical_threat", "patch_first"],
    ["critical", "high_watch", "patch_first"],
    ["critical", "routine", "severe_unlikely"],
    ["critical", "negligible", "severe_unlikely"],
    ["high", "critical_threat", "patch_first"],
    ["high", "high_watch", "patch_first"],
    ["high", "routine", "severe_unlikely"],
    ["high", "negligible", "severe_unlikely"],
    ["moderate", "critical_threat", "likely_limited"],
    ["moderate", "high_watch", "likely_limited"],
    ["moderate", "routine", "low"],
    ["moderate", "negligible", "low"],
    ["low", "critical_threat", "likely_limited"],
    ["low", "high_watch", "likely_limited"],
    ["low", "routine", "low"],
    ["low", "negligible", "low"],
  ];
  it.each(rows)("%s severity at %s is %s", (severity, tier, want) => {
    expect(patchPriority(severity, tier)).toBe(want);
  });

  it("uses the source's own severity words", () => {
    expect(patchPriority("MEDIUM", "critical_threat")).toBe("likely_limited");
    expect(patchPriority("Important", "high_watch")).toBe("patch_first");
  });

  it("gives no line when either side is unknown", () => {
    expect(patchPriority("high", undefined)).toBeNull();
    expect(patchPriority("high", null)).toBeNull();
    expect(patchPriority(undefined, "critical_threat")).toBeNull();
    expect(patchPriority("catastrophic", "critical_threat")).toBeNull();
  });

  it("covers every tier", () => {
    for (const tier of EPSS_TIERS)
      expect(patchPriority("high", tier)).not.toBeNull();
  });
});

describe("isElevated", () => {
  it("is the top two tiers", () => {
    expect(EPSS_TIERS.filter(isElevated)).toEqual([
      "critical_threat",
      "high_watch",
    ]);
    expect(isElevated(undefined)).toBe(false);
  });
});

describe("compareProbability", () => {
  const at = (probability: number): EpssReading => ({
    cve: "CVE-2026-1",
    probability,
    percentile: 0.5,
    tier: "routine",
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
