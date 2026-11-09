import { describe, expect, it } from "vitest";

import {
  OWNED_KEYS,
  applyOrgChanges,
  applyTenantChanges,
  orgStates,
  resetTenantSetting,
  tenantStates,
  uncoveredOverrides,
  weakens,
} from "./policy-model";
import {
  ATTESTATION_ECOSYSTEMS,
  MAX_PATTERNS,
  MAX_PATTERN_LENGTH,
  SIGNATURE_ECOSYSTEMS,
  VERIFICATION_IDS as I,
  VERIFICATION_KEYS as K,
  decodeModes,
  decodePatterns,
  encodeModes,
  encodePatterns,
  modeFloor,
  modeOverridesOf,
  normalizePatterns,
  patternListProblem,
  verificationWeakens,
} from "./verification-model";

const m = {
  belowFloor: (floor: string) => `block < ${floor}`,
  minAgeBelowFloor: (eco: string | null, floor: number) =>
    `${eco ?? "days"} < ${floor}`,
  modeBelowFloor: (eco: string | null, floor: string) =>
    `${eco ?? "mode"} < ${floor}`,
  patternListTooLong: () => "too many",
  patternTooLong: () => "too long",
};

const change = (id: string, value: string) => ({ id, value });
const modes = (map: Record<string, string>, e = ATTESTATION_ECOSYSTEMS) =>
  encodeModes(map, e);

describe("modes", () => {
  it("round-trip in the ecosystems' order, and drop what is not a mode or ecosystem", () => {
    const v = modes({ rubygems: "warn", npm: "require" });
    expect(JSON.parse(v)).toEqual([
      ["npm", "require"],
      ["rubygems", "warn"],
    ]);
    expect(decodeModes(v, ATTESTATION_ECOSYSTEMS)).toEqual({
      npm: "require",
      rubygems: "warn",
    });
    expect(
      decodeModes(
        JSON.stringify([
          ["go", "require"],
          ["npm", "strict"],
        ]),
        ATTESTATION_ECOSYSTEMS,
      ),
    ).toEqual({});
    expect(decodeModes("not json", ATTESTATION_ECOSYSTEMS)).toEqual({});
  });

  it("settings values keep only listed ecosystems and modes that refuse something", () => {
    expect(
      modeOverridesOf(
        { npm: "require", pypi: "off", go: "require", docker: "bogus" },
        ATTESTATION_ECOSYSTEMS,
      ),
    ).toEqual({ npm: "require" });
    expect(modeOverridesOf([], ATTESTATION_ECOSYSTEMS)).toEqual({});
  });

  it("an ecosystem's floor is the larger of the organization's base and its own override", () => {
    expect(modeFloor("warn", { npm: "require" }, "npm")).toBe("require");
    expect(modeFloor("warn", { npm: "require" }, "pypi")).toBe("warn");
    expect(modeFloor(undefined, {}, "pypi")).toBe("off");
  });
});

describe("patterns", () => {
  it("normalize by trimming, dropping empties and duplicates", () => {
    expect(normalizePatterns([" a ", "", "a", 3, "b"])).toEqual(["a", "b"]);
    expect(decodePatterns(encodePatterns([" x ", "x", "y"]))).toEqual([
      "x",
      "y",
    ]);
    expect(decodePatterns("nope")).toEqual([]);
  });

  it("know the server's limits", () => {
    expect(patternListProblem(["a"])).toBeNull();
    expect(
      patternListProblem(
        Array.from({ length: MAX_PATTERNS + 1 }, (_, i) => `p${i}`),
      ),
    ).toBe("too-many");
    expect(patternListProblem(["x".repeat(MAX_PATTERN_LENGTH + 1)])).toBe(
      "too-long",
    );
    expect(patternListProblem(["x".repeat(MAX_PATTERN_LENGTH)])).toBeNull();
  });
});

describe("rows", () => {
  it("a tenant with nothing set inherits the organization's modes and lists", () => {
    const org = {
      [K.sigMode]: "warn",
      [K.attMode]: "require",
      [K.attScope]: ["@org/*"],
      [K.attPublishers]: ["https://github.com/org/*"],
    };
    const s = tenantStates({}, org);
    expect(s[I.sigMode]).toEqual({ kind: "inherited", inherited: "warn" });
    expect(s[I.attMode]).toEqual({ kind: "inherited", inherited: "require" });
    expect(s[I.attScope]).toEqual({
      kind: "inherited",
      inherited: encodePatterns(["@org/*"]),
    });
    expect(s[I.attPublishers]).toEqual({
      kind: "inherited",
      inherited: encodePatterns(["https://github.com/org/*"]),
    });
    expect(tenantStates({}, {})[I.sigMode]).toEqual({
      kind: "inherited",
      inherited: "off",
    });
  });

  it("a tenant value below the organization's floor is raised to it, as the server merges, and is marked ignored", () => {
    const s = tenantStates({ [K.attMode]: "warn" }, { [K.attMode]: "require" });
    expect(s[I.attMode]).toEqual({
      kind: "overridden",
      value: "require",
      inherited: "require",
      ignored: "warn",
    });
    expect(
      tenantStates({ [K.attMode]: "require" }, { [K.attMode]: "warn" })[
        I.attMode
      ],
    ).not.toHaveProperty("ignored");
  });

  it("per-ecosystem modes merge to the stricter of the organization's and the tenant's", () => {
    const s = tenantStates(
      { [K.attOverrides]: { npm: "warn", pypi: "require" } },
      { [K.attOverrides]: { npm: "require" } },
    );
    expect(s[I.attOverrides]).toEqual({
      kind: "overridden",
      value: modes({ npm: "require", pypi: "require" }),
      inherited: modes({ npm: "require" }),
    });
  });

  it("scope adds the tenant's patterns to the organization's; publishers show the tenant's own list", () => {
    const s = tenantStates(
      {
        [K.attScope]: ["@team/*", "@org/*"],
        [K.attPublishers]: ["https://github.com/team/*"],
      },
      {
        [K.attScope]: ["@org/*"],
        [K.attPublishers]: ["https://github.com/org/*"],
      },
    );
    expect(s[I.attScope]).toEqual({
      kind: "overridden",
      value: encodePatterns(["@org/*", "@team/*"]),
      inherited: encodePatterns(["@org/*"]),
    });
    expect(s[I.attPublishers]).toEqual({
      kind: "overridden",
      value: encodePatterns(["https://github.com/team/*"]),
      inherited: encodePatterns(["https://github.com/org/*"]),
    });
  });

  it("the organization's rows count the tenants that set their own", () => {
    const s = orgStates({ [K.attMode]: "warn" }, [
      {
        id: "t1",
        organization_id: "o",
        name: "a",
        slug: "a",
        settings: { [K.attMode]: "require", [K.attScope]: ["x"] },
      },
      { id: "t2", organization_id: "o", name: "b", slug: "b", settings: {} },
    ]);
    expect(s[I.attMode]).toEqual({
      kind: "source",
      value: "warn",
      tenants: { total: 2, overriding: 1 },
    });
    expect(s[I.attScope]).toMatchObject({
      tenants: { total: 2, overriding: 1 },
    });
    expect(s[I.sigMode]).toMatchObject({
      value: "off",
      tenants: { overriding: 0 },
    });
  });
});

describe("tenant writes", () => {
  const states = (own = {}, org = {}) => tenantStates(own, org);

  it("fail below the organization's floor, for the base and for an ecosystem", () => {
    const org = {
      [K.attMode]: "warn",
      [K.attOverrides]: { npm: "require" },
    };
    const own = {};
    expect(
      applyTenantChanges(
        own,
        org,
        states(own, org),
        [change(I.attMode, "off")],
        m,
      ),
    ).toEqual({ ok: false, message: "mode < warn" });
    expect(
      applyTenantChanges(
        own,
        org,
        states(own, org),
        [change(I.attOverrides, modes({ npm: "warn" }))],
        m,
      ),
    ).toEqual({ ok: false, message: "npm < require" });
  });

  it("write a mode, dropping 'off' because the server treats it as unset", () => {
    const r = applyTenantChanges(
      { [K.sigMode]: "warn", other: 1 },
      {},
      states(),
      [change(I.sigMode, "require")],
      m,
    );
    expect(r).toEqual({
      ok: true,
      value: { [K.sigMode]: "require", other: 1 },
    });
    const off = applyTenantChanges(
      { [K.sigMode]: "warn" },
      {},
      states(),
      [change(I.sigMode, "off")],
      m,
    );
    expect(off).toEqual({ ok: true, value: {} });
  });

  it("write only the per-ecosystem modes the tenant sets itself", () => {
    const org = { [K.attOverrides]: { npm: "require" } };
    const r = applyTenantChanges(
      {},
      org,
      states({}, org),
      [change(I.attOverrides, modes({ npm: "require", pypi: "warn" }))],
      m,
    );
    expect(r).toEqual({
      ok: true,
      value: { [K.attOverrides]: { pypi: "warn" } },
    });
  });

  it("write only scope patterns the organization does not already supply", () => {
    const org = { [K.attScope]: ["@org/*"] };
    const r = applyTenantChanges(
      {},
      org,
      states({}, org),
      [change(I.attScope, encodePatterns(["@org/*", "@team/*"]))],
      m,
    );
    expect(r).toEqual({ ok: true, value: { [K.attScope]: ["@team/*"] } });
    const nothing = applyTenantChanges(
      { [K.attScope]: ["@team/*"] },
      org,
      states({}, org),
      [change(I.attScope, encodePatterns(["@org/*"]))],
      m,
    );
    expect(nothing).toEqual({ ok: true, value: {} });
  });

  it("write the tenant's publisher list as its own, and never copy the organization's unchanged", () => {
    const org = {
      [K.attPublishers]: [
        "https://github.com/org/*",
        "https://github.com/partner/*",
      ],
    };
    const narrowed = applyTenantChanges(
      {},
      org,
      states({}, org),
      [change(I.attPublishers, encodePatterns(["https://github.com/org/*"]))],
      m,
    );
    expect(narrowed).toEqual({
      ok: true,
      value: { [K.attPublishers]: ["https://github.com/org/*"] },
    });
    const unchanged = applyTenantChanges(
      {},
      org,
      states({}, org),
      [change(I.attPublishers, encodePatterns(org[K.attPublishers]))],
      m,
    );
    expect(unchanged).toEqual({ ok: true, value: {} });
  });

  it("refuse a list the server would", () => {
    const long = encodePatterns(["x".repeat(MAX_PATTERN_LENGTH + 1)]);
    expect(
      applyTenantChanges({}, {}, states(), [change(I.attScope, long)], m),
    ).toEqual({ ok: false, message: "too long" });
    const many = encodePatterns(
      Array.from({ length: MAX_PATTERNS + 1 }, (_, i) => `p${i}`),
    );
    expect(
      applyTenantChanges({}, {}, states(), [change(I.attPublishers, many)], m),
    ).toEqual({ ok: false, message: "too many" });
  });

  it("carry unknown keys through untouched, and own every key it writes", () => {
    const r = applyTenantChanges(
      { custom_key: { a: 1 }, [K.attMode]: "warn" },
      {},
      states(),
      [change(I.sigMode, "warn")],
      m,
    );
    expect(r).toEqual({
      ok: true,
      value: { custom_key: { a: 1 }, [K.attMode]: "warn", [K.sigMode]: "warn" },
    });
    for (const key of Object.values(K)) expect(OWNED_KEYS).toContain(key);
  });

  it("reset removes only the row's key", () => {
    const own = {
      [K.sigMode]: "warn",
      [K.attMode]: "warn",
      [K.attScope]: ["a"],
      keep: true,
    };
    expect(resetTenantSetting(own, I.attScope)).toEqual({
      [K.sigMode]: "warn",
      [K.attMode]: "warn",
      keep: true,
    });
    expect(resetTenantSetting(own, I.sigMode)[K.sigMode]).toBeUndefined();
  });
});

describe("organization writes", () => {
  it("remove a key for 'off' or an empty list, and keep other keys", () => {
    const org = {
      [K.sigMode]: "require",
      [K.attScope]: ["a"],
      [K.attOverrides]: { npm: "warn" },
      keep: 1,
    };
    const next = applyOrgChanges(org, [
      change(I.sigMode, "off"),
      change(I.attScope, encodePatterns([])),
      change(I.attOverrides, modes({})),
      change(I.attMode, "warn"),
      change(I.attPublishers, encodePatterns([" https://x/* ", "https://x/*"])),
    ]);
    expect(next).toEqual({
      keep: 1,
      [K.attMode]: "warn",
      [K.attPublishers]: ["https://x/*"],
    });
  });

  it("write per-ecosystem modes in the server's shape", () => {
    expect(
      applyOrgChanges({}, [
        change(
          I.sigOverrides,
          encodeModes({ npm: "require", go: "warn" }, SIGNATURE_ECOSYSTEMS),
        ),
      ]),
    ).toEqual({ [K.sigOverrides]: { npm: "require", go: "warn" } });
  });

  it("drop a stored mode for an ecosystem the policy does not cover when the list is saved", () => {
    // PyPI publishes attestations, not signatures, so a signature mode for it does nothing.
    const org = { [K.sigOverrides]: { pypi: "require", go: "warn" } };
    expect(
      uncoveredOverrides(org[K.sigOverrides], SIGNATURE_ECOSYSTEMS),
    ).toEqual(["pypi"]);
    expect(
      applyOrgChanges(org, [
        change(
          I.sigOverrides,
          encodeModes({ go: "require" }, SIGNATURE_ECOSYSTEMS),
        ),
      ]),
    ).toEqual({ [K.sigOverrides]: { go: "require" } });
  });
});

describe("weakening", () => {
  it("is a lower mode, in the base or in an ecosystem", () => {
    expect(verificationWeakens(I.attMode, "require", "warn")).toBe(true);
    expect(verificationWeakens(I.attMode, "warn", "require")).toBe(false);
    expect(
      verificationWeakens(
        I.attOverrides,
        modes({ npm: "require" }),
        modes({ npm: "warn" }),
      ),
    ).toBe(true);
    expect(
      verificationWeakens(I.attOverrides, modes({ npm: "require" }), modes({})),
    ).toBe(true);
    expect(
      verificationWeakens(
        I.attOverrides,
        modes({ npm: "warn" }),
        modes({ npm: "warn", pypi: "require" }),
      ),
    ).toBe(false);
  });

  it("is a scope pattern taken out", () => {
    const two = encodePatterns(["a", "b"]);
    expect(verificationWeakens(I.attScope, two, encodePatterns(["a"]))).toBe(
      true,
    );
    expect(verificationWeakens(I.attScope, encodePatterns(["a"]), two)).toBe(
      false,
    );
  });

  it("is a publisher accepted that was not, or the list cleared", () => {
    const one = encodePatterns(["https://github.com/a/*"]);
    expect(
      verificationWeakens(
        I.attPublishers,
        one,
        encodePatterns(["https://github.com/a/*", "https://github.com/b/*"]),
      ),
    ).toBe(true);
    expect(verificationWeakens(I.attPublishers, one, encodePatterns([]))).toBe(
      true,
    );
    expect(verificationWeakens(I.attPublishers, encodePatterns([]), one)).toBe(
      false,
    );
  });

  it("is reported by weakens() for a change to these rows, and not for rows it does not own", () => {
    const s = tenantStates({ [K.attMode]: "require" }, {});
    expect(weakens(s, [change(I.attMode, "warn")])).toBe(true);
    expect(weakens(s, [change(I.attMode, "require")])).toBe(false);
    expect(
      verificationWeakens("advisory.block", "high", "low"),
    ).toBeUndefined();
  });
});
