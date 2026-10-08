import { describe, expect, it } from "vitest";

import {
  appliedFilterCount,
  isLedgerView,
  resolveBlockedFilters,
  setSignature,
  statusesOf,
  validateBlockedSearch,
  viewOf,
} from "./blocked-state";

describe("validateBlockedSearch", () => {
  it("keeps known params, using the shared table names for the cursor and page size", () => {
    expect(
      validateBlockedSearch({
        view: "history",
        gate: "advisory,license",
        ecosystem: "npm,pypi",
        by: "u1,-",
        q: "left-pad",
        after: "abc",
        limit: 25,
        entry: "e1",
        junk: "x",
      }),
    ).toEqual({
      view: "history",
      gate: "advisory,license",
      ecosystem: "npm,pypi",
      by: "u1,-",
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
  });

  it("drops unknown views and gates and malformed ecosystems", () => {
    const s = validateBlockedSearch({
      view: "archived",
      gate: "nope",
      ecosystem: "npm,Bad Value,../x",
    });
    expect(s.view).toBeUndefined();
    expect(s.gate).toBeUndefined();
    expect(s.ecosystem).toBe("npm");
  });

  it("treats the blocked view as the default, never a param", () => {
    expect(validateBlockedSearch({ view: "blocked" }).view).toBeUndefined();
    expect(viewOf({})).toBe("blocked");
    expect(viewOf({ view: "manual" })).toBe("manual");
  });

  it("drops an empty or non-numeric limit and a blank search", () => {
    const s = validateBlockedSearch({ limit: "abc", q: "  ", after: "" });
    expect(s.limit).toBeUndefined();
    expect(s.q).toBeUndefined();
    expect(s.after).toBeUndefined();
  });
});

describe("views", () => {
  it("asks the ledger for active blocks, or for resolved and excepted ones in History", () => {
    expect(statusesOf("blocked")).toEqual(["active"]);
    expect(statusesOf("history")).toEqual(["resolved", "excepted"]);
    expect(resolveBlockedFilters({}).status).toEqual(["active"]);
    expect(resolveBlockedFilters({ view: "history" }).status).toEqual([
      "resolved",
      "excepted",
    ]);
  });

  it("lists overrides, not the ledger, in Exceptions and Manual blocks", () => {
    expect(isLedgerView("blocked")).toBe(true);
    expect(isLedgerView("history")).toBe(true);
    expect(isLedgerView("exceptions")).toBe(false);
    expect(isLedgerView("manual")).toBe(false);
  });
});

describe("appliedFilterCount and setSignature", () => {
  it("counts gates, ecosystems and the search", () => {
    expect(appliedFilterCount({})).toBe(0);
    expect(appliedFilterCount({ gate: "advisory,license", q: "x" })).toBe(3);
    expect(appliedFilterCount({ ecosystem: "npm" })).toBe(1);
  });

  it("changes with the view, any filter or the page size, not with the cursor or the entry", () => {
    const base = setSignature({}, 50);
    expect(setSignature({ gate: "advisory" }, 50)).not.toBe(base);
    expect(setSignature({ view: "history" }, 50)).not.toBe(base);
    expect(setSignature({}, 25)).not.toBe(base);
    expect(setSignature({ after: "c", entry: "e" }, 50)).toBe(base);
  });
});
