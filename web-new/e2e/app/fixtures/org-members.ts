// Fixtures for Organization > Organization members: the organization's people (GET .../members), its memberships and the
// grant and remove endpoints, applied to the world as the server would (409 for the last owner, 403 for an unlicensed
// role). Layered on the shell fixture.
import type { Page } from "@playwright/test";

import { me, mockApi as mockShell, viewerMe } from "./shell";

const at = "2026-09-01T10:00:00Z";

/** The shell's admin holds the owner organization role. */
export const ownerMe = me;

export const auditorMe = {
  ...me,
  org_role: "auditor" as const,
  permissions: [
    "artifacts:read",
    "registries:read",
    "organizations:read",
    "org_tenants:read",
    "org_settings:read",
    "entitlements:read",
    "org_memberships:read",
    "org_audit:read",
  ],
};

/** A tenant admin with no organization role. */
export const tenantAdminMe = {
  ...viewerMe,
  role: "admin",
  permissions: [
    ...viewerMe.permissions,
    "users:read",
    "users:write",
    "governance:read",
  ],
};

export type OrgRole = "owner" | "auditor" | "viewer";

export interface Membership {
  user_id: string;
  organization_id: string;
  role: OrgRole;
  created_at: string;
}

export interface OrgMembersWorld {
  people: { email: string; userId: string; tenants: string[] }[];
  memberships: Membership[];
  advancedRbac: boolean;
  posts: { user_id: string; role: OrgRole }[];
  deletes: string[];
}

export const membership = (user_id: string, role: OrgRole): Membership => ({
  user_id,
  role,
  organization_id: "o1",
  created_at: at,
});

export function newWorld(over: Partial<OrgMembersWorld> = {}): OrgMembersWorld {
  return {
    people: [
      { email: "ada@acme.test", userId: "u1", tenants: ["platform-team"] },
      {
        email: "bob@acme.test",
        userId: "u2",
        tenants: ["platform-team", "data-eng"],
      },
      { email: "cy@acme.test", userId: "u3", tenants: ["data-eng"] },
      { email: "dee@acme.test", userId: "u4", tenants: ["security"] },
    ],
    memberships: [membership("u1", "owner"), membership("u2", "auditor")],
    advancedRbac: true,
    posts: [],
    deletes: [],
    ...over,
  };
}

export async function mockOrgMembers(
  page: Page,
  world: OrgMembersWorld,
  options: { me?: unknown } = {},
) {
  await mockShell(page, {
    me: options.me ?? ownerMe,
    entitlements: {
      max_tenants: 5,
      max_upstreams: 10,
      advanced_rbac: world.advancedRbac,
      audit_export: true,
    },
  });
  const error = (
    status: number,
    code: string,
    message: string,
    field?: string,
  ) => ({
    status,
    json: {
      error: {
        code,
        message,
        ...(field ? { details: [{ field, message }] } : {}),
      },
    },
  });
  await page.route(
    (url) => url.pathname === "/api/v1/organizations/o1/members",
    (route) =>
      route.fulfill({
        json: {
          data: world.people.map((p) => ({
            email: p.email,
            tenants: p.tenants.map((name, i) => ({
              tenant_id: `t${i + 1}`,
              tenant_name: name,
              user_id: p.userId,
              role: "admin",
            })),
          })),
        },
      }),
  );
  await page.route(
    (url) =>
      /^\/api\/v1\/organizations\/o1\/memberships(\/[^/]+)?$/.test(
        url.pathname,
      ),
    async (route) => {
      const req = route.request();
      const path = new URL(req.url()).pathname;
      const owners = () => world.memberships.filter((m) => m.role === "owner");
      if (req.method() === "GET")
        return route.fulfill({ json: { data: world.memberships } });
      if (req.method() === "POST") {
        const body = req.postDataJSON() as { user_id: string; role: OrgRole };
        world.posts.push(body);
        if (body.role !== "owner" && !world.advancedRbac)
          return route.fulfill(
            error(
              403,
              "forbidden",
              "the auditor and viewer organization roles are not licensed",
              "role",
            ),
          );
        const existing = world.memberships.find(
          (m) => m.user_id === body.user_id,
        );
        if (
          existing?.role === "owner" &&
          body.role !== "owner" &&
          owners().length === 1
        )
          return route.fulfill(
            error(409, "conflict", "cannot demote the last owner", "user_id"),
          );
        const next = membership(body.user_id, body.role);
        world.memberships = [
          ...world.memberships.filter((m) => m.user_id !== body.user_id),
          next,
        ];
        return route.fulfill({ status: existing ? 200 : 201, json: next });
      }
      if (req.method() === "DELETE") {
        const userId = decodeURIComponent(path.split("/").pop() ?? "");
        world.deletes.push(userId);
        const existing = world.memberships.find((m) => m.user_id === userId);
        if (!existing)
          return route.fulfill(error(404, "not_found", "membership not found"));
        if (existing.role === "owner" && owners().length === 1)
          return route.fulfill(
            error(409, "conflict", "cannot remove the last owner", "user_id"),
          );
        world.memberships = world.memberships.filter(
          (m) => m.user_id !== userId,
        );
        return route.fulfill({ status: 204, body: "" });
      }
      return route.fulfill(error(405, "method_not_allowed", "no"));
    },
  );
}
