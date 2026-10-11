import { describe, expect, it } from "vitest";

import { reg } from "../registry-common/registries-stub";
import {
  applyFilters,
  mirrorLink,
  sortRows,
  usageByCredential,
  validateName,
  validateSecret,
  validateUsername,
} from "./credentials-model";
import { validateCredentialsSearch } from "./credentials-state";

const cred = (
  id: string,
  name: string,
  scheme: "basic" | "bearer" | "raw",
) => ({
  id,
  tenant_id: "t1",
  name,
  scheme,
  created_at: "2026-03-01T10:00:00Z",
  updated_at: "2026-03-01T10:00:00Z",
  secret_rotated_at: "2026-03-01T10:00:00Z",
  registries: [],
  used_by_count: 0,
});

describe("usageByCredential", () => {
  it("groups mirrors by credential, active first then by name, ignoring those without one", () => {
    const usage = usageByCredential([
      reg({ id: "a", display_name: "Zed", upstream_credential_id: "c1" }),
      reg({
        id: "b",
        display_name: "Old",
        upstream_credential_id: "c1",
        state: "removed",
      }),
      reg({ id: "c", display_name: "Alpha", upstream_credential_id: "c1" }),
      reg({ id: "d", display_name: "None" }),
    ]);
    expect(usage.get("c1")?.map((m) => m.id)).toEqual(["c", "a", "b"]);
    expect(usage.size).toBe(1);
  });
});

describe("filters and sort", () => {
  const rows = [cred("1", "b-key", "bearer"), cred("2", "a-login", "basic")];
  const usage = usageByCredential([
    reg({ id: "m", display_name: "Mirror", upstream_credential_id: "1" }),
  ]);

  it("filters by scheme, by use only when the usage is known, and by the mirror's name", () => {
    expect(
      applyFilters(rows, { scheme: "basic" }, usage).map((c) => c.id),
    ).toEqual(["2"]);
    expect(applyFilters(rows, { use: "used" }, usage).map((c) => c.id)).toEqual(
      ["1"],
    );
    expect(
      applyFilters(rows, { use: "unused" }, usage).map((c) => c.id),
    ).toEqual(["2"]);
    expect(applyFilters(rows, { use: "unused" }, undefined)).toHaveLength(2);
    expect(applyFilters(rows, { q: "mirror" }, usage).map((c) => c.id)).toEqual(
      ["1"],
    );
  });

  it("sorts by name by default and by usage", () => {
    expect(sortRows(rows, "name", "asc", usage).map((c) => c.id)).toEqual([
      "2",
      "1",
    ]);
    expect(sortRows(rows, "used", "desc", usage).map((c) => c.id)).toEqual([
      "1",
      "2",
    ]);
  });
});

describe("validation", () => {
  it("holds names, usernames and secrets to the server's rules and no others", () => {
    expect(validateName("  ")).toBe("required");
    expect(validateName("x".repeat(101))).toBe("too-long");
    expect(validateName("ok")).toBeNull();
    expect(validateUsername("basic", "")).toBe("required");
    expect(validateUsername("bearer", "")).toBeNull();
    expect(validateSecret("")).toBe("required");
    expect(validateSecret("x".repeat(8193))).toBe("too-long");
    // No format, strength or complexity rule (SEC-08).
    expect(validateSecret("a")).toBeNull();
  });
});

describe("links and search state", () => {
  it("links a removed mirror with its state so its drawer can open", () => {
    expect(mirrorLink("/m", reg({ id: "x" }))).toBe("/m?mirror=x");
    expect(mirrorLink("/m", reg({ id: "x", state: "purged" }))).toBe(
      "/m?mirror=x&state=purged",
    );
  });

  it("drops a malformed search value", () => {
    expect(
      validateCredentialsSearch({ sort: "nope", dir: "asc", q: "" }),
    ).toEqual({
      q: undefined,
      scheme: undefined,
      use: undefined,
      sort: undefined,
      dir: undefined,
      credential: undefined,
      edit: undefined,
      rotate: undefined,
      new: undefined,
    });
  });
});
