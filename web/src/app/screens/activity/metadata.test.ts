import { describe, expect, it } from "vitest";

import { genericText, metadataRows, type MetadataLabels } from "./metadata";

const labels: MetadataLabels = {
  decision: "Decision",
  ecosystem: "Ecosystem",
  package: "Package",
  appliesTo: "Applies to",
  version: "Version",
  reason: "Reason",
  scope: "Checks covered",
  acceptedAdvisories: "Accepted advisories",
  expires: "Expires",
  thisVersion: "This version",
  everyVersion: "Every version",
  anyAdvisory: "Any advisory",
  never: "Never",
  scopes: { all: "All automated checks", min_age: "Release age" },
};

describe("metadataRows", () => {
  it("is empty without metadata", () => {
    expect(metadataRows(undefined, labels)).toEqual([]);
    expect(metadataRows({}, labels)).toEqual([]);
  });

  it("labels the known keys, in a fixed order, in words", () => {
    const rows = metadataRows(
      {
        expires_at: "2027-01-06T00:00:00Z",
        scope: "min_age",
        applies_to: "every_version",
        package: "left-pad",
        ecosystem: "npm",
        decision: "allow",
        reason: "false positive",
        accepted_advisory_ids: ["GHSA-aaaa", "GHSA-bbbb"],
        version: "1.0.0",
      },
      labels,
    );
    expect(rows.map((r) => r.label)).toEqual([
      "Decision",
      "Ecosystem",
      "Package",
      "Applies to",
      "Version",
      "Reason",
      "Checks covered",
      "Accepted advisories",
      "Expires",
    ]);
    expect(rows.find((r) => r.key === "applies_to")).toMatchObject({
      text: "Every version",
    });
    expect(rows.find((r) => r.key === "scope")).toMatchObject({
      text: "Release age",
    });
    expect(rows.find((r) => r.key === "accepted_advisory_ids")).toEqual({
      key: "accepted_advisory_ids",
      label: "Accepted advisories",
      kind: "list",
      items: ["GHSA-aaaa", "GHSA-bbbb"],
    });
    expect(rows.find((r) => r.key === "expires_at")).toEqual({
      key: "expires_at",
      label: "Expires",
      kind: "time",
      iso: "2027-01-06T00:00:00Z",
    });
  });

  it("says This version, Any advisory and Never for those values", () => {
    const rows = metadataRows(
      {
        applies_to: "version",
        accepted_advisory_ids: "any",
        expires_at: "never",
        scope: "all",
      },
      labels,
    );
    expect(rows.map((r) => (r.kind === "text" ? r.text : r.kind))).toEqual([
      "This version",
      "All automated checks",
      "Any advisory",
      "Never",
    ]);
  });

  it("shows an unknown value of a known key as it is", () => {
    const rows = metadataRows(
      { scope: "future", applies_to: "somewhere", expires_at: "soon" },
      labels,
    );
    expect(rows.map((r) => (r.kind === "text" ? r.text : r.kind))).toEqual([
      "somewhere",
      "future",
      "soon",
    ]);
  });

  it("shows unknown keys generically after the known ones", () => {
    const rows = metadataRows(
      {
        extra: "x",
        count: 3,
        tags: ["a", "b"],
        nested: { a: 1 },
        decision: "allow",
        ci_actor: "octocat",
      },
      labels,
    );
    expect(rows.map((r) => [r.key, r.label])).toEqual([
      ["decision", "Decision"],
      ["extra", "extra"],
      ["count", "count"],
      ["tags", "tags"],
      ["nested", "nested"],
    ]);
    expect(rows.slice(1).map((r) => (r.kind === "text" ? r.text : ""))).toEqual(
      ["x", "3", "a, b", '{"a":1}'],
    );
  });
});

describe("genericText", () => {
  it("handles empty values", () => {
    expect(genericText(null)).toBe("");
    expect(genericText(undefined)).toBe("");
    expect(genericText(false)).toBe("false");
  });
});
