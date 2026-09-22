import { describe, expect, it } from "vitest";

import { isSafeHttpUrl } from "./format";

// Regression test for the advisory-link XSS fix
// (the 2026-09-22 security audit Finding 11): a.url comes straight
// off a third-party advisory feed, not something kurra generates.
describe("isSafeHttpUrl", () => {
  it("accepts http/https URLs", () => {
    expect(isSafeHttpUrl("https://nvd.nist.gov/vuln/detail/CVE-2024-0001")).toBe(true);
    expect(isSafeHttpUrl("http://example.com/advisory")).toBe(true);
  });

  it("rejects a javascript: URI", () => {
    expect(isSafeHttpUrl("javascript:alert(document.cookie)")).toBe(false);
  });

  it("rejects other non-http(s) schemes", () => {
    expect(isSafeHttpUrl("data:text/html,<script>alert(1)</script>")).toBe(false);
    expect(isSafeHttpUrl("file:///etc/passwd")).toBe(false);
    expect(isSafeHttpUrl("vbscript:msgbox(1)")).toBe(false);
  });

  it("rejects malformed input", () => {
    expect(isSafeHttpUrl("")).toBe(false);
    expect(isSafeHttpUrl("not a url at all")).toBe(false);
  });
});
