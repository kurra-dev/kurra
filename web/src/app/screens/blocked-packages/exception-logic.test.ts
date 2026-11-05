import { describe, expect, it } from "vitest";

import type { BlockedEntry } from "../../lib/types-blocked";
import type { GovernanceException } from "../../lib/types-shell";
import {
  blockReasonProblem,
  buildBlockBody,
  buildExceptionBody,
  effectiveScope,
  exceptionSupported,
  expiresAt,
  expiryProblem,
  initialForm,
  matchOverride,
  narrowScope,
  recheckSupported,
  validateException,
} from "./exception-logic";

const entry = (over: Partial<BlockedEntry> = {}): BlockedEntry => ({
  id: "e1",
  ecosystem: "npm",
  hosted: false,
  name: "left-pad",
  version: "1.0.0",
  gate: "advisory",
  reasons: [],
  reference_ids: ["GHSA-aaaa", "GHSA-bbbb"],
  first_blocked_at: "2026-10-01T00:00:00Z",
  last_blocked_at: "2026-10-02T00:00:00Z",
  block_count: 1,
  status: "active",
  tenant_id: "t1",
  ...over,
});

const NOW = new Date("2026-10-08T00:00:00Z");

describe("exceptionSupported", () => {
  it("covers all six checks and not a gate this app doesn't know", () => {
    expect(
      [
        "advisory",
        "advisory_unavailable",
        "license",
        "governance",
        "reputation",
        "min_age",
      ].every(exceptionSupported),
    ).toBe(true);
    expect(exceptionSupported("mystery")).toBe(false);
    expect(exceptionSupported("scan")).toBe(false);
  });
});

describe("recheckSupported", () => {
  it("covers every check except release age", () => {
    expect(
      [
        "governance",
        "advisory",
        "advisory_unavailable",
        "license",
        "reputation",
      ].every(recheckSupported),
    ).toBe(true);
    expect(recheckSupported("min_age")).toBe(false);
    expect(recheckSupported("mystery")).toBe(false);
  });
});

describe("scope", () => {
  it("narrows advisory, license, release age and reputation", () => {
    expect(narrowScope("advisory")).toBe("advisory");
    expect(narrowScope("license")).toBe("license");
    expect(narrowScope("min_age")).toBe("min_age");
    expect(narrowScope("reputation")).toBe("reputation");
    expect(effectiveScope("min_age", "check")).toBe("min_age");
    expect(effectiveScope("reputation", "all")).toBe("all");
    expect(narrowScope("governance")).toBeNull();
    expect(narrowScope("advisory_unavailable")).toBeNull();
  });
  it("is all when the narrow option is not offered or not chosen", () => {
    expect(effectiveScope("advisory", "check")).toBe("advisory");
    expect(effectiveScope("advisory", "all")).toBe("all");
    expect(effectiveScope("advisory_unavailable", "check")).toBe("all");
  });
});

describe("expiresAt", () => {
  it("counts days from now and omits never", () => {
    expect(expiresAt("never", NOW)).toBeUndefined();
    expect(expiresAt("30d", NOW)).toBe("2026-11-07T00:00:00.000Z");
    expect(expiresAt("90d", NOW)).toBe("2027-01-06T00:00:00.000Z");
    expect(expiresAt("1y", NOW)).toBe("2027-10-08T00:00:00.000Z");
  });
  it("counts custom days from now, and lasts through a custom date", () => {
    expect(expiresAt("custom-days", NOW, { days: 10 })).toBe(
      "2026-10-18T00:00:00.000Z",
    );
    expect(expiresAt("custom-days", NOW, { days: null })).toBeUndefined();
    expect(
      expiresAt("custom-date", NOW, { date: "2026-12-25T00:00:00Z" }),
    ).toBe("2026-12-26T00:00:00.000Z");
    expect(expiresAt("custom-date", NOW, { date: null })).toBeUndefined();
  });
});

describe("expiryProblem", () => {
  const base = {
    expiry: "custom-days" as const,
    expiryDays: null,
    expiryDate: null,
  };
  it("needs whole custom days from 1 to 3650", () => {
    expect(expiryProblem(base, NOW)).toBe("days-invalid");
    expect(expiryProblem({ ...base, expiryDays: 0 }, NOW)).toBe("days-invalid");
    expect(expiryProblem({ ...base, expiryDays: 3651 }, NOW)).toBe(
      "days-invalid",
    );
    expect(expiryProblem({ ...base, expiryDays: 1.5 }, NOW)).toBe(
      "days-invalid",
    );
    expect(expiryProblem({ ...base, expiryDays: 1 }, NOW)).toBeUndefined();
    expect(expiryProblem({ ...base, expiryDays: 3650 }, NOW)).toBeUndefined();
  });
  it("needs a custom date of today or later", () => {
    const date = { ...base, expiry: "custom-date" as const };
    expect(expiryProblem(date, NOW)).toBe("date-required");
    expect(
      expiryProblem({ ...date, expiryDate: "2026-10-06T00:00:00Z" }, NOW),
    ).toBe("date-past");
    expect(
      expiryProblem({ ...date, expiryDate: "2026-10-07T00:00:00Z" }, NOW),
    ).toBe("date-past");
    expect(
      expiryProblem({ ...date, expiryDate: "2026-10-08T00:00:00Z" }, NOW),
    ).toBeUndefined();
    expect(
      expiryProblem({ ...date, expiryDate: "2026-10-09T00:00:00Z" }, NOW),
    ).toBeUndefined();
  });
  it("accepts the presets", () => {
    expect(expiryProblem({ ...base, expiry: "never" }, NOW)).toBeUndefined();
    expect(expiryProblem({ ...base, expiry: "30d" }, NOW)).toBeUndefined();
  });
  it("is reported by validateException as the expires field", () => {
    const e = entry();
    expect(
      validateException(
        e,
        { ...initialForm(e), reason: "ok", expiry: "custom-days" },
        NOW,
      ).expires,
    ).toBe("days-invalid");
  });
  it("builds the body from a custom date", () => {
    const e = entry();
    expect(
      buildExceptionBody(
        e,
        {
          ...initialForm(e),
          reason: "x",
          expiry: "custom-date",
          expiryDate: "2026-12-25T00:00:00Z",
        },
        NOW,
      ).expires_at,
    ).toBe("2026-12-26T00:00:00.000Z");
  });
});

describe("buildExceptionBody", () => {
  it("builds the default: this version, only this check, accepted advisories, 90 days", () => {
    const e = entry();
    expect(
      buildExceptionBody(e, { ...initialForm(e), reason: " fp " }, NOW),
    ).toEqual({
      ecosystem: "npm",
      name: "left-pad",
      version: "1.0.0",
      decision: "allow",
      reason: "fp",
      scope: "advisory",
      accepted_advisory_ids: ["GHSA-aaaa", "GHSA-bbbb"],
      expires_at: "2027-01-06T00:00:00.000Z",
    });
  });
  it("names a hosted entry's package with hosted, and a mirror's without it", () => {
    const hosted = entry({ hosted: true });
    expect(
      buildExceptionBody(hosted, { ...initialForm(hosted), reason: "x" }, NOW),
    ).toMatchObject({ ecosystem: "npm", hosted: true, name: "left-pad" });
    const e = entry();
    expect(
      buildExceptionBody(e, { ...initialForm(e), reason: "x" }, NOW),
    ).not.toHaveProperty("hosted");
  });
  it("omits the version for every version and the list when accepting any advisory", () => {
    const e = entry();
    const body = buildExceptionBody(
      e,
      {
        ...initialForm(e),
        appliesTo: "package",
        limitAdvisories: false,
        expiry: "never",
        reason: "x",
      },
      NOW,
    );
    expect(body.version).toBeUndefined();
    expect(body.accepted_advisory_ids).toBeUndefined();
    expect(body.expires_at).toBeUndefined();
  });
  it("sends scope all with no list for all checks, and for a gate without a narrow scope", () => {
    const e = entry({ gate: "advisory_unavailable", reference_ids: [] });
    const body = buildExceptionBody(e, { ...initialForm(e), reason: "x" }, NOW);
    expect(body.scope).toBe("all");
    expect(body.accepted_advisory_ids).toBeUndefined();
  });
  it("starts on the whole package when the entry has no version", () => {
    const e = entry({ version: "" });
    expect(initialForm(e).appliesTo).toBe("package");
    expect(
      buildExceptionBody(e, { ...initialForm(e), reason: "x" }, NOW).version,
    ).toBeUndefined();
  });
});

describe("validateException", () => {
  it("requires a reason of at most 1000 characters", () => {
    const e = entry();
    expect(validateException(e, initialForm(e)).reason).toBe("reason-required");
    expect(
      validateException(e, { ...initialForm(e), reason: "a".repeat(1001) })
        .reason,
    ).toBe("reason-too-long");
    expect(validateException(e, { ...initialForm(e), reason: "ok" })).toEqual(
      {},
    );
  });
  it("refuses an empty advisory list while it is limited", () => {
    const e = entry();
    expect(
      validateException(e, { ...initialForm(e), reason: "ok", advisoryIDs: [] })
        .advisories,
    ).toBe("no-advisories");
  });
});

describe("matchOverride", () => {
  const o = (over: Partial<GovernanceException>): GovernanceException => ({
    ecosystem: "npm",
    hosted: false,
    name: "left-pad",
    decision: "allow",
    scope: "all",
    accepted_advisory_ids: [],
    set_at: "2026-10-01T00:00:00Z",
    ...over,
  });
  it("prefers the exact version over the whole-package row", () => {
    const pkg = o({});
    const ver = o({ version: "1.0.0" });
    expect(matchOverride([pkg, ver], entry())).toBe(ver);
    expect(matchOverride([pkg], entry())).toBe(pkg);
  });
  it("ignores other versions, names, ecosystems and non-allow rows", () => {
    expect(matchOverride([o({ version: "2.0.0" })], entry())).toBeUndefined();
    expect(matchOverride([o({ name: "other" })], entry())).toBeUndefined();
    expect(matchOverride([o({ ecosystem: "pypi" })], entry())).toBeUndefined();
    expect(matchOverride([o({ hosted: true })], entry())).toBeUndefined();
    const block = {
      ...o({}),
      decision: "block",
    } as unknown as GovernanceException;
    expect(matchOverride([block], entry())).toBeUndefined();
  });
  it("builds the block body, omitting an empty version", () => {
    expect(buildBlockBody(entry(), "  bad  ")).toEqual({
      ecosystem: "npm",
      name: "left-pad",
      version: "1.0.0",
      decision: "block",
      reason: "bad",
    });
    expect(buildBlockBody(entry({ version: "" }), "x")).not.toHaveProperty(
      "version",
    );
  });
  it("names a hosted entry's package with hosted, in the block body and when matching", () => {
    const hosted = entry({ hosted: true });
    expect(buildBlockBody(hosted, "bad")).toMatchObject({
      ecosystem: "npm",
      hosted: true,
    });
    expect(buildBlockBody(entry(), "bad")).not.toHaveProperty("hosted");
    const mirrors = o({});
    const mine = o({ hosted: true });
    expect(matchOverride([mirrors, mine], hosted)).toBe(mine);
    expect(matchOverride([mirrors], hosted)).toBeUndefined();
  });
  it("checks the block reason", () => {
    expect(blockReasonProblem("  ")).toBe("reason-required");
    expect(blockReasonProblem("x".repeat(1001))).toBe("reason-too-long");
    expect(blockReasonProblem("ok")).toBeUndefined();
  });
  it("matches only a whole-package row for an entry with no version", () => {
    expect(
      matchOverride([o({ version: "1.0.0" })], entry({ version: "" })),
    ).toBeUndefined();
    expect(matchOverride([o({})], entry({ version: "" }))).toBeDefined();
  });
});
