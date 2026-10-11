import { describe, expect, it } from "vitest";

import { diffSettings } from "./settings-patch";

describe("diffSettings", () => {
  it("is empty when nothing changed, even for nested values in another key order", () => {
    expect(
      diffSettings(
        { a: 1, list: ["x"], map: { p: 1, q: 2 } },
        { a: 1, list: ["x"], map: { q: 2, p: 1 } },
      ),
    ).toEqual({});
  });

  it("carries a changed or new key with its value", () => {
    expect(diffSettings({ a: 1, b: 2 }, { a: 1, b: 3, c: true })).toEqual({
      b: 3,
      c: true,
    });
  });

  it("carries a removed key as null and never mentions an untouched one", () => {
    expect(diffSettings({ a: 1, b: 2, c: 3 }, { a: 1, c: 3 })).toEqual({
      b: null,
    });
  });

  it("treats a changed list as a changed key", () => {
    expect(diffSettings({ l: ["a"] }, { l: ["a", "b"] })).toEqual({
      l: ["a", "b"],
    });
  });
});
