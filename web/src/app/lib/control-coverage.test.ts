import { describe, expect, it } from "vitest";

import {
  COVERAGE_CONTROLS,
  COVERAGE_ECOSYSTEMS,
  causeOf,
  coverageOf,
  coveredBy,
  detailOf,
  notCoveredBy,
} from "./control-coverage";

describe("control coverage snapshot", () => {
  it("has every control for every ecosystem, with a level that means something", () => {
    expect(COVERAGE_ECOSYSTEMS.length).toBeGreaterThan(0);
    expect(new Set(COVERAGE_ECOSYSTEMS).size).toBe(COVERAGE_ECOSYSTEMS.length);
    expect(COVERAGE_CONTROLS.length).toBeGreaterThan(0);
    for (const eco of COVERAGE_ECOSYSTEMS) {
      for (const control of COVERAGE_CONTROLS) {
        expect(["covered", "partial", "not_covered"]).toContain(
          coverageOf(eco, control),
        );
        // Anything short of full coverage says how, or why not.
        if (coverageOf(eco, control) !== "covered") {
          expect(detailOf(eco, control)).not.toBe("");
        }
      }
    }
  });

  it("splits the ecosystems into covered (wholly or in part) and not covered, for every control", () => {
    for (const control of COVERAGE_CONTROLS) {
      const covered = coveredBy(control);
      const not = notCoveredBy(control);
      expect([...covered, ...not].sort()).toEqual(
        [...COVERAGE_ECOSYSTEMS].sort(),
      );
      for (const eco of covered)
        expect(coverageOf(eco, control)).not.toBe("not_covered");
      for (const eco of not)
        expect(coverageOf(eco, control)).toBe("not_covered");
    }
  });

  it("counts a partly covered ecosystem as covered, in the server's order", () => {
    const partly = COVERAGE_ECOSYSTEMS.flatMap((eco) =>
      COVERAGE_CONTROLS.filter((c) => coverageOf(eco, c) === "partial").map(
        (c) => [eco, c] as const,
      ),
    );
    expect(partly.length).toBeGreaterThan(0);
    for (const [eco, control] of partly) {
      expect(coveredBy(control)).toContain(eco);
    }
    for (const control of COVERAGE_CONTROLS) {
      const order = coveredBy(control).map((e) =>
        COVERAGE_ECOSYSTEMS.indexOf(e),
      );
      expect(order).toEqual([...order].sort((a, b) => a - b));
    }
  });

  it("says whose limit it is when a control does not run", () => {
    for (const eco of COVERAGE_ECOSYSTEMS) {
      for (const control of COVERAGE_CONTROLS) {
        const level = coverageOf(eco, control);
        const cause = causeOf(eco, control);
        // Not covered names the ecosystem or kurra; covered names no one.
        if (level === "not_covered")
          expect(["ecosystem", "kurra"]).toContain(cause);
        if (level === "covered") expect(cause).toBeUndefined();
      }
    }
    // Maven Central serves Sigstore bundles that a mirror does not verify: a gap. NuGet's protocol carries none: nothing
    // to use.
    expect(causeOf("maven", "build_attestation")).toBe("kurra");
    expect(causeOf("nuget", "build_attestation")).toBe("ecosystem");
  });

  it("treats an ecosystem or a control it does not know as not covered, with no cause", () => {
    expect(coverageOf("cobol", "minimum_age")).toBe("not_covered");
    expect(detailOf("cobol", "minimum_age")).toBe("");
    expect(causeOf("cobol", "minimum_age")).toBeUndefined();
  });
});
