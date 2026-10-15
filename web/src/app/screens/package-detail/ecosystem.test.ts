import { describe, expect, it } from "vitest";

import {
  ecosystemName,
  isPublishedWithProvenance,
  tileProps,
} from "./ecosystem";

describe("a file published to a hosted registry", () => {
  it.each([
    ["npm-published", "npm", "npm"],
    ["pypi-published", "pypi", "PyPI"],
    ["maven-published", "maven", "Maven"],
  ])("%s gets the %s tile and name", (ecosystem, tile, name) => {
    expect(tileProps(ecosystem)).toEqual({ ecosystem: tile });
    expect(ecosystemName(ecosystem)).toBe(name);
  });

  it("names an unknown ecosystem as sent", () => {
    expect(tileProps("cobol-published")).toEqual({
      ecosystem: "unknown",
      name: "cobol-published",
    });
    expect(ecosystemName("cobol-published")).toBe("cobol-published");
  });

  it("checks a provenance bundle at publish for npm, PyPI and Maven only", () => {
    for (const e of ["npm-published", "pypi-published", "maven-published"]) {
      expect(isPublishedWithProvenance(e)).toBe(true);
    }
    for (const e of ["npm", "pypi", "maven", "cargo", "toString", ""]) {
      expect(isPublishedWithProvenance(e)).toBe(false);
    }
  });
});
