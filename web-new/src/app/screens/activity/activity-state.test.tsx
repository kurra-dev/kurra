import { renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import {
  appliedFilterCount,
  isDefaultPeriod,
  joinList,
  periodBounds,
  periodOf,
  resolveFilters,
  setSignature,
  splitList,
  usePageTrail,
  validateActivitySearch,
} from "./activity-state";

import { isMultiValue, multiOf, streamsOf } from "../../lib/queries/activity";

describe("validateActivitySearch", () => {
  it("keeps known params, using the shared table names for the cursor and page size", () => {
    expect(
      validateActivitySearch({
        tenant: "t1",
        actor: "u1",
        action: "upstream.create",
        from: "2026-09-01T00:00:00.000Z",
        to: "2026-09-29T00:00:00.000Z",
        after: "abc",
        limit: 25,
        junk: "x",
      }),
    ).toEqual({
      tenant: "t1",
      actor: "u1",
      action: "upstream.create",
      from: "2026-09-01T00:00:00.000Z",
      to: "2026-09-29T00:00:00.000Z",
      after: "abc",
      limit: 25,
    });
  });

  it("drops empty values and instants that do not parse, so a stale link still opens", () => {
    const s = validateActivitySearch({ tenant: "", from: "yesterday", to: 5 });
    expect(s.tenant).toBeUndefined();
    expect(s.from).toBeUndefined();
    expect(s.to).toBeUndefined();
  });

  it("reads the page size as a number, from a number or a numeric string", () => {
    expect(validateActivitySearch({ limit: 50 }).limit).toBe(50);
    expect(validateActivitySearch({ limit: "100" }).limit).toBe(100);
    expect(validateActivitySearch({ limit: "abc" }).limit).toBeUndefined();
  });
});

describe("period", () => {
  it("reads period as a preset, drops unknown ones, and lets an explicit range win", () => {
    expect(validateActivitySearch({ period: "7d" }).period).toBe("7d");
    expect(validateActivitySearch({ period: "9y" }).period).toBeUndefined();
    expect(periodOf({})).toEqual({ kind: "preset", id: "24h" });
    expect(periodOf({ period: "7d" })).toEqual({ kind: "preset", id: "7d" });
    expect(periodOf({ period: "7d", from: "2026-09-01T00:00:00Z" })).toEqual({
      kind: "range",
      from: "2026-09-01T00:00:00Z",
      to: undefined,
    });
    expect(isDefaultPeriod(periodOf({}))).toBe(true);
    expect(isDefaultPeriod(periodOf({ period: "1h" }))).toBe(false);
  });

  it("resolves a relative period against a fixed anchor, floored to the minute, with no upper bound", () => {
    const anchor = Date.parse("2026-09-29T12:00:45Z");
    expect(periodBounds({ kind: "preset", id: "24h" }, anchor)).toEqual({
      from: "2026-09-28T12:00:00.000Z",
      shownTo: "2026-09-29T12:00:00.000Z",
    });
    expect(resolveFilters({ period: "1h", tenant: "t" }, anchor)).toEqual({
      tenant: ["t"],
      actor: [],
      action: [],
      from: "2026-09-29T11:00:00.000Z",
      to: undefined,
    });
    expect(
      resolveFilters(
        { from: "2026-09-01T00:00:00Z", to: "2026-09-02T00:00:00Z" },
        anchor,
      ),
    ).toMatchObject({
      from: "2026-09-01T00:00:00Z",
      to: "2026-09-02T00:00:00Z",
    });
  });
});

describe("appliedFilterCount", () => {
  it("counts the period once, and only when it is not the default", () => {
    expect(appliedFilterCount({})).toBe(0);
    expect(appliedFilterCount({ period: "24h" })).toBe(0);
    expect(appliedFilterCount({ period: "7d" })).toBe(1);
    expect(
      appliedFilterCount({ tenant: "t", action: "a", from: "x", to: "y" }),
    ).toBe(3);
  });
});

describe("usePageTrail", () => {
  const sig = setSignature({}, 25);

  it("has no previous page on the first page", () => {
    const { result } = renderHook(() => usePageTrail(undefined, sig, 25));
    expect(result.current.previous).toBeNull();
    expect(result.current.firstRow).toBe(1);
  });

  it("remembers the cursors visited and returns to the one before", () => {
    const { result, rerender } = renderHook(
      ({ after }) => usePageTrail(after, sig, 25),
      { initialProps: { after: undefined as string | undefined } },
    );
    result.current.advance("c1");
    rerender({ after: "c1" });
    expect(result.current.previous).toEqual({ cursor: null });
    expect(result.current.firstRow).toBe(26);
    result.current.advance("c2");
    rerender({ after: "c2" });
    expect(result.current.previous).toEqual({ cursor: "c1" });
    expect(result.current.firstRow).toBe(51);
    rerender({ after: "c1" });
    expect(result.current.firstRow).toBe(26);
  });

  it("a page reached without a trail returns to the first page and claims no range", () => {
    const { result } = renderHook(() => usePageTrail("deep", sig, 25));
    expect(result.current.previous).toEqual({ cursor: null });
    expect(result.current.firstRow).toBeUndefined();
  });

  it("starts over when the result set changes", () => {
    const { result, rerender } = renderHook(
      ({ after, s }) => usePageTrail(after, s, 25),
      { initialProps: { after: undefined as string | undefined, s: sig } },
    );
    result.current.advance("c1");
    rerender({ after: "c1", s: sig });
    rerender({ after: undefined, s: setSignature({ tenant: "t" }, 25) });
    expect(result.current.previous).toBeNull();
    expect(result.current.firstRow).toBe(1);
  });
});

describe("value lists and streams", () => {
  it("splits and joins comma lists, dropping empties and repeats", () => {
    expect(splitList(undefined)).toEqual([]);
    expect(splitList("a")).toEqual(["a"]);
    expect(splitList("a,b,,a")).toEqual(["a", "b"]);
    expect(joinList([])).toBeUndefined();
    expect(joinList(["a", "b"])).toBe("a,b");
  });

  it("a scope is the product of its lists, one API request each", () => {
    const scope = {
      tenant: ["t1", "t2"],
      actor: [],
      action: ["x", "y"],
      from: "f",
    };
    const streams = streamsOf(scope);
    expect(streams).toHaveLength(4);
    expect(streams[0]).toEqual({
      tenant: "t1",
      actor: undefined,
      action: "x",
      from: "f",
      to: undefined,
    });
    expect(streamsOf({ tenant: [], actor: [], action: [] })).toHaveLength(1);
  });
});

describe("multi-value request filters", () => {
  it("multiOf sends one value as a string and several as a list", () => {
    expect(
      multiOf({ tenant: ["t1"], actor: [], action: ["a", "b"], from: "f" }),
    ).toEqual({
      tenant: "t1",
      actor: undefined,
      action: ["a", "b"],
      from: "f",
      to: undefined,
    });
    expect(isMultiValue({ tenant: ["t1"], actor: [], action: [] })).toBe(false);
    expect(isMultiValue({ tenant: ["t1", "t2"], actor: [], action: [] })).toBe(
      true,
    );
  });
});
