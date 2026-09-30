import { describe, expect, it } from "vitest";

import { safeNextPath } from "./next-path";

// Regression for the open-redirect fix (security audit finding 6): the WHATWG URL parser strips ASCII
// tab, newline and CR before parsing, so a value passing a naive "/" and "//" prefix check can still
// collapse into a protocol-relative "//evil.com" once navigated to.
describe("safeNextPath", () => {
  it("accepts an ordinary app-relative path", () => {
    expect(safeNextPath("/dashboard/")).toBe("/dashboard/");
    expect(safeNextPath("/dashboard-new/packages?q=x")).toBe(
      "/dashboard-new/packages?q=x",
    );
  });

  it("rejects a protocol-relative path", () => {
    expect(safeNextPath("//evil.com")).toBeUndefined();
  });

  it("rejects a value with an embedded backslash", () => {
    expect(safeNextPath("/\\evil.com")).toBeUndefined();
  });

  it("rejects a value not starting with /", () => {
    expect(safeNextPath("evil.com")).toBeUndefined();
    expect(safeNextPath("https://evil.com")).toBeUndefined();
  });

  it("rejects non-string input", () => {
    expect(safeNextPath(undefined)).toBeUndefined();
    expect(safeNextPath(42)).toBeUndefined();
  });

  it("strips tab, newline and CR and re-validates the stripped form", () => {
    expect(safeNextPath("/\t/evil.com")).toBeUndefined();
    expect(safeNextPath("/\n/evil.com")).toBeUndefined();
    expect(safeNextPath("/\r/evil.com")).toBeUndefined();
  });

  it("returns the stripped value for a path that stays safe", () => {
    expect(safeNextPath("/dash\tboard/")).toBe("/dashboard/");
  });
});
