import { describe, expect, it } from "vitest";

import {
  appliedFilterCount,
  applyFilters,
  effectiveSort,
  grantableRoles,
  grantCandidates,
  NAME_MAX,
  quotaState,
  SLUG_MAX,
  sortRows,
  tenantRows,
  tenantStatus,
  validateName,
  validateSlug,
} from "./tenants-model";
import { validateTenantsSearch } from "./tenants-state";
import { orgTenant, person } from "./tenants-stub";

describe("validateName", () => {
  it("requires a name and bounds its length", () => {
    expect(validateName("")).toBe("required");
    expect(validateName("   ")).toBe("required");
    expect(validateName("QA")).toBeNull();
    expect(validateName("a".repeat(NAME_MAX))).toBeNull();
    expect(validateName("a".repeat(NAME_MAX + 1))).toBe("too-long");
  });
});

describe("validateSlug", () => {
  it("is optional and follows the server's slug rules", () => {
    expect(validateSlug("")).toBeNull();
    expect(validateSlug("  ")).toBeNull();
    expect(validateSlug("acme-qa")).toBeNull();
    expect(validateSlug("a")).toBeNull();
    expect(validateSlug("a".repeat(SLUG_MAX))).toBeNull();
    expect(validateSlug("a".repeat(SLUG_MAX + 1))).toBe("too-long");
    for (const bad of ["Acme", "-acme", "acme-", "ac me", "ac_me", "acmé"])
      expect(validateSlug(bad)).toBe("invalid");
  });
});

describe("quotaState", () => {
  it("uses the licensed limit when above zero, else the organization's", () => {
    expect(quotaState(2, 5, 3)).toEqual({ used: 2, max: 5, full: false });
    expect(quotaState(3, 0, 3)).toEqual({ used: 3, max: 3, full: true });
    expect(quotaState(3, undefined, 3)).toEqual({
      used: 3,
      max: 3,
      full: true,
    });
  });

  it("is null when neither is set (no limit)", () => {
    expect(quotaState(9, 0, 0)).toBeNull();
    expect(quotaState(9, undefined, undefined)).toBeNull();
  });
});

describe("grant candidates", () => {
  const people = [
    person("ada@acme.test", [
      ["t1", "platform-team"],
      ["t2", "data-eng"],
    ]),
    person("bob@acme.test", [["t2", "data-eng"]]),
    person("cy@acme.test", []),
  ];

  it("offers people without an account in the tenant, by email, with where they are", () => {
    expect(grantCandidates(people, "t2")).toEqual([
      { email: "cy@acme.test", tenants: [] },
    ]);
    expect(grantCandidates(people, "t1").map((c) => c.email)).toEqual([
      "bob@acme.test",
      "cy@acme.test",
    ]);
    expect(grantCandidates(people, "t1")[0]?.tenants).toEqual(["data-eng"]);
  });
});

describe("filter and sort", () => {
  const rows = tenantRows([
    orgTenant("t1", "platform-team", {
      slug: "platform",
      created_at: "2026-01-01T00:00:00Z",
      member_count: 5,
    }),
    orgTenant("t2", "Data-eng", {
      slug: "data",
      created_at: "2026-03-01T00:00:00Z",
      member_count: 9,
    }),
    orgTenant("t3", "security", {
      slug: "sec",
      created_at: "2026-02-01T00:00:00Z",
    }),
  ]);

  it("searches name and slug, ignoring case", () => {
    expect(applyFilters(rows, { q: "DATA" }).map((r) => r.id)).toEqual(["t2"]);
    expect(applyFilters(rows, { q: "sec" }).map((r) => r.id)).toEqual(["t3"]);
    expect(applyFilters(rows, { q: "  " })).toHaveLength(3);
    expect(appliedFilterCount({ q: " x " })).toBe(1);
    expect(appliedFilterCount({})).toBe(0);
  });

  it("sorts by name by default, case-insensitively, and by the other keys both ways", () => {
    const ids = (key: Parameters<typeof sortRows>[1], dir: "asc" | "desc") =>
      sortRows(rows, key, dir).map((r) => r.id);
    expect(ids("name", "asc")).toEqual(["t2", "t1", "t3"]);
    expect(ids("name", "desc")).toEqual(["t3", "t1", "t2"]);
    expect(ids("slug", "asc")).toEqual(["t2", "t1", "t3"]);
    expect(ids("created", "asc")).toEqual(["t1", "t3", "t2"]);
    expect(ids("created", "desc")).toEqual(["t2", "t3", "t1"]);
    expect(ids("members", "desc")).toEqual(["t2", "t1", "t3"]);
    expect(effectiveSort({})).toEqual({ key: "name", direction: "asc" });
  });
});

describe("validateTenantsSearch", () => {
  it("keeps known values and drops the rest", () => {
    expect(
      validateTenantsSearch({
        q: "x",
        sort: "members",
        dir: "desc",
        tenant: "t1",
        new: "add",
      }),
    ).toMatchObject({
      q: "x",
      sort: "members",
      dir: "desc",
      tenant: "t1",
      new: "add",
    });
    const bad = validateTenantsSearch({ sort: "bogus", dir: "desc", q: "" });
    expect(bad.sort).toBeUndefined();
    expect(bad.dir).toBeUndefined();
    expect(bad.q).toBeUndefined();
  });

  it("keeps the restore dialog and only the one value of the removed filter", () => {
    expect(
      validateTenantsSearch({ restore: "t9", removed: "show" }),
    ).toMatchObject({ restore: "t9", removed: "show" });
    expect(validateTenantsSearch({ removed: "1" }).removed).toBeUndefined();
  });
});

describe("removed tenants", () => {
  it("marks a row removed from deleted_at and keeps the server's counts", () => {
    const rows = tenantRows([
      orgTenant("t1", "a", {
        deleted_at: "2026-06-01T00:00:00Z",
        member_count: 7,
        registry_count: 3,
      }),
      orgTenant("t2", "b"),
    ]);
    expect(rows.map((r) => r.removed)).toEqual([true, false]);
    expect(rows[0]?.member_count).toBe(7);
    expect(rows[0]?.registry_count).toBe(3);
  });

  it("reads the status: active, removed, or purging once a purge has started", () => {
    const gone = "2026-06-01T00:00:00Z";
    const rows = tenantRows([
      orgTenant("t1", "a"),
      orgTenant("t2", "b", { deleted_at: gone }),
      orgTenant("t3", "c", { deleted_at: gone, purge_started_at: gone }),
    ]);
    expect(rows.map(tenantStatus)).toEqual(["active", "removed", "purging"]);
    expect(rows.map((r) => r.purging)).toEqual([false, false, true]);
  });

  it("keeps the purge dialog in the URL state", () => {
    expect(validateTenantsSearch({ purge: "t9" }).purge).toBe("t9");
    expect(validateTenantsSearch({}).purge).toBeUndefined();
  });

  it("counts the removed filter among the applied filters", () => {
    expect(appliedFilterCount({ removed: "show" })).toBe(1);
    expect(appliedFilterCount({ q: "x", removed: "show" })).toBe(2);
  });
});

describe("grantableRoles", () => {
  const role = (name: string, permissions: string[]) => ({
    id: name,
    name,
    is_system: true,
    permissions,
    created_at: "",
    updated_at: "",
  });
  const roles = [
    role("admin", ["a", "b", "c"]),
    role("reader", ["a"]),
    role("auditor", ["a", "b"]),
    { ...role("publisher", ["a", "z"]), is_system: false },
  ];

  it("offers the system roles whose permissions are all held, in the page's order", () => {
    expect(grantableRoles(roles, ["a", "b"], "custom")).toEqual([
      "reader",
      "auditor",
    ]);
    expect(grantableRoles(roles, ["a", "b", "c"], "admin")).toEqual([
      "admin",
      "reader",
      "auditor",
    ]);
    expect(grantableRoles(roles, [], "custom")).toEqual([]);
  });

  it("without the roles list the system admin may pick any role and others none", () => {
    expect(grantableRoles(undefined, [], "admin")).toHaveLength(5);
    expect(grantableRoles(undefined, ["a"], "reader")).toEqual([]);
  });
});
