import { describe, expect, it } from "vitest";

import { expectMatchesSpec, specErrors, specJson } from "./contract";

const entry = {
  id: "abc",
  tenant_id: "t1",
  ecosystem: "npm",
  name: "left-pad",
  gate: "advisory",
  status: "active",
  reasons: [],
  reference_ids: [],
  first_blocked_at: "2026-10-01T00:00:00Z",
  last_blocked_at: "2026-10-01T00:00:00Z",
  block_count: 1,
  hidden_count: 0,
};
const BLOCKED = "internal_api.blockedArtifactResponse";

describe("specErrors", () => {
  it("accepts what the server sends", () => {
    expect(specErrors(BLOCKED, entry)).toEqual([]);
    expect(
      specErrors(BLOCKED, { ...entry, version: "1.0.0", references: [] }),
    ).toEqual([]);
  });

  it("names a required field that is missing", () => {
    const without: Partial<typeof entry> = { ...entry };
    delete without.hidden_count;
    expect(specErrors(BLOCKED, without)).toEqual([
      `${BLOCKED}.hidden_count: required by the spec, missing`,
    ]);
  });

  it("rejects a value outside an enum, such as a gate the server does not have", () => {
    const errors = specErrors(BLOCKED, { ...entry, gate: "mystery" });
    expect(errors).toHaveLength(1);
    expect(errors[0]).toContain(`${BLOCKED}.gate: "mystery" is not one of`);
  });

  it("rejects a wrong type and a null the spec does not allow", () => {
    const errors = specErrors(BLOCKED, {
      ...entry,
      block_count: "1",
      reasons: null,
    });
    expect(errors).toEqual(
      expect.arrayContaining([
        `${BLOCKED}.block_count: expected an integer`,
        `${BLOCKED}.reasons: null, but the spec does not allow null`,
      ]),
    );
    expect(errors).toHaveLength(2);
  });

  it("follows references into lists and nested objects", () => {
    const page = {
      data: [{ ...entry, gate: "mystery" }],
      meta: { has_more: false, limit: 50 },
    };
    expect(
      specErrors("internal_api.blockedArtifactListResponse", page),
    ).toEqual([expect.stringContaining(".data[0].gate")]);
  });

  it("allows null where the spec says the field is nullable", () => {
    expect(
      specErrors("Me", {
        user_id: "u1",
        role: "admin",
        permissions: [],
        tenant: { id: "t1", name: "n", slug: "s", max_upstreams: 1 },
        organization: { id: "o1", name: "Acme" },
        org_role: null,
        name: "Ada",
      }),
    ).toEqual([]);
  });

  it("throws on a definition the spec does not have", () => {
    expect(() => specErrors("NoSuchThing", {})).toThrow(/no definition/);
  });
});

describe("expectMatchesSpec and specJson", () => {
  it("throw, listing the differences, when a stub has drifted", () => {
    expect(() =>
      expectMatchesSpec(BLOCKED, { ...entry, gate: "mystery" }),
    ).toThrow(/differs from the spec/);
    expect(() => specJson(BLOCKED, { id: "x" })).toThrow(
      /required by the spec/,
    );
  });

  it("make a JSON response when it has not", async () => {
    const res = specJson(BLOCKED, entry, 201);
    expect(res.status).toBe(201);
    expect(await res.json()).toEqual(entry);
  });
});
