import { describe, expect, it } from "vitest";

import {
  COVERAGE_CONTROLS,
  COVERAGE_ECOSYSTEMS,
  causeOf,
  coverageNeedsShown,
  coverageOf,
  coveredBy,
  detailOf,
  needsOf,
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
    // A Docker image can be signed with Notation or a cosign key, which a mirror does not check: a gap. NuGet's protocol
    // carries no attestation: nothing to use.
    expect(causeOf("docker", "registry_signature")).toBe("kurra");
    expect(causeOf("nuget", "build_attestation")).toBe("ecosystem");
  });

  it("says what a check needs, only for a check that runs", () => {
    // Attestations come from the public registry; a signature is judged against keys the tenant registers.
    expect(needsOf("npm", "build_attestation")).toEqual(["public_upstream"]);
    expect(needsOf("maven", "registry_signature")).toEqual(["keys"]);
    expect(needsOf("npm", "registry_signature")).toEqual([]);
    for (const eco of COVERAGE_ECOSYSTEMS) {
      for (const control of COVERAGE_CONTROLS) {
        if (coverageOf(eco, control) === "not_covered")
          expect(needsOf(eco, control)).toEqual([]);
      }
    }
  });

  it("lists, for a legend, only the needs some cell of the table shows", () => {
    // The table is the mirrors': keys and public upstream appear, and the enterprise build's check is a hosted one.
    expect(coverageNeedsShown()).toEqual(["keys", "public_upstream"]);
  });

  it("treats an ecosystem or a control it does not know as not covered, with no cause or needs", () => {
    expect(coverageOf("cobol", "minimum_age")).toBe("not_covered");
    expect(detailOf("cobol", "minimum_age")).toBe("");
    expect(causeOf("cobol", "minimum_age")).toBeUndefined();
    expect(needsOf("cobol", "minimum_age")).toEqual([]);
  });
});
