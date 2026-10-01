import { describe, expect, it } from "vitest";

import type { GovernanceOverride } from "../../lib/types-shell";
import {
  AUTOMATED,
  applyFilters,
  effectiveSort,
  isAutomated,
  lensOf,
  setByKey,
  setByLabel,
  validateGovernanceSearch,
} from "./governance-state";

const o = (
  name: string,
  decision: "quarantine" | "block",
  extra: Partial<GovernanceOverride> = {},
): GovernanceOverride => ({
  ecosystem: "npm",
  name,
  decision,
  set_by: "ada",
  set_at: "2026-09-29T10:00:00Z",
  ...extra,
});

describe("validateGovernanceSearch", () => {
  it("keeps what it knows and drops the rest", () => {
    expect(
      validateGovernanceSearch({
        decision: "block",
        q: "lodash",
        eco: "npm,pypi",
        by: "ada",
        sort: "name",
        dir: "desc",
        junk: 1,
      }),
    ).toEqual({
      decision: "block",
      q: "lodash",
      eco: "npm,pypi",
      by: "ada",
      sort: "name",
      dir: "desc",
    });
    expect(
      validateGovernanceSearch({
        decision: "quarantine",
        sort: "x",
        dir: "up",
      }),
    ).toEqual({
      decision: undefined,
      q: undefined,
      eco: undefined,
      by: undefined,
      sort: undefined,
      dir: undefined,
    });
  });

  it("ignores dir without a sort", () => {
    expect(validateGovernanceSearch({ dir: "asc" }).dir).toBeUndefined();
  });
});

describe("lens and sort", () => {
  it("is Isolated by default, oldest first; the denylist is newest first", () => {
    expect(lensOf({})).toBe("quarantine");
    expect(effectiveSort({})).toEqual({ key: "set_at", direction: "asc" });
    expect(effectiveSort({ decision: "block" })).toEqual({
      key: "set_at",
      direction: "desc",
    });
    expect(effectiveSort({ sort: "name" })).toEqual({
      key: "name",
      direction: "asc",
    });
  });
});

describe("applyFilters", () => {
  const all = [
    o("b-pkg", "quarantine", { set_at: "2026-09-29T09:00:00Z" }),
    o("a-pkg", "quarantine", { ecosystem: "pypi", reason: "typosquat" }),
    o("auto", "block", { set_by: undefined }),
    o("manual", "block"),
  ];

  it("shows one lens, oldest first", () => {
    expect(applyFilters(all, {}).map((r) => r.name)).toEqual([
      "b-pkg",
      "a-pkg",
    ]);
    expect(applyFilters(all, { decision: "block" }).map((r) => r.name)).toEqual(
      expect.arrayContaining(["auto", "manual"]),
    );
  });

  it("filters by ecosystem, who set it (automated is a value) and text", () => {
    expect(applyFilters(all, { eco: "pypi" }).map((r) => r.name)).toEqual([
      "a-pkg",
    ]);
    expect(
      applyFilters(all, { decision: "block", by: AUTOMATED }).map(
        (r) => r.name,
      ),
    ).toEqual(["auto"]);
    expect(applyFilters(all, { q: "TYPO" }).map((r) => r.name)).toEqual([
      "a-pkg",
    ]);
  });

  it("sorts by name when asked", () => {
    expect(
      applyFilters(all, { sort: "name", dir: "asc" }).map((r) => r.name),
    ).toEqual(["a-pkg", "b-pkg"]);
  });

  it("identifies the setter by id and shows the name where the server sends one", () => {
    const named = o("n", "quarantine", {
      set_by: "u1",
      set_by_id: "u1",
      set_by_name: "ada@example.com",
    });
    expect(setByKey(named)).toBe("u1");
    expect(setByLabel(named)).toBe("ada@example.com");
    expect(setByLabel(o("old", "quarantine", { set_by: "u2" }))).toBe("u2");
    expect(applyFilters([named], { by: "u1" })).toHaveLength(1);
    expect(applyFilters([named], { by: "u9" })).toHaveLength(0);
    expect(applyFilters([named], { q: "ada@" })).toHaveLength(1);
    expect(isAutomated(o("x", "block", { set_by: "", set_by_id: "" }))).toBe(
      true,
    );
  });

  it("calls a denylist entry nobody set automated", () => {
    expect(isAutomated(o("x", "block", { set_by: "" }))).toBe(true);
    expect(isAutomated(o("x", "quarantine", { set_by: "" }))).toBe(false);
  });
});
