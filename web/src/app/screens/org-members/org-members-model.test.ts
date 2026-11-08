import { describe, expect, it } from "vitest";

import type { OrgMember } from "../../lib/types-activity";
import type { OrgMembership } from "../../lib/types-org-members";
import {
  filterMembers,
  grantCandidates,
  isLastOwner,
  joinMemberships,
  ownerCount,
  peopleById,
} from "./org-members-model";
import { validateOrgMembersSearch } from "./org-members-state";

const AT = "2026-09-01T10:00:00Z";
const person = (
  email: string,
  userId: string,
  tenants: string[] = ["platform-team"],
): OrgMember => ({
  email,
  tenants: tenants.map((name, i) => ({
    tenant_id: `t${i + 1}`,
    tenant_name: name,
    user_id: userId,
    role: "admin",
  })),
});
const membership = (
  user_id: string,
  role: OrgMembership["role"],
): OrgMembership => ({ user_id, role, organization_id: "o1", created_at: AT });

const PEOPLE = [
  person("ada@acme.test", "u1", ["platform-team", "data-eng"]),
  person("bob@acme.test", "u2"),
  person("cy@acme.test", "u3"),
  // No account in any tenant: no user id to grant to.
  { email: "dee@acme.test", tenants: [] },
];

describe("peopleById", () => {
  it("maps each user id to the person's email and tenant names", () => {
    const byId = peopleById(PEOPLE);
    expect(byId.get("u1")).toEqual({
      email: "ada@acme.test",
      tenants: ["platform-team", "data-eng"],
    });
    expect(byId.size).toBe(3);
  });
});

describe("filterMembers", () => {
  const rows = joinMemberships(
    [membership("u1", "owner"), membership("u2", "auditor")],
    PEOPLE,
  );
  const roleName = (r: string) => r[0]!.toUpperCase() + r.slice(1);
  const emails = (q: string | undefined) =>
    filterMembers(rows, q, roleName).map((r) => r.email);

  it("matches the email, the role as shown and a tenant, ignoring case", () => {
    expect(emails("BOB@")).toEqual(["bob@acme.test"]);
    expect(emails("Audit")).toEqual(["bob@acme.test"]);
    expect(emails("data-eng")).toEqual(["ada@acme.test"]);
    expect(emails("  ")).toEqual(["ada@acme.test", "bob@acme.test"]);
    expect(emails(undefined)).toHaveLength(2);
  });
});

describe("joinMemberships", () => {
  it("names each membership, owners first then auditors and viewers, by email", () => {
    const rows = joinMemberships(
      [
        membership("u3", "viewer"),
        membership("u2", "owner"),
        membership("u1", "owner"),
        membership("u9", "auditor"),
      ],
      PEOPLE,
    );
    expect(rows.map((r) => [r.email ?? r.id, r.role])).toEqual([
      ["ada@acme.test", "owner"],
      ["bob@acme.test", "owner"],
      ["u9", "auditor"],
      ["cy@acme.test", "viewer"],
    ]);
    expect(rows[0]?.tenants).toEqual(["platform-team", "data-eng"]);
    expect(rows[2]).not.toHaveProperty("email");
  });

  it("falls back to user ids when the people list is not available", () => {
    expect(
      joinMemberships([membership("u1", "owner")], []).map((r) => r.id),
    ).toEqual(["u1"]);
  });
});

describe("grantCandidates", () => {
  it("lists people with an account and no organization role, by email", () => {
    expect(
      grantCandidates(PEOPLE, [membership("u1", "owner")]).map((c) => c.email),
    ).toEqual(["bob@acme.test", "cy@acme.test"]);
  });
});

describe("last owner", () => {
  it("is the only owner, never an auditor or one of several owners", () => {
    const one = [membership("u1", "owner"), membership("u2", "auditor")];
    expect(ownerCount(one)).toBe(1);
    expect(isLastOwner({ role: "owner" }, one)).toBe(true);
    expect(isLastOwner({ role: "auditor" }, one)).toBe(false);
    const two = [...one, membership("u3", "owner")];
    expect(isLastOwner({ role: "owner" }, two)).toBe(false);
  });
});

describe("validateOrgMembersSearch", () => {
  it("keeps grant and edit, drops anything else", () => {
    expect(validateOrgMembersSearch({ grant: true, edit: "u2" })).toEqual({
      grant: true,
      edit: "u2",
    });
    expect(validateOrgMembersSearch({ grant: "1" })).toEqual({ grant: true });
    expect(validateOrgMembersSearch({ grant: "no", edit: "", x: 1 })).toEqual(
      {},
    );
  });
});
