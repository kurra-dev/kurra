import { describe, expect, it } from "vitest";

import { cweUrl } from "./advisory-fields";

describe("cweUrl", () => {
  it("links a CWE id to its MITRE definition", () => {
    expect(cweUrl("CWE-459")).toBe(
      "https://cwe.mitre.org/data/definitions/459.html",
    );
    expect(cweUrl("cwe-79")).toBe(
      "https://cwe.mitre.org/data/definitions/79.html",
    );
    expect(cweUrl("1321")).toBe(
      "https://cwe.mitre.org/data/definitions/1321.html",
    );
  });

  it("gives no link for ids MITRE has no page for", () => {
    expect(cweUrl("NVD-CWE-Other")).toBeUndefined();
    expect(cweUrl("NVD-CWE-noinfo")).toBeUndefined();
    expect(cweUrl("")).toBeUndefined();
  });
});
