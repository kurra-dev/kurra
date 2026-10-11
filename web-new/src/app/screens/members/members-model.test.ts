import { describe, expect, it } from "vitest";

import type { TenantUser } from "../../lib/types-members";
import {
  activityBucket,
  applyFilters,
  BASELINE_ROLE,
  effectiveSort,
  isSoleAdmin,
  normalizeLogin,
  roleOptions,
  rolesPresent,
  sortMembers,
  validateEmail,
  validateLogin,
  withCurrentRole,
} from "./members-model";
import { validateMembersSearch } from "./members-state";

const NOW = Date.parse("2026-04-01T00:00:00Z");
const u = (
  id: string,
  email: string,
  role: string,
  last?: string,
): TenantUser => ({
  id,
  email,
  role,
  organization_id: "o1",
  created_at: "2026-01-01T00:00:00Z",
  ...(last ? { last_active_at: last } : {}),
});
const USERS = [
  u("1", "ada@x.test", "admin", "2026-03-30T00:00:00Z"),
  u("2", "bob@x.test", "publisher", "2025-12-01T00:00:00Z"),
  u("3", "cy@x.test", "reader"),
];

describe("activity", () => {
  it("buckets by the last 30 days and never", () => {
    expect(activityBucket(USERS[0]!, NOW)).toBe("recent");
    expect(activityBucket(USERS[1]!, NOW)).toBe("stale");
    expect(activityBucket(USERS[2]!, NOW)).toBe("never");
    expect(activityBucket({ last_active_at: "garbage" }, NOW)).toBe("never");
  });
});

describe("filters and sort", () => {
  it("combines search, role and activity", () => {
    expect(applyFilters(USERS, { q: "BOB" }, NOW).map((x) => x.id)).toEqual([
      "2",
    ]);
    expect(
      applyFilters(USERS, { role: "admin,publisher" }, NOW).map((x) => x.id),
    ).toEqual(["1", "2"]);
    expect(
      applyFilters(USERS, { activity: "never,stale" }, NOW).map((x) => x.id),
    ).toEqual(["2", "3"]);
    expect(applyFilters(USERS, { q: "reader" }, NOW)).toHaveLength(1);
  });
  it("sorts by email, role, last active and added, newest activity first by default", () => {
    expect(sortMembers(USERS, "member", "desc").map((x) => x.id)).toEqual([
      "3",
      "2",
      "1",
    ]);
    expect(sortMembers(USERS, "role", "asc").map((x) => x.id)).toEqual([
      "1",
      "2",
      "3",
    ]);
    expect(effectiveSort({ sort: "active" })).toEqual({
      key: "active",
      direction: "desc",
    });
    expect(sortMembers(USERS, "active", "desc").map((x) => x.id)).toEqual([
      "1",
      "2",
      "3",
    ]);
  });
});

describe("roles", () => {
  it("offers the system roles in product order, then the custom ones", () => {
    const names = roleOptions([
      {
        id: "c",
        name: "Zed",
        is_system: false,
        permissions: [],
        created_at: "",
        updated_at: "",
      },
    ]).map((o) => o.name);
    expect(names).toEqual([
      "admin",
      "security_manager",
      "publisher",
      "reader",
      "auditor",
      "Zed",
    ]);
    expect(roleOptions(undefined)).toHaveLength(5);
  });
  it("keeps a role the list does not know so the picker can show it", () => {
    expect(
      withCurrentRole(roleOptions(undefined), "Mystery").at(-1)?.name,
    ).toBe("Mystery");
    expect(withCurrentRole(roleOptions(undefined), "admin")).toHaveLength(5);
  });
  it("lists the roles present on the members", () => {
    expect(rolesPresent(USERS).map((r) => r.name)).toEqual([
      "admin",
      "publisher",
      "reader",
    ]);
  });
  it("gives a member added by email the reader role, the least privilege", () => {
    expect(BASELINE_ROLE).toBe("reader");
    expect(roleOptions(undefined).map((o) => o.name)).toContain(BASELINE_ROLE);
  });
  it("knows the only admin only once every page was read", () => {
    expect(isSoleAdmin(USERS, USERS[0]!, true)).toBe(true);
    expect(isSoleAdmin(USERS, USERS[0]!, false)).toBe(false);
    expect(isSoleAdmin(USERS, USERS[1]!, true)).toBe(false);
    expect(
      isSoleAdmin([...USERS, u("4", "d@x.test", "admin")], USERS[0]!, true),
    ).toBe(false);
  });
});

describe("input checks", () => {
  it("validates GitHub logins by GitHub's rule", () => {
    expect(validateLogin("")).toBe("required");
    expect(validateLogin("@octocat")).toBeNull();
    expect(validateLogin("octo-cat")).toBeNull();
    expect(validateLogin("-octo")).toBe("invalid");
    expect(validateLogin("octo--cat")).toBe("invalid");
    expect(validateLogin("a".repeat(40))).toBe("too-long");
    expect(normalizeLogin("  @octocat ")).toBe("octocat");
  });
  it("validates emails loosely", () => {
    expect(validateEmail("")).toBe("required");
    expect(validateEmail("nope")).toBe("invalid");
    expect(validateEmail("a@b.co")).toBeNull();
    expect(validateEmail(`${"a".repeat(250)}@b.co`)).toBe("too-long");
  });
});

describe("search state", () => {
  it("drops stale values and accepts the add tabs", () => {
    expect(
      validateMembersSearch({ sort: "nope", dir: "asc", new: "add" }),
    ).toMatchObject({ sort: undefined, dir: undefined, new: "github" });
    expect(
      validateMembersSearch({ new: "email", sort: "role", dir: "desc" }),
    ).toMatchObject({ new: "email", sort: "role", dir: "desc" });
    expect(validateMembersSearch({ new: "other" }).new).toBeUndefined();
  });
});
