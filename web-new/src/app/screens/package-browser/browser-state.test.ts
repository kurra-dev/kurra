import { describe, expect, it } from "vitest";

import {
  browserMode,
  buildFilter,
  hasSearched,
  hasSelection,
  rowId,
} from "./browser-state";

const none = new Set<string>();

describe("browserMode", () => {
  it("is unselected with no query, no pills and no selection", () => {
    expect(browserMode("", none)).toBe("unselected");
    expect(browserMode("   ", none)).toBe("unselected");
  });
  it("is results once a query is typed or a pill is on", () => {
    expect(browserMode("lodash", none)).toBe("results");
    expect(browserMode("", new Set(["npm"]))).toBe("results");
  });
  it("is selected when ecosystem and name are both set, whatever the query", () => {
    expect(browserMode("", none, { ecosystem: "npm", name: "lodash" })).toBe(
      "selected",
    );
    expect(
      browserMode("x", new Set(["npm"]), { ecosystem: "npm", name: "lodash" }),
    ).toBe("selected");
  });
  it("needs both ecosystem and name to count as a selection", () => {
    expect(hasSelection({ ecosystem: "npm" })).toBe(false);
    expect(hasSelection({ name: "lodash" })).toBe(false);
    expect(browserMode("", none, { ecosystem: "npm" })).toBe("unselected");
  });
});

describe("hasSearched", () => {
  it("counts a query or a pill", () => {
    expect(hasSearched("a", none)).toBe(true);
    expect(hasSearched("", new Set(["go"]))).toBe(true);
    expect(hasSearched("", none)).toBe(false);
  });
});

describe("buildFilter", () => {
  it("parses qualifiers from the query", () => {
    expect(buildFilter("ecosystem:npm left pad", none)).toEqual({
      ecosystem: "npm",
      name: "left pad",
    });
  });
  it("lets pills win over a typed ecosystem qualifier, sorted for a stable cache key", () => {
    expect(
      buildFilter("ecosystem:go", new Set(["pypi", "npm"])).ecosystem,
    ).toBe("npm,pypi");
  });
  it("keeps other qualifiers when pills are on", () => {
    expect(buildFilter("-name:test", new Set(["npm"]))).toEqual({
      not_name: "test",
      ecosystem: "npm",
    });
  });
});

describe("rowId", () => {
  it("is unique per ecosystem and name", () => {
    expect(rowId({ ecosystem: "npm", name: "a" })).not.toBe(
      rowId({ ecosystem: "pypi", name: "a" }),
    );
  });
});
