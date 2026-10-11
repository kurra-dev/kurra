import { describe, expect, it } from "vitest";

import {
  appliedFilterCount,
  joinList,
  resolveJobFilters,
  setSignature,
  splitList,
  validateJobsSearch,
} from "./jobs-state";

describe("validateJobsSearch", () => {
  it("keeps known params, using the shared table names for the cursor and page size", () => {
    expect(
      validateJobsSearch({
        queue: "default,osv",
        state: "running,discarded",
        kind: "osv_sync",
        after: "abc",
        limit: 25,
        job: "42",
        junk: "x",
      }),
    ).toEqual({
      queue: "default,osv",
      state: "running,discarded",
      kind: "osv_sync",
      after: "abc",
      limit: 25,
      job: "42",
    });
  });

  it("accepts a filter as an array or a comma string and drops repeats and blanks", () => {
    expect(validateJobsSearch({ queue: ["a", "b", "a", ""] }).queue).toBe(
      "a,b",
    );
    expect(validateJobsSearch({ kind: "a, b,,a" }).kind).toBe("a,b");
    expect(validateJobsSearch({ queue: "" }).queue).toBeUndefined();
  });

  it("drops states the API does not know, so a stale link still opens", () => {
    expect(validateJobsSearch({ state: "running,nonsense" }).state).toBe(
      "running",
    );
    expect(validateJobsSearch({ state: "nonsense" }).state).toBeUndefined();
  });

  it("reads the page size as a number and ignores a malformed one", () => {
    expect(validateJobsSearch({ limit: "50" }).limit).toBe(50);
    expect(validateJobsSearch({ limit: "abc" }).limit).toBeUndefined();
    expect(validateJobsSearch({ limit: -5 }).limit).toBeUndefined();
  });

  it("reads a numeric job id from the router as text", () => {
    expect(validateJobsSearch({ job: 42 }).job).toBe("42");
  });
});

describe("filters", () => {
  it("splits and joins comma lists", () => {
    expect(splitList("a,b,a")).toEqual(["a", "b"]);
    expect(splitList(undefined)).toEqual([]);
    expect(joinList(["a", "b"])).toBe("a,b");
    expect(joinList([])).toBeUndefined();
  });

  it("counts one per selected value and resolves lists", () => {
    const search = { queue: "a,b", state: "running", kind: undefined };
    expect(appliedFilterCount(search)).toBe(3);
    expect(resolveJobFilters(search)).toEqual({
      queue: ["a", "b"],
      state: ["running"],
      kind: [],
    });
  });

  it("changes the result set signature with the filters and the page size, not with the cursor or the drawer", () => {
    const base = setSignature({ queue: "a" }, 50);
    expect(setSignature({ queue: "a", after: "x", job: "1" }, 50)).toBe(base);
    expect(setSignature({ queue: "b" }, 50)).not.toBe(base);
    expect(setSignature({ queue: "a" }, 25)).not.toBe(base);
  });
});
