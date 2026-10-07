import { describe, expect, it } from "vitest";

import {
  appliedFilterCount,
  resolveBlockedFilters,
  setSignature,
  statusIsCustom,
  statusList,
  validateBlockedSearch,
} from "./blocked-state";

describe("validateBlockedSearch", () => {
  it("keeps known params, using the shared table names for the cursor and page size", () => {
    expect(
      validateBlockedSearch({
        status: "active,resolved",
        gate: "advisory,license",
        decision: "block",
        ecosystem: "npm,pypi",
        q: "left-pad",
        after: "abc",
        limit: 25,
        entry: "e1",
        junk: "x",
      }),
    ).toEqual({
      status: "active,resolved",
      gate: "advisory,license",
      decision: "block",
      ecosystem: "npm,pypi",
      q: "left-pad",
      after: "abc",
      limit: 25,
      entry: "e1",
    });
  });

  it("accepts a filter as an array or a comma string and drops repeats and blanks", () => {
    expect(
      validateBlockedSearch({ gate: ["license", "advisory", "license", ""] })
        .gate,
    ).toBe("license,advisory");
    expect(
      validateBlockedSearch({ decision: "block, quarantine,,block" }).decision,
    ).toBe("block,quarantine");
  });

  it("drops unknown statuses, gates and decisions and malformed ecosystems", () => {
    const s = validateBlockedSearch({
      status: "active,gone",
      gate: "nope",
      decision: "maybe",
      ecosystem: "npm,Bad Value,../x",
    });
    expect(s.status).toBe("active");
    expect(s.gate).toBeUndefined();
    expect(s.decision).toBeUndefined();
    expect(s.ecosystem).toBe("npm");
  });

  it("drops an empty or non-numeric limit and a blank search", () => {
    const s = validateBlockedSearch({ limit: "abc", q: "  ", after: "" });
    expect(s.limit).toBeUndefined();
    expect(s.q).toBeUndefined();
    expect(s.after).toBeUndefined();
  });
});

describe("status default", () => {
  it("is every status when the URL has none", () => {
    const all = ["active", "resolved", "excepted"];
    expect(statusList({})).toEqual(all);
    expect(resolveBlockedFilters({}).status).toEqual(all);
    expect(statusIsCustom({})).toBe(false);
    expect(statusIsCustom({ status: all.join(",") })).toBe(false);
  });

  it("follows the URL otherwise", () => {
    expect(statusList({ status: "resolved,excepted" })).toEqual([
      "resolved",
      "excepted",
    ]);
    expect(statusIsCustom({ status: "resolved" })).toBe(true);
    expect(statusIsCustom({ status: "active" })).toBe(true);
  });
});

describe("appliedFilterCount and setSignature", () => {
  it("does not count the default status", () => {
    expect(appliedFilterCount({})).toBe(0);
    expect(appliedFilterCount({ gate: "advisory,license", q: "x" })).toBe(3);
    expect(appliedFilterCount({ status: "active,resolved" })).toBe(2);
    expect(appliedFilterCount({ status: "active,resolved,excepted" })).toBe(0);
  });

  it("changes with any filter or the page size, not with the cursor or the entry", () => {
    const base = setSignature({}, 50);
    expect(setSignature({ gate: "advisory" }, 50)).not.toBe(base);
    expect(setSignature({}, 25)).not.toBe(base);
    expect(setSignature({ after: "c", entry: "e" }, 50)).toBe(base);
    expect(setSignature({ status: "active" }, 50)).not.toBe(base);
    expect(setSignature({ status: "active,resolved,excepted" }, 50)).toBe(base);
  });
});
