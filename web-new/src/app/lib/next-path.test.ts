import { describe, expect, it } from "vitest";

import { consoleNextPath, safeNextPath } from "./next-path";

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

describe("consoleNextPath", () => {
  it.each([
    "/dashboard-new/",
    "/dashboard-new",
    "/dashboard-new/packages?q=lodash&ecosystem=npm",
    "/dashboard-new/terraform-authorize?redirect_uri=http%3A%2F%2Flocalhost%3A10000%2Flogin&state=s",
    "/dashboard-new/packages#top",
    "/dashboard/",
    "/dashboard/access/tokens",
    "/dashboard-new/some..thing",
  ])("accepts %s", (ok) => {
    expect(consoleNextPath(ok)).toBe(ok);
  });

  it.each([
    ["an absolute URL", "https://evil.example/dashboard-new/"],
    ["a host-only value", "evil.example"],
    ["a protocol-relative URL", "//evil.example"],
    [
      "a protocol-relative URL under the prefix",
      "//evil.example/dashboard-new/",
    ],
    ["a javascript URL", "javascript:alert(1)"],
    ["a backslash", "/dashboard-new/\\evil.example"],
    ["a leading backslash", "/\\evil.example"],
    ["a slash then backslash", "/\\/evil.example"],
    ["a tab that collapses to //", "/\t/evil.example"],
    ["a newline that collapses to //", "/\n/evil.example"],
    ["dot segments", "/dashboard-new/../evil"],
    ["dot segments past the console", "/dashboard-new/../../oauth/logout"],
    ["encoded dot segments", "/dashboard-new/%2e%2e/oauth/logout"],
    ["double-encoded dot segments", "/dashboard-new/%252e%252e/oauth/logout"],
    ["an encoded backslash dot segment", "/dashboard-new/%5c..%5cevil"],
    ["a single dot segment", "/dashboard-new/./x"],
    ["a malformed escape", "/dashboard-new/%E0%A4%A"],
    ["a prefix lookalike", "/dashboard-newer/x"],
    ["another classic-lookalike", "/dashboardx/"],
    ["an API path", "/api/v1/me"],
    ["the GitHub login", "/oauth/github/login"],
    ["the logout endpoint", "/oauth/logout"],
    ["the root", "/"],
    ["the sign-in page itself", "/dashboard-new/sign-in"],
    [
      "the sign-in page with a query",
      "/dashboard-new/sign-in?next=/dashboard-new/",
    ],
    ["the sign-in page with a trailing slash", "/dashboard-new/sign-in/"],
    ["the sign-in page in another case", "/Dashboard-New/Sign-In"],
    ["a non-string", 42],
    ["undefined", undefined],
    ["an empty string", ""],
  ])("rejects %s", (_name, bad) => {
    expect(consoleNextPath(bad)).toBeUndefined();
  });

  it("returns the stripped value", () => {
    expect(consoleNextPath("/dashboard-new/pack\tages")).toBe(
      "/dashboard-new/packages",
    );
  });
});
