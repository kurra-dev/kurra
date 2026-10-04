import { describe, expect, it } from "vitest";

import {
  applyOrgChanges,
  applyTenantChanges,
  ecoId,
  floorMerge,
  orgStates,
  resetTenantSetting,
  settingId,
  tenantStates,
  weakens,
} from "./policy-model";

const m = {
  belowFloor: (source: string, field: string, floor: string) =>
    `${source} ${field} < ${floor}`,
  blockBelowQuarantine: (source: string) => `${source} block below quarantine`,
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
