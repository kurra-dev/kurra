import { describe, expect, it } from "vitest";

import { catalogEcosystem, splitCatalogEcosystem } from "./ecosystem-id";

describe("catalogEcosystem", () => {
  it("adds the hosted suffix for a hosted package only, once", () => {
    expect(catalogEcosystem("npm", true)).toBe("npm-published");
    expect(catalogEcosystem("npm-published", true)).toBe("npm-published");
    expect(catalogEcosystem("npm", false)).toBe("npm");
    expect(catalogEcosystem("npm")).toBe("npm");
  });
});

describe("splitCatalogEcosystem", () => {
  it("splits a hosted id into the ecosystem and hosted, and leaves any other as it is", () => {
    expect(splitCatalogEcosystem("pypi-published")).toEqual({
      ecosystem: "pypi",
      hosted: true,
    });
    expect(splitCatalogEcosystem("pypi")).toEqual({
      ecosystem: "pypi",
      hosted: false,
    });
    expect(splitCatalogEcosystem("-published")).toEqual({
      ecosystem: "-published",
      hosted: false,
    });
    expect(splitCatalogEcosystem("")).toEqual({ ecosystem: "", hosted: false });
  });

  it("undoes catalogEcosystem", () => {
    for (const hosted of [true, false]) {
      expect(splitCatalogEcosystem(catalogEcosystem("maven", hosted))).toEqual({
        ecosystem: "maven",
        hosted,
      });
    }
  });
});
