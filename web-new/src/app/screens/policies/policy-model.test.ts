import { describe, expect, it } from "vitest";

import {
  MIN_AGE_IDS,
  OWNED_KEYS,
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
  weakens,
} from "./policy-model";

const m = {
  belowFloor: (source: string, field: string, floor: string) =>
    `${source} ${field} < ${floor}`,
  blockBelowQuarantine: (source: string) => `${source} block below quarantine`,
  minAgeBelowFloor: (eco: string | null, floor: number) =>
    `${eco ?? "days"} < ${floor}`,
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
    expect(s[settingId("npm", "enabled")]).toEqual({
      kind: "inherited",
      inherited: false,
    });
    expect(s[settingId("npm", "quarantine")]).toEqual({
      kind: "inherited",
      inherited: "high",
    });
    expect(s[ecoId("npm")]).toEqual({ kind: "inherited", inherited: true });
  });

  it("shows the organization's floor as the inherited value and applies it to a lower own value", () => {
    const s = tenantStates(
      { npm_advisory_quarantine_severity: "low" },
      { npm_advisory_quarantine_severity: "moderate" },
    );
    expect(s[settingId("npm", "quarantine")]).toEqual({
      kind: "overridden",
      value: "moderate",
      inherited: "moderate",
    });
  });

  it("locks a boolean the organization sets, and every ecosystem when it sets a list", () => {
    const s = tenantStates(
      { osv_quarantine_enabled: true },
      { osv_quarantine_enabled: false, disabled_ecosystems: ["pypi"] },
    );
    expect(s[settingId("osv", "enabled")]).toMatchObject({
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

  it("writes both thresholds when turning a source on with none set, and keeps unknown keys", () => {
    const r = apply({ other: 1 }, {}, [
      { id: settingId("npm", "enabled"), value: true },
    ]);
    expect(r).toEqual({
      ok: true,
      value: {
        other: 1,
        npm_advisory_quarantine_enabled: true,
        npm_advisory_quarantine_severity: "high",
        npm_advisory_block_severity: "critical",
      },
    });
  });

  it("refuses a value below the organization's floor", () => {
    const r = apply({}, { osv_quarantine_severity: "high" }, [
      { id: settingId("osv", "quarantine"), value: "low" },
    ]);
    expect(r.ok).toBe(false);
  });

  it("refuses a block threshold below the quarantine threshold", () => {
    const r = apply({}, {}, [
      { id: settingId("npm", "block"), value: "moderate" },
    ]);
    expect(r).toEqual({
      ok: false,
      message: "npm block below quarantine",
    });
  });

  it("names the source, field and minimum when a value is below the organization's floor", () => {
    const r = apply({}, { osv_block_severity: "high" }, [
      { id: settingId("osv", "block"), value: "moderate" },
    ]);
    expect(r).toEqual({ ok: false, message: "osv block < high" });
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
});

describe("resetTenantSetting", () => {
  it("removes one key, or one ecosystem from the list", () => {
    expect(
      resetTenantSetting(
        { npm_advisory_block_severity: "high", x: 1 },
        settingId("npm", "block"),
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
      settings: { osv_block_severity: "high", disabled_ecosystems: ["go"] },
    },
    { id: "b", organization_id: "o", name: "b", slug: "b" },
  ];

  it("counts the tenants that set their own value", () => {
    const s = orgStates({ osv_block_severity: "critical" }, tenants);
    expect(s[settingId("osv", "block")]).toEqual({
      kind: "source",
      value: "critical",
      tenants: { total: 2, overriding: 1 },
    });
    expect(s[settingId("npm", "block")]).toMatchObject({ value: "none" });
    expect(s[ecoId("go")]).toMatchObject({
      value: true,
      tenants: { total: 2, overriding: 1 },
    });
  });

  it("removes a floor set to none and the denylist key when it empties", () => {
    expect(
      applyOrgChanges({ osv_block_severity: "high", keep: 1 }, [
        { id: settingId("osv", "block"), value: "none" },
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
      npm_advisory_quarantine_enabled: true,
      npm_advisory_quarantine_fail_closed: true,
    },
    {},
  );
  it("flags turning enforcement off or a laxer threshold, not the reverse", () => {
    expect(
      weakens(states, [{ id: settingId("npm", "enabled"), value: false }]),
    ).toBe(true);
    expect(
      weakens(states, [{ id: settingId("npm", "failClosed"), value: false }]),
    ).toBe(true);
    expect(
      weakens(states, [
        { id: settingId("npm", "quarantine"), value: "critical" },
      ]),
    ).toBe(true);
    expect(
      weakens(states, [{ id: settingId("npm", "quarantine"), value: "low" }]),
    ).toBe(false);
    expect(
      weakens(states, [{ id: settingId("osv", "enabled"), value: true }]),
    ).toBe(false);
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

  it("is inherited with no policy, blocking unknown ages, and no bypass when nothing is set", () => {
    const s = tenantStates({}, {});
    expect(s[MIN_AGE_IDS.days]).toEqual({ kind: "inherited", inherited: 0 });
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
      inherited: "off",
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

  it("writes the tenant's own days and removes the key on none, keeping other keys", () => {
    expect(
      apply({ keep: 1 }, org, [{ id: MIN_AGE_IDS.days, value: 14 }]),
    ).toEqual({
      ok: true,
      value: { keep: 1, min_age_days: 14 },
    });
    expect(
      apply({ min_age_days: 14, keep: 1 }, org, [
        { id: MIN_AGE_IDS.days, value: 0 },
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
    expect(w(MIN_AGE_IDS.days, 30)).toBe(false);
    expect(w(MIN_AGE_IDS.overrides, encodeOverrides({ npm: 10 }))).toBe(true);
    expect(w(MIN_AGE_IDS.overrides, encodeOverrides({}))).toBe(true);
    expect(w(MIN_AGE_IDS.overrides, encodeOverrides({ npm: 60, go: 1 }))).toBe(
      false,
    );
    expect(w(MIN_AGE_IDS.unknown, "allow")).toBe(true);
    expect(w(MIN_AGE_IDS.bypass, "auto")).toBe(true);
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

  it("writes the organization's values, dropping empty ones and the unset enums", () => {
    expect(
      applyOrgChanges(
        {
          min_age_days: 7,
          min_age_unknown_action: "block",
          min_age_security_fix_bypass: "auto",
          keep: 1,
        },
        [
          { id: MIN_AGE_IDS.days, value: 0 },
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
