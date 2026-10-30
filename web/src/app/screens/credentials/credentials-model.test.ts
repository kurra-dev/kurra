import { describe, expect, it } from "vitest";

import { reg } from "../registry-common/registries-stub";
import {
  applyFilters,
  mirrorLink,
  parseAllowedUpstreams,
  rateLimitChange,
  sortRows,
  validateAllowedUpstreams,
  usageFromCredentials,
  validateBurst,
  validateName,
  validateRate,
  validateSecret,
  validateUsername,
} from "./credentials-model";
import { validateCredentialsSearch } from "./credentials-state";

const cred = (
  id: string,
  name: string,
  scheme: "basic" | "bearer" | "raw",
  registries: { id: string; state: string }[] = [],
) => ({
  id,
  tenant_id: "t1",
  name,
  scheme,
  allowed_upstreams: ["https://registry.example.com"],
  created_at: "2026-03-01T10:00:00Z",
  updated_at: "2026-03-01T10:00:00Z",
  secret_rotated_at: "2026-03-01T10:00:00Z",
  registries,
  used_by_count: registries.length,
});

describe("filters and sort", () => {
  const rows = [
    cred("1", "b-key", "bearer", [{ id: "m", state: "active" }]),
    cred("2", "a-login", "basic"),
  ];
  const usage = usageFromCredentials(rows, [
    reg({ id: "m", display_name: "Mirror" }),
  ]);

  it("filters by scheme, by use, and by the mirror's name", () => {
    expect(
      applyFilters(rows, { scheme: "basic" }, usage).map((c) => c.id),
    ).toEqual(["2"]);
    expect(applyFilters(rows, { use: "used" }, usage).map((c) => c.id)).toEqual(
      ["1"],
    );
    expect(
      applyFilters(rows, { use: "unused" }, usage).map((c) => c.id),
    ).toEqual(["2"]);
    expect(applyFilters(rows, { q: "mirror" }, usage).map((c) => c.id)).toEqual(
      ["1"],
    );
  });

  it("sorts by name by default and by usage", () => {
    expect(sortRows(rows, "name", "asc", usage).map((c) => c.id)).toEqual([
      "2",
      "1",
    ]);
    expect(sortRows(rows, "used", "desc", usage).map((c) => c.id)).toEqual([
      "1",
      "2",
    ]);
  });
});

describe("validation", () => {
  it("holds names, usernames and secrets to the server's rules and no others", () => {
    expect(validateName("  ")).toBe("required");
    expect(validateName("x".repeat(101))).toBe("too-long");
    expect(validateName("ok")).toBeNull();
    expect(validateUsername("basic", "")).toBe("required");
    expect(validateUsername("bearer", "")).toBeNull();
    expect(validateSecret("")).toBe("required");
    expect(validateSecret("x".repeat(8193))).toBe("too-long");
    // No format, strength or complexity rule (SEC-08).
    expect(validateSecret("a")).toBeNull();
  });
});

describe("links and search state", () => {
  it("links a removed mirror with its state so its drawer can open", () => {
    expect(mirrorLink("/m", reg({ id: "x" }))).toBe("/m?mirror=x");
    expect(mirrorLink("/m", reg({ id: "x", state: "purged" }))).toBe(
      "/m?mirror=x&state=purged",
    );
  });

  it("reads allowed upstreams one per line, trimmed, without blanks or repeats", () => {
    expect(
      parseAllowedUpstreams(
        "  https://a.example.com \r\n\r\nhttps://b.example.com/x\nhttps://a.example.com",
      ),
    ).toEqual(["https://a.example.com", "https://b.example.com/x"]);
    expect(parseAllowedUpstreams("  \n ")).toEqual([]);
  });

  it("checks allowed upstreams the way the server does", () => {
    expect(validateAllowedUpstreams([])).toBe("required");
    expect(
      validateAllowedUpstreams(
        Array.from({ length: 26 }, (_, i) => `https://h${i}.example.com`),
      ),
    ).toBe("too-many");
    for (const bad of [
      "registry.example.com",
      "ftp://registry.example.com",
      "https://u:p@registry.example.com",
      "https://registry.example.com/a?x=1",
      "https://registry.example.com/a#f",
      "https://registry.example.com/a?",
    ])
      expect(validateAllowedUpstreams([bad])).toBe("invalid");
    expect(
      validateAllowedUpstreams([
        "https://registry.example.com",
        "http://10.0.0.1:8080/repo/a",
      ]),
    ).toBeNull();
  });

  it("drops a malformed search value", () => {
    expect(
      validateCredentialsSearch({ sort: "nope", dir: "asc", q: "" }),
    ).toEqual({
      q: undefined,
      scheme: undefined,
      use: undefined,
      sort: undefined,
      dir: undefined,
      credential: undefined,
      edit: undefined,
      rotate: undefined,
      new: undefined,
    });
  });
});

describe("upstream rate limit", () => {
  it("checks the fields as the server does", () => {
    expect(validateRate("")).toBeNull();
    expect(validateRate("0.5")).toBeNull();
    expect(validateRate("10,000")).toBeNull();
    expect(validateRate("0")).toBe("range");
    expect(validateRate("10001")).toBe("range");
    expect(validateRate("fast")).toBe("invalid");
    expect(validateBurst("", "")).toBeNull();
    expect(validateBurst("4", "")).toBe("required");
    expect(validateBurst("1.5", "2")).toBe("invalid");
    expect(validateBurst("0", "2")).toBe("range");
    expect(validateBurst("10001", "2")).toBe("range");
    expect(validateBurst("4", "2")).toBeNull();
  });

  it("sends only a change", () => {
    const limit = { requests_per_second: 5, burst: 10 };
    expect(rateLimitChange(undefined, "", "")).toBeUndefined();
    expect(rateLimitChange(limit, "5", "10")).toBeUndefined();
    expect(rateLimitChange(limit, "", "")).toBeNull();
    expect(rateLimitChange(undefined, "2.5", "")).toEqual({
      requests_per_second: 2.5,
    });
    expect(rateLimitChange(limit, "5", "")).toEqual({
      requests_per_second: 5,
    });
    expect(rateLimitChange(limit, "1,000", "20")).toEqual({
      requests_per_second: 1000,
      burst: 20,
    });
  });
});
