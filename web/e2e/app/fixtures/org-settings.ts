// Fixtures for Organization > Settings: the organization record (GET and PUT /organizations/o1), its settings map (GET,
// PUT and PATCH .../settings, applied to the world as the server would: PATCH merges and null removes a key) and the
// plan. Layered on the shell fixture.
import type { Page } from "@playwright/test";

import { me, mockApi as mockShell, viewerMe } from "./shell";

const at = "2026-03-14T10:00:00Z";

/** An organization owner: every key the page uses, including the two write keys the shell's admin lacks. */
export const ownerMe = {
  ...me,
  permissions: [...me.permissions, "organizations:write", "org_settings:write"],
};

/** The viewer organization role: reads the record and the settings, writes nothing. */
export const viewerRoleMe = {
  ...me,
  org_role: "viewer" as const,
  permissions: [
    "artifacts:read",
    "registries:read",
    "organizations:read",
    "org_tenants:read",
    "org_settings:read",
    "entitlements:read",
  ],
};

/** A tenant admin with no organization role. */
export const tenantAdminMe = {
  ...viewerMe,
  role: "admin",
  permissions: [...viewerMe.permissions, "users:read", "users:write"],
};

export interface OrgSettingsWorld {
  name: string;
  settings: Record<string, unknown>;
  workloadIdentity: boolean;
  edition: "oss" | "enterprise" | "saas" | undefined;
  /** What the page sent. */
  puts: { name: string }[];
  patches: Record<string, unknown>[];
  /** The next rename fails with this 422 on the name field. */
  renameError: string | null;
}

export function newWorld(
  over: Partial<OrgSettingsWorld> = {},
): OrgSettingsWorld {
  return {
    name: "Acme Corp",
    settings: { disabled_ecosystems: ["npm"] },
    workloadIdentity: true,
    edition: "enterprise",
    puts: [],
    patches: [],
    renameError: null,
    ...over,
  };
}

export async function mockOrgSettings(
  page: Page,
  world: OrgSettingsWorld,
  options: { me?: unknown } = {},
) {
  await mockShell(page, {
    me: options.me ?? ownerMe,
    entitlements: {
      max_tenants: 5,
      max_upstreams: 10,
      workload_identity: world.workloadIdentity,
      ...(world.edition ? { edition: world.edition } : {}),
    },
  });
  await page.route(
    (url) => url.pathname === "/api/v1/organizations/o1",
    (route) => {
      const req = route.request();
      if (req.method() === "PUT") {
        const body = req.postDataJSON() as { name: string };
        world.puts.push(body);
        if (world.renameError)
          return route.fulfill({
            status: 422,
            json: {
              error: {
                code: "validation_error",
                message: "invalid",
                details: [{ field: "name", message: world.renameError }],
              },
            },
          });
        world.name = body.name.trim();
      }
      return route.fulfill({
        json: {
          id: "o1",
          name: world.name,
          max_tenants: 5,
          max_members: 0,
          created_at: at,
        },
      });
    },
  );
  await page.route(
    (url) => url.pathname === "/api/v1/organizations/o1/settings",
    (route) => {
      const req = route.request();
      if (req.method() === "PATCH") {
        const patch = (
          req.postDataJSON() as { settings: Record<string, unknown> }
        ).settings;
        world.patches.push(patch);
        const merged = { ...world.settings };
        for (const [key, value] of Object.entries(patch))
          if (value === null) delete merged[key];
          else merged[key] = value;
        world.settings = merged;
        return route.fulfill({ json: merged });
      }
      if (req.method() === "PUT") {
        world.settings = (
          req.postDataJSON() as { settings: Record<string, unknown> }
        ).settings;
        return route.fulfill({ status: 204 });
      }
      return route.fulfill({ json: world.settings });
    },
  );
}
