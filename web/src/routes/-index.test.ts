import { describe, expect, it } from "vitest";

import { safeNextPath } from "./index";

// Regression test for the open-redirect fix (the 2026-09-28 security audit
// Finding 6): the WHATWG URL parser (what window.location.href actually
// uses) strips ASCII tab/newline/CR before parsing, so a raw value that
// passes a naive "/", "//" prefix check can still collapse into a
// protocol-relative "//evil.com" once navigated to.
describe("safeNextPath", () => {
  it("accepts an ordinary app-relative path", () => {
    expect(safeNextPath("/dashboard/")).toBe("/dashboard/");
    expect(safeNextPath("/packages")).toBe("/packages");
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

  it("strips embedded tab/newline/CR and re-validates the stripped form", () => {
    // "/\t/evil.com" collapses to "//evil.com" once the WHATWG parser
    // strips the tab — must be rejected, not returned as-is.
    expect(safeNextPath("/\t/evil.com")).toBeUndefined();
    expect(safeNextPath("/\n/evil.com")).toBeUndefined();
    expect(safeNextPath("/\r/evil.com")).toBeUndefined();
  });

  it("returns the stripped value for a path that stays safe after stripping", () => {
    // A tab in the middle of an otherwise-safe path doesn't create a
    // "//" prefix once stripped — still returned, just cleaned up,
    // proving the caller gets the sanitized value rather than the
    // rejected/accepted-as-is original.
    expect(safeNextPath("/dash\tboard/")).toBe("/dashboard/");
  });
});
