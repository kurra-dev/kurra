import { describe, expect, it } from "vitest";

import {
  advisoryIds,
  affectedVersions,
  cweUrl,
  fixedVersions,
  idLink,
} from "./advisory-fields";

describe("affected and fixed versions", () => {
  const join = (parts: string[]) => parts.join(" or ");

  it("names a container image's affected packages and their fixed releases", () => {
    const a = {
      id: "CVE-2025-58050",
      packages: [
        {
          purl: "pkg:apk/alpine/pcre2@10.43-r1",
          name: "pcre2",
          version: "10.43-r1",
          fixed_in: "10.46-r0",
        },
        {
          purl: "pkg:apk/alpine/libpcre2-8@10.43-r1",
          name: "libpcre2-8",
          version: "10.43-r1",
        },
      ],
    };
    expect(affectedVersions(a, join)).toBe(
      "pcre2 10.43-r1 or libpcre2-8 10.43-r1",
    );
    expect(fixedVersions(a, join)).toBe("pcre2 10.46-r0");
    expect(
      fixedVersions({ id: "x", packages: [a.packages[1]!] }, join),
    ).toBeUndefined();
  });

  it("reads a package advisory's own ranges", () => {
    const a = { id: "1", vulnerable_versions: ">=1.0.0 <1.11.1" };
    expect(affectedVersions(a, join)).toBe(">= 1.0.0, < 1.11.1");
    expect(fixedVersions(a, join)).toBe("1.11.1");
  });
});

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
