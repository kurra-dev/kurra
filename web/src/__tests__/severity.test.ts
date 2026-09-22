import { describe, it, expect } from "vitest";

import { decisionAt, floorMergeSeverity, SEVERITY_RANK, isSeverityLevel } from "@/lib/severity";

describe("decisionAt", () => {
  // The wireframe's own worked example: npm quarantine at "high", block
  // at "critical" — matches enterprise/advisoryquarantine's real
  // evaluate.go statement-for-statement (see decisionAt's own doc).
  it("quarantines at/above the quarantine threshold, blocks at/above the block threshold", () => {
    expect(decisionAt("low", "high", "critical")).toBe("allow");
    expect(decisionAt("moderate", "high", "critical")).toBe("allow");
    expect(decisionAt("high", "high", "critical")).toBe("quarantine");
    expect(decisionAt("critical", "high", "critical")).toBe("block");
  });

  it("block catches its own threshold severity, not just stricter ones (the off-by-one evaluate.go's own comment flags)", () => {
    // block at "high" must block "high" findings themselves, not just
    // "critical" — a naive maxSeverity=blockAt would only block ranks
    // strictly above blockAt.
    expect(decisionAt("high", "low", "high")).toBe("block");
  });

  it("never blocks when block is unset — matches the backend's own unset default (maxSeverity=critical)", () => {
    expect(decisionAt("critical", "low", undefined)).toBe("quarantine");
  });

  it("treats an inverted block threshold (below quarantine) as unset, same as evaluate.go's own misconfiguration guard", () => {
    // block="low" while quarantine="high" is a real misconfiguration
    // (block should never be laxer than quarantine) — evaluate.go
    // treats this as if block were never set at all, rather than
    // producing a nonsensical "block at low, quarantine at high" policy.
    expect(decisionAt("critical", "high", "low")).toBe("quarantine");
  });

  it("allows anything below the quarantine threshold", () => {
    expect(decisionAt("low", "moderate", "critical")).toBe("allow");
  });
});

describe("SEVERITY_RANK", () => {
  it("orders low to critical strictly ascending", () => {
    expect(SEVERITY_RANK.low).toBeLessThan(SEVERITY_RANK.moderate);
    expect(SEVERITY_RANK.moderate).toBeLessThan(SEVERITY_RANK.high);
    expect(SEVERITY_RANK.high).toBeLessThan(SEVERITY_RANK.critical);
  });
});

describe("floorMergeSeverity", () => {
  // Mirrors internal/tenancy/tenancy_test.go's own cases — same
  // direction-critical logic, ported to the client for the settings
  // screen's live preview. Kept in lockstep deliberately: a passing
  // Go test and a passing TS test proving the identical behavior is
  // the whole point of duplicating this small function client-side.
  it("pulls a below-floor (or unset) tenant up to the org's floor", () => {
    expect(floorMergeSeverity("high", undefined)).toBe("high");
  });

  it("leaves a tenant already at the floor untouched", () => {
    expect(floorMergeSeverity("high", "high")).toBe("high");
  });

  it("leaves a tenant above the floor untouched", () => {
    expect(floorMergeSeverity("high", "critical")).toBe("critical");
  });

  it("overrides a tenant that dropped below the floor", () => {
    expect(floorMergeSeverity("high", "low")).toBe("high");
  });

  it("falls back to the tenant's value when the org's is malformed", () => {
    expect(floorMergeSeverity("crtical", "high")).toBe("high");
  });

  it("applies the org's floor outright when the tenant's value is malformed", () => {
    expect(floorMergeSeverity("critical", true)).toBe("critical");
  });

  it("is undefined when neither side has a valid value", () => {
    expect(floorMergeSeverity(undefined, undefined)).toBeUndefined();
  });
});

describe("isSeverityLevel", () => {
  it("accepts exactly the four real values", () => {
    expect(isSeverityLevel("low")).toBe(true);
    expect(isSeverityLevel("critical")).toBe(true);
  });

  it("rejects info (a real advisory severity, never a valid threshold) and anything else", () => {
    expect(isSeverityLevel("info")).toBe(false);
    expect(isSeverityLevel("crtical")).toBe(false);
    expect(isSeverityLevel(true)).toBe(false);
    expect(isSeverityLevel(undefined)).toBe(false);
  });
});
