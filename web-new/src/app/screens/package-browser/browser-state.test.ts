import { describe, expect, it } from "vitest";

import { browserMode, hasSearched, hasSelection, rowId } from "./browser-state";

describe("browserMode", () => {
  it("is unselected with no query and no selection", () => {
    expect(browserMode("")).toBe("unselected");
    expect(browserMode("   ")).toBe("unselected");
  });
  it("is results once there is query text, an ecosystem qualifier included", () => {
    expect(browserMode("lodash")).toBe("results");
    expect(browserMode("ecosystem:npm")).toBe("results");
  });
  it("is selected when ecosystem and name are both set, whatever the query", () => {
    expect(browserMode("", { ecosystem: "npm", name: "lodash" })).toBe(
      "selected",
    );
    expect(browserMode("x", { ecosystem: "npm", name: "lodash" })).toBe(
      "selected",
    );
  });
  it("needs both ecosystem and name to count as a selection", () => {
    expect(hasSelection({ ecosystem: "npm" })).toBe(false);
    expect(hasSelection({ name: "lodash" })).toBe(false);
    expect(browserMode("", { ecosystem: "npm" })).toBe("unselected");
  });
});

describe("hasSearched", () => {
  it("counts non-blank text only", () => {
    expect(hasSearched("a")).toBe(true);
    expect(hasSearched("ecosystem:go")).toBe(true);
    expect(hasSearched("  ")).toBe(false);
  });
});

describe("rowId", () => {
  it("is unique per ecosystem and name", () => {
    expect(rowId({ ecosystem: "npm", name: "a" })).not.toBe(
      rowId({ ecosystem: "pypi", name: "a" }),
    );
  });
});
