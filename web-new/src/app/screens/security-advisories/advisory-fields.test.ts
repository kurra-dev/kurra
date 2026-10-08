import { describe, expect, it } from "vitest";

import { advisoryIds, cweUrl, idLink } from "./advisory-fields";

describe("OSV advisory ids", () => {
  it("links a RUSTSEC or PYSEC id to osv.dev and leaves a bare number unlinked", () => {
    expect(idLink("RUSTSEC-2024-0001").href).toBe(
      "https://osv.dev/vulnerability/RUSTSEC-2024-0001",
    );
    expect(idLink("PYSEC-2023-12").href).toBe(
      "https://osv.dev/vulnerability/PYSEC-2023-12",
    );
    expect(idLink("1096").href).toBeUndefined();
  });

  it("leads with the GHSA alias and keeps an OSV primary id", () => {
    const ids = advisoryIds({
      id: "RUSTSEC-2024-0001",
      aliases: ["CVE-2024-1111", "GHSA-aaaa-bbbb-cccc"],
    }).map((x) => x.id);
    expect(ids).toEqual([
      "GHSA-aaaa-bbbb-cccc",
      "CVE-2024-1111",
      "RUSTSEC-2024-0001",
    ]);
  });
});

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
