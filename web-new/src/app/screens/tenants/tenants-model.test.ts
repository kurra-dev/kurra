import { describe, expect, it } from "vitest";

import {
  appliedFilterCount,
  applyFilters,
  deriveSlug,
  effectiveSort,
  grantCandidates,
  memberCounts,
  NAME_MAX,
  quotaState,
  sortRows,
  validateName,
  withMembers,
} from "./tenants-model";
import { validateTenantsSearch } from "./tenants-state";
import { person, tenant } from "./tenants-stub";

describe("deriveSlug", () => {
  const fixed = () => "0a1b2c3d";

  it("lower-cases, joins words with a dash and always adds the suffix", () => {
    expect(deriveSlug("Platform Team", fixed)).toBe("platform-team-0a1b2c3d");
    expect(deriveSlug("  QA / Staging!  ", fixed)).toBe("qa-staging-0a1b2c3d");
  });

  it("falls back to tenant when nothing usable is left", () => {
    expect(deriveSlug("!!!", fixed)).toBe("tenant-0a1b2c3d");
    expect(deriveSlug("日本語", fixed)).toBe("tenant-0a1b2c3d");
  });

  it("cuts the name part to 40 characters", () => {
    const slug = deriveSlug("a".repeat(100), fixed);
    expect(slug).toBe(`${"a".repeat(40)}-0a1b2c3d`);
  });

  it("adds a random eight digit hex suffix by default, different each time", () => {
    const a = deriveSlug("x");
    const b = deriveSlug("x");
    expect(a).toMatch(/^x-[0-9a-f]{8}$/);
    expect(a).not.toBe(b);
  });
});

describe("validateName", () => {
  it("requires a name and bounds its length", () => {
    expect(validateName("")).toBe("required");
    expect(validateName("   ")).toBe("required");
    expect(validateName("QA")).toBeNull();
    expect(validateName("a".repeat(NAME_MAX))).toBeNull();
    expect(validateName("a".repeat(NAME_MAX + 1))).toBe("too-long");
  });
});

describe("quotaState", () => {
  it("uses the licensed limit when above zero, else the organization's", () => {
    expect(quotaState(2, 5, 3)).toEqual({ used: 2, max: 5, full: false });
    expect(quotaState(3, 0, 3)).toEqual({ used: 3, max: 3, full: true });
    expect(quotaState(3, undefined, 3)).toEqual({
      used: 3,
      max: 3,
      full: true,
    });
  });

  it("is null when neither is set (no limit)", () => {
    expect(quotaState(9, 0, 0)).toBeNull();
    expect(quotaState(9, undefined, undefined)).toBeNull();
  });
});

describe("member counts and candidates", () => {
  const people = [
    person("ada@acme.test", [
      ["t1", "platform-team"],
      ["t2", "data-eng"],
    ]),
    person("bob@acme.test", [["t2", "data-eng"]]),
    person("cy@acme.test", []),
  ];

  it("counts one account per person per tenant", () => {
    const counts = memberCounts(people);
    expect(counts.get("t1")).toBe(1);
    expect(counts.get("t2")).toBe(2);
    expect(counts.get("t9")).toBeUndefined();
  });

  it("sets zero for a tenant nobody is in, and leaves counts unknown without the list", () => {
    const rows = [tenant("t1", "a"), tenant("t9", "z")];
    expect(
      withMembers(rows, memberCounts(people)).map((r) => r.members),
    ).toEqual([1, 0]);
    expect(withMembers(rows, undefined).map((r) => r.members)).toEqual([
      undefined,
      undefined,
    ]);
  });

  it("offers people without an account in the tenant, by email, with where they are", () => {
    expect(grantCandidates(people, "t2")).toEqual([
      { email: "cy@acme.test", tenants: [] },
    ]);
    expect(grantCandidates(people, "t1").map((c) => c.email)).toEqual([
      "bob@acme.test",
      "cy@acme.test",
    ]);
    expect(grantCandidates(people, "t1")[0]?.tenants).toEqual(["data-eng"]);
  });
});

describe("filter and sort", () => {
  const rows = withMembers(
    [
      tenant("t1", "platform-team", {
        slug: "platform",
        created_at: "2026-01-01T00:00:00Z",
      }),
      tenant("t2", "Data-eng", {
        slug: "data",
        created_at: "2026-03-01T00:00:00Z",
      }),
      tenant("t3", "security", {
        slug: "sec",
        created_at: "2026-02-01T00:00:00Z",
      }),
    ],
    new Map([
      ["t1", 5],
      ["t2", 9],
    ]),
  );

  it("searches name and slug, ignoring case", () => {
    expect(applyFilters(rows, { q: "DATA" }).map((r) => r.id)).toEqual(["t2"]);
    expect(applyFilters(rows, { q: "sec" }).map((r) => r.id)).toEqual(["t3"]);
    expect(applyFilters(rows, { q: "  " })).toHaveLength(3);
    expect(appliedFilterCount({ q: " x " })).toBe(1);
    expect(appliedFilterCount({})).toBe(0);
  });

  it("sorts by name by default, case-insensitively, and by the other keys both ways", () => {
    const ids = (key: Parameters<typeof sortRows>[1], dir: "asc" | "desc") =>
      sortRows(rows, key, dir).map((r) => r.id);
    expect(ids("name", "asc")).toEqual(["t2", "t1", "t3"]);
    expect(ids("name", "desc")).toEqual(["t3", "t1", "t2"]);
    expect(ids("slug", "asc")).toEqual(["t2", "t1", "t3"]);
    expect(ids("created", "asc")).toEqual(["t1", "t3", "t2"]);
    expect(ids("created", "desc")).toEqual(["t2", "t3", "t1"]);
    expect(ids("members", "desc")).toEqual(["t2", "t1", "t3"]);
    expect(effectiveSort({})).toEqual({ key: "name", direction: "asc" });
  });
});

describe("validateTenantsSearch", () => {
  it("keeps known values and drops the rest", () => {
    expect(
      validateTenantsSearch({
        q: "x",
        sort: "members",
        dir: "desc",
        tenant: "t1",
        new: "add",
      }),
    ).toMatchObject({
      q: "x",
      sort: "members",
      dir: "desc",
      tenant: "t1",
      new: "add",
    });
    const bad = validateTenantsSearch({ sort: "bogus", dir: "desc", q: "" });
    expect(bad.sort).toBeUndefined();
    expect(bad.dir).toBeUndefined();
    expect(bad.q).toBeUndefined();
  });
});
