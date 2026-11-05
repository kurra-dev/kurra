import { describe, expect, it } from "vitest";

import type { GovernanceOverride } from "../../lib/types-shell";
import {
  AUTOMATED,
  applyOverrideFilters,
  appliedOverrideFilterCount,
  isAutomated,
  setByKey,
  setByLabel,
} from "./override-state";

const o = (
  name: string,
  decision: "allow" | "block",
  extra: Partial<GovernanceOverride> = {},
): GovernanceOverride => ({
  ecosystem: "npm",
  hosted: false,
  name,
  decision,
  scope: "all",
  accepted_advisory_ids: [],
  set_by_id: "ada",
  set_at: "2026-09-29T10:00:00Z",
  ...extra,
});

describe("applyOverrideFilters", () => {
  const all = [
    o("b-pkg", "block", { set_at: "2026-09-29T09:00:00Z" }),
    o("a-pkg", "block", { ecosystem: "pypi", reason: "typosquat" }),
    o("auto", "block", { set_by_id: undefined }),
  ];

  it("lists the newest first, equal times in row id order (ecosystem first)", () => {
    expect(applyOverrideFilters(all, {}).map((r) => r.name)).toEqual([
      "auto",
      "a-pkg",
      "b-pkg",
    ]);
  });

  it("filters by ecosystem, who set it (no one recorded is a value) and text", () => {
    expect(
      applyOverrideFilters(all, { ecosystem: "pypi" }).map((r) => r.name),
    ).toEqual(["a-pkg"]);
    expect(
      applyOverrideFilters(all, { by: AUTOMATED }).map((r) => r.name),
    ).toEqual(["auto"]);
    expect(applyOverrideFilters(all, { q: "TYPO" }).map((r) => r.name)).toEqual(
      ["a-pkg"],
    );
  });

  it("keeps a hosted package's override and the mirrors' one of the same name as two rows", () => {
    const rows = applyOverrideFilters(
      [
        o("same", "block", { version: "1.0.0" }),
        o("same", "block", { version: "1.0.0", hosted: true }),
      ],
      {},
    );
    expect(rows).toHaveLength(2);
    expect(new Set(rows.map((r) => r.id)).size).toBe(2);
    expect(rows.map((r) => r.hosted).sort()).toEqual([false, true]);
    // The ecosystem filter covers both.
    expect(
      applyOverrideFilters(
        [o("same", "block"), o("same", "block", { hosted: true })],
        { ecosystem: "npm" },
      ),
    ).toHaveLength(2);
  });

  it("identifies the setter by id and shows the name where the server sends one", () => {
    const named = o("n", "allow", {
      set_by_id: "u1",
      set_by_name: "ada@example.com",
    });
    expect(setByKey(named)).toBe("u1");
    expect(setByLabel(named)).toBe("ada@example.com");
    expect(setByLabel(o("bare", "allow", { set_by_id: "u2" }))).toBe("u2");
    expect(applyOverrideFilters([named], { by: "u1" })).toHaveLength(1);
    expect(applyOverrideFilters([named], { by: "u9" })).toHaveLength(0);
    expect(applyOverrideFilters([named], { q: "ada@" })).toHaveLength(1);
  });

  it("calls a block nobody set automated, but not an exception", () => {
    expect(isAutomated(o("x", "block", { set_by_id: "" }))).toBe(true);
    expect(isAutomated(o("x", "allow", { set_by_id: "" }))).toBe(false);
  });

  it("counts the filters that are applied", () => {
    expect(appliedOverrideFilterCount({})).toBe(0);
    expect(
      appliedOverrideFilterCount({ ecosystem: "npm,pypi", by: "u1", q: " x " }),
    ).toBe(4);
    expect(appliedOverrideFilterCount({ q: "  " })).toBe(0);
  });
});
