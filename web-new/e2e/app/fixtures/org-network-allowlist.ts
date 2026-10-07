// Fixtures for Organization > Settings > Network allowlist: the allowlist endpoints (GET, POST and DELETE
// .../organizations/o1/network-allowlist, applied to the world as the server would), and the plan with or without the
// feature, on any edition. Layered on the Organization settings fixture.
import type { Page } from "@playwright/test";

import { mockOrgSettings, newWorld as newOrgWorld } from "./org-settings";
import { mockApi as mockShell } from "./shell";
import { ownerMe, viewerRoleMe } from "./org-settings";

const at = "2026-03-14T10:00:00Z";

/** An organization owner: reads and changes the allowlist. */
export const allowlistOwnerMe = {
  ...ownerMe,
  permissions: [
    ...ownerMe.permissions,
    "network_allowlist:read",
    "network_allowlist:write",
  ],
};

/** The auditor organization role: reads the allowlist, changes nothing. */
export const allowlistAuditorMe = {
  ...viewerRoleMe,
  org_role: "auditor" as const,
  permissions: [...viewerRoleMe.permissions, "network_allowlist:read"],
};

export interface AllowlistEntry {
  id: string;
  organization_id: string;
  prefix: string;
  description: string;
  created_by: string;
  created_by_name: string;
  created_at: string;
}

export interface AllowlistWorld {
  entries: AllowlistEntry[];
  limit: number;
  edition: "oss" | "enterprise" | "saas";
  /** The plan includes the allowlist. */
  licensed: boolean;
  /** What the page posted. */
  posts: { prefix: string; description?: string }[];
  deletes: string[];
  /** Counts GET requests, to prove a locked or unavailable section asks for nothing. */
  lists: number;
  /** The next POST fails with this response. */
  postFailure: { status: number; code: string; details?: unknown[] } | null;
  deleteFailure: { status: number; code: string } | null;
}

export const entry = (over: Partial<AllowlistEntry> = {}): AllowlistEntry => ({
  id: "e1",
  organization_id: "o1",
  prefix: "10.20.0.0/16",
  description: "Internal Artifactory",
  created_by: "u9",
  created_by_name: "Ada Lovelace",
  created_at: at,
  ...over,
});

export function newAllowlistWorld(
  over: Partial<AllowlistWorld> = {},
): AllowlistWorld {
  return {
    entries: [
      entry(),
      entry({
        id: "e2",
        prefix: "registry.corp.example",
        description: "",
        created_by: "",
        created_by_name: "",
      }),
    ],
    limit: 100,
    edition: "enterprise",
    licensed: true,
    posts: [],
    deletes: [],
    lists: 0,
    postFailure: null,
    deleteFailure: null,
    ...over,
  };
}

export async function mockAllowlist(
  page: Page,
  world: AllowlistWorld,
  options: { me?: unknown } = {},
) {
  const me = options.me ?? allowlistOwnerMe;
  await mockOrgSettings(page, newOrgWorld(), { me });
  // Registered after the organization fixture's own, so this plan and edition answer.
  await mockShell(page, {
    me,
    entitlements: {
      max_tenants: 5,
      max_upstreams: 10,
      workload_identity: true,
      edition: world.edition,
      private_network_allowlist: world.licensed,
    },
  });
  await page.route(
    (url) =>
      url.pathname.startsWith("/api/v1/organizations/o1/network-allowlist"),
    (route) => {
      const req = route.request();
      const { pathname } = new URL(req.url());
      const one = /\/network-allowlist\/([^/]+)$/.exec(pathname);
      if (req.method() === "POST") {
        const body = req.postDataJSON() as {
          prefix: string;
          description?: string;
        };
        world.posts.push(body);
        if (world.postFailure) {
          const { status, code, details } = world.postFailure;
          return route.fulfill({
            status,
            json: { error: { code, message: "refused", details } },
          });
        }
        const created = entry({
          id: `e${world.entries.length + 10}`,
          prefix: body.prefix,
          description: body.description ?? "",
          created_by: "u1",
          created_by_name: "Ada Lovelace",
        });
        world.entries = [...world.entries, created];
        return route.fulfill({ status: 201, json: created });
      }
      if (req.method() === "DELETE" && one) {
        world.deletes.push(one[1] ?? "");
        if (world.deleteFailure)
          return route.fulfill({
            status: world.deleteFailure.status,
            json: {
              error: { code: world.deleteFailure.code, message: "refused" },
            },
          });
        world.entries = world.entries.filter((e) => e.id !== one[1]);
        return route.fulfill({ status: 204 });
      }
      world.lists += 1;
      return route.fulfill({
        json: {
          data: world.entries,
          meta: { total: world.entries.length, limit: world.limit },
        },
      });
    },
  );
}
