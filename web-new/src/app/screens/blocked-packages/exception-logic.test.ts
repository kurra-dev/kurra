import { describe, expect, it } from "vitest";

import type { BlockedEntry } from "../../lib/types-blocked";
import type { GovernanceException } from "../../lib/types-shell";
import {
  buildExceptionBody,
  effectiveScope,
  exceptionSupported,
  expiresAt,
  initialForm,
  matchOverride,
  narrowScope,
  validateException,
} from "./exception-logic";

const entry = (over: Partial<BlockedEntry> = {}): BlockedEntry => ({
  id: "e1",
  ecosystem: "npm",
  name: "left-pad",
  version: "1.0.0",
  gate: "advisory",
  decision: "block",
  reasons: [],
  reference_ids: ["GHSA-aaaa", "GHSA-bbbb"],
  first_blocked_at: "2026-10-01T00:00:00Z",
  last_blocked_at: "2026-10-02T00:00:00Z",
  block_count: 1,
  status: "active",
  ...over,
});

const NOW = new Date("2026-10-08T00:00:00Z");

describe("exceptionSupported", () => {
  it("covers the four checks and not reputation or release age", () => {
    expect(
      ["advisory", "advisory_unavailable", "license", "governance"].every(
        exceptionSupported,
      ),
    ).toBe(true);
    expect(exceptionSupported("reputation")).toBe(false);
    expect(exceptionSupported("min_age")).toBe(false);
  });
});

describe("scope", () => {
  it("narrows advisory and license only", () => {
    expect(narrowScope("advisory")).toBe("advisory");
    expect(narrowScope("license")).toBe("license");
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
    name: "left-pad",
    decision: "allow",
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
    const block = {
      ...o({}),
      decision: "block",
    } as unknown as GovernanceException;
    expect(matchOverride([block], entry())).toBeUndefined();
  });
  it("matches only a whole-package row for an entry with no version", () => {
    expect(
      matchOverride([o({ version: "1.0.0" })], entry({ version: "" })),
    ).toBeUndefined();
    expect(matchOverride([o({})], entry({ version: "" }))).toBeDefined();
  });
});
