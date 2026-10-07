import { describe, expect, it } from "vitest";

import {
  orgAppliedFilterCount,
  orgSetSignature,
  resolveOrgBlockedFilters,
  validateOrgBlockedSearch,
} from "./org-blocked-state";

describe("validateOrgBlockedSearch", () => {
  it("keeps the tenant list's params and adds tenant ids", () => {
    expect(
      validateOrgBlockedSearch({
        status: "active",
        gate: "min_age,bogus",
        tenant: "t1,t2,t1",
        entry: "e1",
        junk: "x",
      }),
    ).toMatchObject({
      status: "active",
      gate: "min_age",
      tenant: "t1,t2",
      entry: "e1",
    });
  });
  it("drops malformed tenant values and never throws", () => {
    expect(
      validateOrgBlockedSearch({ tenant: "a b,,!" }).tenant,
    ).toBeUndefined();
    expect(validateOrgBlockedSearch({}).tenant).toBeUndefined();
  });
});

describe("resolveOrgBlockedFilters", () => {
  it("defaults to active only across all tenants", () => {
    expect(resolveOrgBlockedFilters({})).toMatchObject({
      status: ["active"],
      tenant: [],
    });
    expect(resolveOrgBlockedFilters({ tenant: "t1,t2" }).tenant).toEqual([
      "t1",
      "t2",
    ]);
  });
});

describe("org counts and signature", () => {
  it("counts each tenant as a filter", () => {
    expect(orgAppliedFilterCount({})).toBe(0);
    expect(orgAppliedFilterCount({ tenant: "t1,t2", gate: "license" })).toBe(3);
  });
  it("changes with the tenant", () => {
    expect(orgSetSignature({ tenant: "t1" }, 25)).not.toBe(
      orgSetSignature({ tenant: "t2" }, 25),
    );
  });
});
