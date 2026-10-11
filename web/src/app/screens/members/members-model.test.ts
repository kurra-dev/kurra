import { describe, expect, it } from "vitest";

import type { TenantUser } from "../../lib/types-members";
import {
  BASELINE_ROLE,
  effectiveSort,
  isSoleAdmin,
  membersQuery,
  normalizeLogin,
  roleOptions,
  rolesPresent,
  validateEmail,
  validateLogin,
  withCurrentRole,
} from "./members-model";
import { validateMembersSearch } from "./members-state";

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

describe("the list query", () => {
  it("sends search, roles, the server's activity words and the sort", () => {
    expect(
      membersQuery({
        q: " bob ",
        role: "admin,publisher",
        activity: "never,stale",
        sort: "active",
      }),
    ).toEqual({
      q: "bob",
      roles: ["admin", "publisher"],
      activity: ["never", "inactive"],
      sort: "last_active_at",
      dir: "desc",
    });
  });
  it("sorts by member ascending, and by activity or added newest first, by default", () => {
    expect(effectiveSort({})).toEqual({ key: "member", direction: "asc" });
    expect(effectiveSort({ sort: "active" })).toEqual({
      key: "active",
      direction: "desc",
    });
    expect(effectiveSort({ sort: "role", dir: "desc" })).toEqual({
      key: "role",
      direction: "desc",
    });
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
