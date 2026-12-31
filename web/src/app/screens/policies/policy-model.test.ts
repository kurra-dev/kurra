import { describe, expect, it } from "vitest";

import {
  MIN_AGE_ECOSYSTEMS,
  MIN_AGE_IDS,
  NOT_SET,
  OWNED_KEYS,
  REPUTATION_ID,
  applyOrgChanges,
  applyTenantChanges,
  decodeOverrides,
  ecoFloor,
  ecoId,
  encodeOverrides,
  floorMerge,
  orgStates,
  overridesOf,
  resetTenantSetting,
  settingId,
  tenantStates,
  uncoveredOverrides,
  weakens,
} from "./policy-model";

const m = {
  belowFloor: (floor: string) => `block < ${floor}`,
  minAgeBelowFloor: (eco: string | null, floor: number) =>
    `${eco ?? "days"} < ${floor}`,
  modeBelowFloor: (eco: string | null, floor: string) =>
    `${eco ?? "mode"} < ${floor}`,
  patternListTooLong: () => "too many",
  patternTooLong: () => "too long",
};

describe("floorMerge", () => {
  it("raises a tenant value below the floor and keeps one at or above it", () => {
    expect(floorMerge("high", "low")).toBe("high");
    expect(floorMerge("high", "critical")).toBe("critical");
    expect(floorMerge(undefined, "low")).toBe("low");
    expect(floorMerge("bogus", undefined)).toBeUndefined();
  });
});

describe("tenantStates", () => {
  it("is inherited with the defaults when nothing is set", () => {
    const s = tenantStates({}, {});
    expect(s[settingId("enabled")]).toEqual({
      kind: "inherited",
      inherited: false,
    });
    expect(s[settingId("block")]).toEqual({
      kind: "inherited",
      inherited: "high",
    });
    expect(s[ecoId("npm")]).toEqual({ kind: "inherited", inherited: true });
  });

  it("shows the organization's floor as the inherited value and applies it to a lower own value", () => {
    const s = tenantStates(
      { advisory_block_severity: "low" },
      { advisory_block_severity: "moderate" },
    );
    expect(s[settingId("block")]).toEqual({
      kind: "overridden",
      value: "moderate",
      inherited: "moderate",
      ignored: "low",
    });
  });

  it("locks a boolean the organization sets, and every ecosystem when it sets a list", () => {
    const s = tenantStates(
      { advisory_block_enabled: true },
      { advisory_block_enabled: false, disabled_ecosystems: ["pypi"] },
    );
    expect(s[settingId("enabled")]).toMatchObject({
      kind: "locked",
      value: false,
    });
    expect(s[ecoId("pypi")]).toMatchObject({ kind: "locked", value: false });
    expect(s[ecoId("npm")]).toMatchObject({ kind: "locked", value: true });
  });

  it("marks an ecosystem in the tenant's own list as overridden", () => {
    const s = tenantStates({ disabled_ecosystems: ["go"] }, {});
    expect(s[ecoId("go")]).toEqual({
      kind: "overridden",
      value: false,
      inherited: true,
    });
  });
});

describe("applyTenantChanges", () => {
  const apply = (
    own: Record<string, unknown>,
    org: Record<string, unknown>,
    changes: { id: string; value: string | boolean }[],
  ) => applyTenantChanges(own, org, tenantStates(own, org), changes, m);

  it("writes the threshold when turning blocking on with none set, and keeps unknown keys", () => {
    const r = apply({ other: 1 }, {}, [
      { id: settingId("enabled"), value: true },
    ]);
    expect(r).toEqual({
      ok: true,
      value: {
        other: 1,
        advisory_block_enabled: true,
        advisory_block_severity: "high",
      },
    });
  });

  it("accepts any block threshold when the organization sets no floor", () => {
    const r = apply({}, {}, [{ id: settingId("block"), value: "moderate" }]);
    expect(r).toEqual({
      ok: true,
      value: { advisory_block_severity: "moderate" },
    });
  });

  it("names the minimum when a value is below the organization's floor", () => {
    const r = apply({}, { advisory_block_severity: "high" }, [
      { id: settingId("block"), value: "moderate" },
    ]);
    expect(r).toEqual({ ok: false, message: "block < high" });
  });

  it("adds and removes ecosystems from the tenant's list, deleting the key when empty", () => {
    const added = apply({}, {}, [{ id: ecoId("pypi"), value: false }]);
    expect(added).toEqual({
      ok: true,
      value: { disabled_ecosystems: ["pypi"] },
    });
    const removed = apply({ disabled_ecosystems: ["pypi"] }, {}, [
      { id: ecoId("pypi"), value: true },
    ]);
    expect(removed).toEqual({ ok: true, value: {} });
  });

  it("drops a stored value the organization's minimum overrules, which the server would refuse, but keeps one being changed", () => {
    const own = {
      advisory_block_severity: "low",
      min_age_days: 3,
      other: 1,
    };
    const org = { advisory_block_severity: "high", min_age_days: 7 };
    expect(apply(own, org, [{ id: ecoId("pypi"), value: false }])).toEqual({
      ok: true,
      value: { other: 1, disabled_ecosystems: ["pypi"] },
    });
    expect(
      apply(own, org, [{ id: settingId("block"), value: "critical" }]),
    ).toEqual({
      ok: true,
      value: { other: 1, advisory_block_severity: "critical" },
    });
  });
});

describe("resetTenantSetting", () => {
  it("removes one key, or one ecosystem from the list", () => {
    expect(
      resetTenantSetting(
        { advisory_block_severity: "high", x: 1 },
        settingId("block"),
      ),
    ).toEqual({ x: 1 });
    expect(
      resetTenantSetting({ disabled_ecosystems: ["go", "npm"] }, ecoId("go")),
    ).toEqual({ disabled_ecosystems: ["npm"] });
  });
});

describe("organization level", () => {
  const tenants = [
    {
      id: "a",
      organization_id: "o",
      name: "a",
      slug: "a",
      settings: {
        advisory_block_severity: "high",
        disabled_ecosystems: ["go"],
      },
    },
    { id: "b", organization_id: "o", name: "b", slug: "b" },
  ];

  it("counts the tenants that set their own value", () => {
    const s = orgStates({ advisory_block_severity: "critical" }, tenants);
    expect(s[settingId("block")]).toEqual({
      kind: "source",
      value: "critical",
      tenants: { total: 2, overriding: 1 },
    });
    expect(orgStates({}, tenants)[settingId("block")]).toMatchObject({
      value: "none",
    });
    expect(s[ecoId("go")]).toMatchObject({
      value: true,
      tenants: { total: 2, overriding: 1 },
    });
  });

  it("removes a floor set to none and the denylist key when it empties", () => {
    expect(
      applyOrgChanges({ advisory_block_severity: "high", keep: 1 }, [
        { id: settingId("block"), value: "none" },
      ]),
    ).toEqual({ keep: 1 });
    expect(
      applyOrgChanges({ disabled_ecosystems: ["go"] }, [
        { id: ecoId("go"), value: true },
      ]),
    ).toEqual({});
    expect(applyOrgChanges({}, [{ id: ecoId("npm"), value: false }])).toEqual({
      disabled_ecosystems: ["npm"],
    });
  });
});

describe("weakens", () => {
  const states = tenantStates(
    {
      advisory_block_enabled: true,
      advisory_fail_closed: true,
    },
    {},
  );
  it("flags turning enforcement off or a laxer threshold, not the reverse", () => {
    expect(weakens(states, [{ id: settingId("enabled"), value: false }])).toBe(
      true,
    );
    expect(
      weakens(states, [{ id: settingId("failClosed"), value: false }]),
    ).toBe(true);
    expect(
      weakens(states, [{ id: settingId("block"), value: "critical" }]),
    ).toBe(true);
    expect(weakens(states, [{ id: settingId("block"), value: "low" }])).toBe(
      false,
    );
    expect(weakens(states, [{ id: settingId("firstPull"), value: true }])).toBe(
      false,
    );
    expect(weakens(states, [{ id: ecoId("npm"), value: false }])).toBe(false);
  });
});

describe("minimum release age", () => {
  const org = {
    min_age_days: 7,
    min_age_overrides: { npm: 30 },
    min_age_unknown_action: "block",
  };
  const apply = (
    own: Record<string, unknown>,
    orgMap: Record<string, unknown>,
    changes: { id: string; value: string | number | boolean }[],
  ) => applyTenantChanges(own, orgMap, tenantStates(own, orgMap), changes, m);

  it("marks the tenant's days ignored when they are fewer than the organization's", () => {
    expect(tenantStates({ min_age_days: 3 }, org)[MIN_AGE_IDS.days]).toEqual({
      kind: "overridden",
      value: 7,
      inherited: 7,
      ignored: 3,
    });
    expect(
      tenantStates({ min_age_days: 14 }, org)[MIN_AGE_IDS.days],
    ).not.toHaveProperty("ignored");
  });

  it("owns its four keys", () => {
    for (const k of [
      "min_age_days",
      "min_age_overrides",
      "min_age_unknown_action",
      "min_age_security_fix_bypass",
    ])
      expect(OWNED_KEYS).toContain(k);
  });

  it("reads and writes the override list in a stable form, covering only ecosystems that state a time", () => {
    expect(
      overridesOf({ pypi: 3, docker: 9, npm: 0, go: -1, cargo: "x" }),
    ).toEqual({ pypi: 3 });
    const text = encodeOverrides({ pypi: 10, npm: 30 });
    expect(text).toBe(encodeOverrides({ npm: 30, pypi: 10 }));
    expect(decodeOverrides(text)).toEqual({ npm: 30, pypi: 10 });
    expect(decodeOverrides("not json")).toEqual({});
    expect(decodeOverrides(encodeOverrides({ npm: 0 }))).toEqual({ npm: 0 });
    expect(ecoFloor(org, "npm")).toBe(30);
    expect(ecoFloor(org, "pypi")).toBe(7);
  });

  it("is inherited as 7 days, blocking unknown ages, with the bypass automatic when nothing is set", () => {
    const s = tenantStates({}, {});
    expect(s[MIN_AGE_IDS.days]).toEqual({ kind: "inherited", inherited: 7 });
    expect(s[MIN_AGE_IDS.overrides]).toEqual({
      kind: "inherited",
      inherited: "[]",
    });
    expect(s[MIN_AGE_IDS.unknown]).toEqual({
      kind: "inherited",
      inherited: "block",
    });
    expect(s[MIN_AGE_IDS.bypass]).toEqual({
      kind: "inherited",
      inherited: "auto",
    });
  });

  it("inherits the organization's days, 0 included, and lets a tenant turn the default off", () => {
    expect(tenantStates({}, { min_age_days: 0 })[MIN_AGE_IDS.days]).toEqual({
      kind: "inherited",
      inherited: 0,
    });
    expect(tenantStates({ min_age_days: 0 }, {})[MIN_AGE_IDS.days]).toEqual({
      kind: "overridden",
      value: 0,
      inherited: 7,
    });
    expect(apply({}, {}, [{ id: MIN_AGE_IDS.days, value: 0 }])).toEqual({
      ok: true,
      value: { min_age_days: 0 },
    });
    expect(apply({}, org, [{ id: MIN_AGE_IDS.days, value: 0 }])).toEqual({
      ok: false,
      message: "days < 7",
    });
  });

  it("merges toward the stricter side: the larger days, per-ecosystem maximum, organization block and off locked", () => {
    const s = tenantStates(
      { min_age_days: 14, min_age_overrides: { pypi: 10, npm: 5 } },
      org,
    );
    expect(s[MIN_AGE_IDS.days]).toEqual({
      kind: "overridden",
      value: 14,
      inherited: 7,
    });
    expect(s[MIN_AGE_IDS.overrides]).toEqual({
      kind: "overridden",
      value: encodeOverrides({ npm: 30, pypi: 10 }),
      inherited: encodeOverrides({ npm: 30 }),
    });
    expect(s[MIN_AGE_IDS.unknown]).toMatchObject({
      kind: "locked",
      value: "block",
    });
    expect(
      tenantStates({ min_age_days: 3 }, org)[MIN_AGE_IDS.days],
    ).toMatchObject({ value: 7, inherited: 7 });
    expect(
      tenantStates({}, { min_age_security_fix_bypass: "off" })[
        MIN_AGE_IDS.bypass
      ],
    ).toMatchObject({ kind: "locked", value: "off" });
  });

  it("locks unknown ages to block for an organization that requires an age, but not the bypass, which defaults to automatic", () => {
    const own = {
      min_age_unknown_action: "allow",
      min_age_security_fix_bypass: "auto",
    };
    for (const org of [
      { min_age_days: 14 },
      { min_age_overrides: { npm: 14 } },
    ]) {
      const s = tenantStates(own, org);
      expect(s[MIN_AGE_IDS.unknown]).toMatchObject({
        kind: "locked",
        value: "block",
      });
      expect(s[MIN_AGE_IDS.bypass]).toMatchObject({
        kind: "overridden",
        value: "auto",
      });
    }
    expect(
      apply(own, { min_age_days: 14 }, [{ id: MIN_AGE_IDS.days, value: 14 }]),
    ).toEqual({
      ok: true,
      value: { min_age_days: 14, min_age_security_fix_bypass: "auto" },
    });
    expect(
      apply(own, { min_age_security_fix_bypass: "off" }, [
        { id: MIN_AGE_IDS.days, value: 3 },
      ]),
    ).toEqual({
      ok: true,
      value: { min_age_days: 3, min_age_unknown_action: "allow" },
    });
    expect(
      tenantStates(own, { min_age_days: 14, min_age_unknown_action: "allow" })[
        MIN_AGE_IDS.unknown
      ],
    ).toMatchObject({ kind: "overridden", value: "allow" });
    expect(tenantStates(own, {})[MIN_AGE_IDS.bypass]).toMatchObject({
      kind: "overridden",
      value: "auto",
    });
  });

  it("treats an organization allow or auto as a default the tenant can tighten or keep", () => {
    const s = tenantStates(
      { min_age_unknown_action: "block" },
      { min_age_unknown_action: "allow", min_age_security_fix_bypass: "auto" },
    );
    expect(s[MIN_AGE_IDS.unknown]).toEqual({
      kind: "overridden",
      value: "block",
      inherited: "allow",
    });
    expect(s[MIN_AGE_IDS.bypass]).toEqual({
      kind: "inherited",
      inherited: "auto",
    });
  });

  it("writes the tenant's own days and removes the key when cleared, keeping other keys", () => {
    expect(
      apply({ keep: 1 }, org, [{ id: MIN_AGE_IDS.days, value: 14 }]),
    ).toEqual({
      ok: true,
      value: { keep: 1, min_age_days: 14 },
    });
    expect(
      apply({ min_age_days: 14, keep: 1 }, org, [
        { id: MIN_AGE_IDS.days, value: NOT_SET },
      ]),
    ).toEqual({ ok: true, value: { keep: 1 } });
  });

  it("refuses days below the organization's floor", () => {
    expect(apply({}, org, [{ id: MIN_AGE_IDS.days, value: 5 }])).toEqual({
      ok: false,
      message: "days < 7",
    });
  });

  it("writes only the ecosystems the tenant sets, never the organization's own values", () => {
    const r = apply({}, org, [
      {
        id: MIN_AGE_IDS.overrides,
        value: encodeOverrides({ npm: 30, pypi: 10 }),
      },
    ]);
    expect(r).toEqual({ ok: true, value: { min_age_overrides: { pypi: 10 } } });
    expect(
      apply({ min_age_overrides: { pypi: 10 }, keep: 1 }, org, [
        { id: MIN_AGE_IDS.overrides, value: encodeOverrides({}) },
      ]),
    ).toEqual({ ok: true, value: { keep: 1 } });
  });

  it("names a stored entry for an ecosystem the age policy does not cover, and a save of the list drops it", () => {
    const own = { min_age_overrides: { pypi: 10, terraform: 5, docker: 9 } };
    // Terraform is covered, Docker is not; an entry that would change nothing is not named.
    expect(
      uncoveredOverrides(own.min_age_overrides, MIN_AGE_ECOSYSTEMS),
    ).toEqual(["docker"]);
    expect(
      uncoveredOverrides({ docker: 0, helm: 3, cobol: 2 }, MIN_AGE_ECOSYSTEMS),
    ).toEqual(["cobol"]);
    expect(uncoveredOverrides(undefined, MIN_AGE_ECOSYSTEMS)).toEqual([]);
    // The page edits the covered ecosystems only, so writing the list is what removes the entry.
    expect(
      apply(own, {}, [
        {
          id: MIN_AGE_IDS.overrides,
          value: encodeOverrides({ pypi: 12, terraform: 5 }),
        },
      ]),
    ).toEqual({
      ok: true,
      value: { min_age_overrides: { pypi: 12, terraform: 5 } },
    });
    // A change to another row leaves the stored list as it was.
    expect(apply(own, {}, [{ id: MIN_AGE_IDS.days, value: 3 }])).toEqual({
      ok: true,
      value: { ...own, min_age_days: 3 },
    });
  });

  it("refuses an ecosystem below its floor, the larger of the base days and the organization's override", () => {
    expect(
      apply({}, org, [
        { id: MIN_AGE_IDS.overrides, value: encodeOverrides({ pypi: 5 }) },
      ]),
    ).toEqual({ ok: false, message: "pypi < 7" });
    expect(
      apply({ min_age_overrides: { npm: 30 } }, org, [
        { id: MIN_AGE_IDS.overrides, value: encodeOverrides({ npm: 20 }) },
      ]),
    ).toEqual({ ok: false, message: "npm < 30" });
  });

  it("writes the unknown action and the bypass, and a reset removes each key", () => {
    expect(
      apply({}, {}, [
        { id: MIN_AGE_IDS.unknown, value: "allow" },
        { id: MIN_AGE_IDS.bypass, value: "auto" },
      ]),
    ).toEqual({
      ok: true,
      value: {
        min_age_unknown_action: "allow",
        min_age_security_fix_bypass: "auto",
      },
    });
    expect(
      resetTenantSetting(
        { min_age_unknown_action: "allow", min_age_days: 3, x: 1 },
        MIN_AGE_IDS.unknown,
      ),
    ).toEqual({ min_age_days: 3, x: 1 });
    expect(
      resetTenantSetting(
        { min_age_overrides: { npm: 3 }, x: 1 },
        MIN_AGE_IDS.overrides,
      ),
    ).toEqual({ x: 1 });
  });

  it("flags lowering, removing, allow and auto as weaker, not raising or a stricter value", () => {
    const own = {
      min_age_days: 14,
      min_age_overrides: { npm: 30 },
    };
    const states = tenantStates(own, {});
    const w = (id: string, value: string | number) =>
      weakens(states, [{ id, value }]);
    expect(w(MIN_AGE_IDS.days, 7)).toBe(true);
    expect(w(MIN_AGE_IDS.days, 0)).toBe(true);
    expect(w(MIN_AGE_IDS.days, NOT_SET)).toBe(true);
    expect(w(MIN_AGE_IDS.days, 30)).toBe(false);
    expect(w(MIN_AGE_IDS.overrides, encodeOverrides({ npm: 10 }))).toBe(true);
    expect(w(MIN_AGE_IDS.overrides, encodeOverrides({}))).toBe(true);
    expect(w(MIN_AGE_IDS.overrides, encodeOverrides({ npm: 60, go: 1 }))).toBe(
      false,
    );
    expect(w(MIN_AGE_IDS.unknown, "allow")).toBe(true);
    expect(
      weakens(tenantStates({ min_age_security_fix_bypass: "off" }, {}), [
        { id: MIN_AGE_IDS.bypass, value: "auto" },
      ]),
    ).toBe(true);
    expect(
      weakens(orgStates({ min_age_security_fix_bypass: "off" }, []), [
        { id: MIN_AGE_IDS.bypass, value: NOT_SET },
      ]),
    ).toBe(true);
    expect(
      weakens(tenantStates({ min_age_unknown_action: "allow" }, {}), [
        { id: MIN_AGE_IDS.unknown, value: "block" },
      ]),
    ).toBe(false);
  });

  it("counts tenants that set their own value at organization level", () => {
    const tenants = [
      {
        id: "a",
        organization_id: "o",
        name: "a",
        slug: "a",
        settings: { min_age_days: 3, min_age_overrides: { go: 2 } },
      },
      { id: "b", organization_id: "o", name: "b", slug: "b" },
    ];
    const s = orgStates(org, tenants);
    expect(s[MIN_AGE_IDS.days]).toEqual({
      kind: "source",
      value: 7,
      tenants: { total: 2, overriding: 1 },
    });
    expect(s[MIN_AGE_IDS.overrides]).toMatchObject({
      value: encodeOverrides({ npm: 30 }),
      tenants: { total: 2, overriding: 1 },
    });
    expect(s[MIN_AGE_IDS.unknown]).toMatchObject({ value: "block" });
    expect(s[MIN_AGE_IDS.bypass]).toMatchObject({ value: "unset" });
  });

  it("shows an organization's days as not set when it has none, and counts a tenant's 0 as its own", () => {
    const s = orgStates({}, [
      {
        id: "a",
        organization_id: "o",
        name: "a",
        slug: "a",
        settings: { min_age_days: 0 },
      },
    ]);
    expect(s[MIN_AGE_IDS.days]).toEqual({
      kind: "source",
      value: NOT_SET,
      tenants: { total: 1, overriding: 1 },
    });
    expect(applyOrgChanges({}, [{ id: MIN_AGE_IDS.days, value: 0 }])).toEqual({
      min_age_days: 0,
    });
  });

  it("writes the organization's values, dropping cleared ones and the unset enums", () => {
    expect(
      applyOrgChanges(
        {
          min_age_days: 7,
          min_age_unknown_action: "block",
          min_age_security_fix_bypass: "auto",
          keep: 1,
        },
        [
          { id: MIN_AGE_IDS.days, value: NOT_SET },
          { id: MIN_AGE_IDS.unknown, value: "unset" },
          { id: MIN_AGE_IDS.bypass, value: "off" },
          {
            id: MIN_AGE_IDS.overrides,
            value: encodeOverrides({ npm: 30, go: 0 }),
          },
        ],
      ),
    ).toEqual({
      keep: 1,
      min_age_security_fix_bypass: "off",
      min_age_overrides: { npm: 30 },
    });
    expect(
      applyOrgChanges({ min_age_overrides: { npm: 3 } }, [
        { id: MIN_AGE_IDS.overrides, value: encodeOverrides({}) },
      ]),
    ).toEqual({});
  });
});

describe("name reputation", () => {
  const apply = (
    own: Record<string, unknown>,
    org: Record<string, unknown>,
    changes: { id: string; value: string | number }[],
  ) => applyTenantChanges(own, org, tenantStates(own, org), changes, m);

  it("defaults to warn, which a tenant can tighten to block", () => {
    expect(OWNED_KEYS).toContain("reputation_action");
    expect(tenantStates({}, {})[REPUTATION_ID]).toEqual({
      kind: "inherited",
      inherited: "warn",
    });
    expect(
      tenantStates({ reputation_action: "block" }, {})[REPUTATION_ID],
    ).toEqual({ kind: "overridden", value: "block", inherited: "warn" });
    expect(apply({}, {}, [{ id: REPUTATION_ID, value: "block" }])).toEqual({
      ok: true,
      value: { reputation_action: "block" },
    });
    expect(
      resetTenantSetting({ reputation_action: "block", x: 1 }, REPUTATION_ID),
    ).toEqual({ x: 1 });
  });

  it("locks the organization's block, and drops a stored warn on save", () => {
    const org = { reputation_action: "block" };
    expect(
      tenantStates({ reputation_action: "warn" }, org)[REPUTATION_ID],
    ).toEqual({ kind: "locked", value: "block", lockedBy: "organization" });
    expect(
      apply({ reputation_action: "warn", x: 1 }, org, [
        { id: MIN_AGE_IDS.days, value: 9 },
      ]),
    ).toEqual({ ok: true, value: { x: 1, min_age_days: 9 } });
  });

  it("writes and counts the organization's value, and asks before block is lifted", () => {
    const tenants = [
      {
        id: "a",
        organization_id: "o",
        name: "a",
        slug: "a",
        settings: { reputation_action: "block" },
      },
      { id: "b", organization_id: "o", name: "b", slug: "b" },
    ];
    expect(orgStates({}, tenants)[REPUTATION_ID]).toEqual({
      kind: "source",
      value: NOT_SET,
      tenants: { total: 2, overriding: 1 },
    });
    expect(
      applyOrgChanges({ reputation_action: "block" }, [
        { id: REPUTATION_ID, value: NOT_SET },
      ]),
    ).toEqual({});
    const states = orgStates({ reputation_action: "block" }, []);
    expect(weakens(states, [{ id: REPUTATION_ID, value: "warn" }])).toBe(true);
    expect(weakens(states, [{ id: REPUTATION_ID, value: NOT_SET }])).toBe(true);
    expect(
      weakens(orgStates({}, []), [{ id: REPUTATION_ID, value: "block" }]),
    ).toBe(false);
  });
});
