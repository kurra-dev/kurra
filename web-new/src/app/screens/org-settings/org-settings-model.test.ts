import { msg } from "@lingui/core/macro";
import { describe, expect, it } from "vitest";

import type { Entitlements } from "../../lib/types-shell";
import { nameChanged, validateOrgName } from "./general/general-model";
import {
  limitsChanged,
  limitsPatch,
  readLimits,
  validateLimits,
} from "./limits/limits-model";
import {
  resolveSections,
  sectionStatus,
  type OrgSettingsSection,
} from "./section-access";
import { ORG_SETTINGS_SECTIONS, settingsSectionHref } from "./sections";

const section = (
  requires: OrgSettingsSection["requires"],
): OrgSettingsSection => ({
  id: "x",
  label: msg({ id: "test.x", message: "X" }),
  description: msg({ id: "test.x-d", message: "X section" }),
  requires,
  component: () => null,
});
const plan = (extra: Partial<Entitlements>): Entitlements =>
  ({ max_upstreams: 0, ...extra }) as Entitlements;

describe("section status", () => {
  it("omits a section the person lacks the permission for, before anything else", () => {
    const s = section({
      permission: "sso_connections:read",
      entitlement: "sso",
    });
    expect(sectionStatus(s, { permissions: [], entitlements: plan({}) })).toBe(
      "omitted",
    );
  });

  it("locks a section the plan lacks and shows it once the plan has it", () => {
    const s = section({ entitlement: "sso" });
    expect(
      sectionStatus(s, { permissions: [], entitlements: plan({ sso: false }) }),
    ).toBe("locked");
    expect(
      sectionStatus(s, { permissions: [], entitlements: plan({ sso: true }) }),
    ).toBe("ready");
  });

  it("does not lock while the plan is unknown (loading, or not readable)", () => {
    const s = section({ entitlement: "sso" });
    expect(sectionStatus(s, { permissions: [], entitlements: undefined })).toBe(
      "ready",
    );
    expect(sectionStatus(s, { permissions: [], entitlements: null })).toBe(
      "ready",
    );
  });

  it("replaces a section the edition cannot offer, ahead of the plan check", () => {
    const s = section({
      entitlement: "private_network_allowlist",
      edition: ["enterprise"],
    });
    const access = (edition: Entitlements["edition"]) => ({
      permissions: [],
      entitlements: plan({ edition, private_network_allowlist: false }),
    });
    expect(sectionStatus(s, access("saas"))).toBe("edition-unavailable");
    expect(sectionStatus(s, access("oss"))).toBe("edition-unavailable");
    expect(sectionStatus(s, access("enterprise"))).toBe("locked");
    // An older server sends no edition: nothing is hidden for it.
    expect(sectionStatus(s, access(undefined))).toBe("locked");
  });

  it("resolves the registry in order", () => {
    const resolved = resolveSections(ORG_SETTINGS_SECTIONS, {
      permissions: ["organizations:read"],
      entitlements: null,
    });
    expect(resolved.map((r) => [r.section.id, r.status])).toEqual([
      ["general", "ready"],
      ["limits", "omitted"],
      ["sso", "omitted"],
      ["network-allowlist", "omitted"],
      ["workload-identity", "omitted"],
    ]);
  });
});

describe("section links", () => {
  it("links a registered section, and nothing for one that is not registered", () => {
    expect(settingsSectionHref("limits")).toBe(
      "/dashboard/organization/settings#limits",
    );
    expect(settingsSectionHref("network-allowlist")).toBe(
      "/dashboard/organization/settings#network-allowlist",
    );
    expect(settingsSectionHref("not-a-section")).toBeUndefined();
  });
});

describe("organization name", () => {
  it("is required once trimmed and at most 80 characters", () => {
    expect(validateOrgName("   ")).toBe("required");
    expect(validateOrgName("Acme")).toBeUndefined();
    expect(validateOrgName(` ${"x".repeat(80)} `)).toBeUndefined();
    expect(validateOrgName("x".repeat(81))).toBe("too-long");
    // 80 characters, not 80 UTF-16 units.
    expect(validateOrgName("😀".repeat(80))).toBeUndefined();
  });

  it("counts only a change of the trimmed name", () => {
    expect(nameChanged(" Acme ", "Acme")).toBe(false);
    expect(nameChanged("Acme 2", "Acme")).toBe(true);
  });
});

describe("operational limits", () => {
  it("reads the saved values and ignores what the server would ignore", () => {
    expect(
      readLimits({
        token_max_lifetime_days: 30,
        workload_identity_token_ttl_seconds: 600,
      }),
    ).toEqual({ ceilingDays: 30, ttlSeconds: 600 });
    expect(
      readLimits({
        token_max_lifetime_days: "30",
        workload_identity_token_ttl_seconds: 5,
      }),
    ).toEqual({ ceilingDays: null, ttlSeconds: null });
    expect(readLimits({})).toEqual({ ceilingDays: null, ttlSeconds: null });
  });

  it("validates the ceiling and the lifetime range, allowing empty", () => {
    expect(validateLimits({ ceilingDays: null, ttlSeconds: null })).toEqual([]);
    expect(validateLimits({ ceilingDays: 1, ttlSeconds: 60 })).toEqual([]);
    expect(validateLimits({ ceilingDays: 0, ttlSeconds: 3600 })).toEqual([
      "ceiling",
    ]);
    expect(validateLimits({ ceilingDays: 2.5, ttlSeconds: 59 })).toEqual([
      "ceiling",
      "ttl",
    ]);
    expect(validateLimits({ ceilingDays: 5, ttlSeconds: 3601 })).toEqual([
      "ttl",
    ]);
  });

  it("patches only what changed, with null for an emptied field", () => {
    const saved = { ceilingDays: 30, ttlSeconds: null };
    expect(limitsPatch(saved, saved)).toEqual({});
    expect(limitsChanged(saved, saved)).toBe(false);
    expect(limitsPatch(saved, { ceilingDays: null, ttlSeconds: 900 })).toEqual({
      token_max_lifetime_days: null,
      workload_identity_token_ttl_seconds: 900,
    });
  });
});
