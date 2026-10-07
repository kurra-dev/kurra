// Fixtures for Organization > Settings > Workload identity: the providers, the trust policies (list with filters and
// paging, create, patch, delete, dry run) and what the form reads (service principals, permissions, roles, registries).
// Layered on the Organization settings fixture; its routes are registered last, so they win.
import type { Page } from "@playwright/test";

import { me } from "./shell";
import {
  mockOrgSettings,
  newWorld,
  type OrgSettingsWorld,
} from "./org-settings";

const at = "2026-09-01T10:00:00Z";
const ORG = "/api/v1/organizations/o1/workload-identity";
const POLICIES = `${ORG}/trust-policies`;

/** An owner of the organization who can also manage the tenant's service principals. */
export const wiOwnerMe = {
  ...me,
  permissions: [
    ...me.permissions,
    "organizations:write",
    "org_settings:write",
    "workload_identity:read",
    "workload_identity:write",
    "service_principals:read",
    "service_principals:write",
    "roles:read",
    "npm:pull",
    "npm:publish",
    "oci:pull",
  ],
};

/** The auditor organization role: reads trust policies, writes nothing. */
export const wiAuditorMe = {
  ...me,
  org_role: "auditor" as const,
  permissions: [
    "artifacts:read",
    "registries:read",
    "organizations:read",
    "org_tenants:read",
    "org_settings:read",
    "entitlements:read",
    "workload_identity:read",
  ],
};

export const providers = [
  {
    id: "github_actions",
    display_name: "GitHub Actions",
    issuer: "https://token.actions.githubusercontent.com",
    issuer_is_pattern: false,
    audience: "https://kurra.example",
    repository: {
      label: "Repository",
      claim: "repository",
      example: "my-org/my-repo",
    },
    ref: { label: "Ref", claim: "ref", example: "refs/heads/main" },
    environment: {
      label: "Environment",
      claim: "environment",
      example: "production",
    },
    immutable_ids: true,
    example_subject: "repo:my-org/my-repo:ref:refs/heads/main",
  },
  {
    id: "gitlab_ci",
    display_name: "GitLab CI",
    issuer: "https://gitlab.com",
    issuer_is_pattern: false,
    audience: "https://kurra.example",
    repository: {
      label: "Project path",
      claim: "project_path",
      example: "my-group/my-project",
    },
    ref: { label: "Ref", claim: "ref", example: "main" },
    environment: {
      label: "Environment",
      claim: "environment",
      example: "production",
    },
    immutable_ids: false,
    example_subject:
      "project_path:my-group/my-project:ref_type:branch:ref:main",
  },
];

export interface Policy {
  id: string;
  organization_id: string;
  provider: string;
  repository: string;
  ref: string;
  environment: string;
  tenant_id: string;
  tenant_name: string;
  service_principal_id: string;
  service_principal_name: string;
  service_principal_deleted: boolean;
  permissions: string[];
  registry_scope: "all" | "selected";
  registry_ids: string[];
  created_by: string;
  created_by_email: string;
  created_at: string;
  repository_id: string;
  repository_owner_id: string;
}

export const policy = (
  id: string,
  repository: string,
  over: Partial<Policy> = {},
): Policy => ({
  id,
  organization_id: "o1",
  provider: "github_actions",
  repository,
  ref: "refs/heads/main",
  environment: "",
  tenant_id: "t1",
  tenant_name: "platform-team",
  service_principal_id: "sp1",
  service_principal_name: "release",
  service_principal_deleted: false,
  permissions: ["npm:pull", "npm:publish"],
  registry_scope: "all",
  registry_ids: [],
  created_by: "u1",
  created_by_email: "ada@acme.test",
  created_at: at,
  repository_id: "",
  repository_owner_id: "",
  ...over,
});

export interface WiWorld {
  policies: Policy[];
  providers: typeof providers;
  /** The list answers this status instead of the policies. */
  listStatus: number | null;
  listMessage: string;
  created: Record<string, unknown>[];
  patched: Record<string, unknown>[];
  deleted: string[];
  tested: Record<string, unknown>[];
}

export function newWiWorld(over: Partial<WiWorld> = {}): WiWorld {
  return {
    policies: [
      policy("11111111-aaaa-4aaa-8aaa-111111111111", "my-org/api", {
        environment: "production",
      }),
      policy("22222222-bbbb-4bbb-8bbb-222222222222", "my-org/*", {
        ref: "",
        permissions: ["npm:pull"],
        registry_scope: "selected",
        registry_ids: ["reg-npm"],
        created_by_email: "",
      }),
    ],
    providers,
    listStatus: null,
    listMessage: "insufficient permission",
    created: [],
    patched: [],
    deleted: [],
    tested: [],
    ...over,
  };
}

const catalog = (
  [
    ["artifacts:read", "read", "tenant"],
    ["npm:pull", "pull", "registry"],
    ["npm:publish", "publish", "registry"],
    ["oci:pull", "pull", "registry"],
  ] as const
).map(([key, verb_class, scope]) => ({
  key,
  description: `About ${key}.`,
  verb_class,
  scope,
  registry_scoped: scope === "registry",
}));

const roles = [
  {
    id: "r-publisher",
    name: "publisher",
    is_system: true,
    permissions: ["artifacts:read", "npm:pull", "npm:publish", "oci:pull"],
    created_at: at,
    updated_at: at,
  },
  {
    id: "r-reader",
    name: "reader",
    is_system: true,
    permissions: ["artifacts:read", "npm:pull", "oci:pull"],
    created_at: at,
    updated_at: at,
  },
];

const principals = [
  ["sp1", "release", "publisher"],
  ["sp2", "pull-only", "reader"],
].map(([id, name, role]) => ({
  id,
  tenant_id: "t1",
  name,
  role,
  disabled: false,
  token_count: 0,
  created_at: at,
  updated_at: at,
}));

export async function mockWorkloadIdentity(
  page: Page,
  world: WiWorld,
  options: {
    me?: unknown;
    plan?: boolean;
    settings?: OrgSettingsWorld["settings"];
  } = {},
) {
  await mockOrgSettings(
    page,
    newWorld({
      workloadIdentity: options.plan ?? true,
      ...(options.settings ? { settings: options.settings } : {}),
    }),
    { me: options.me ?? wiOwnerMe },
  );
  await page.route(
    (url) => url.pathname === "/api/v1/permissions",
    (route) => route.fulfill({ json: { data: catalog } }),
  );
  await page.route(
    (url) => url.pathname === "/api/v1/tenants/t1/roles",
    (route) => route.fulfill({ json: { data: roles } }),
  );
  await page.route(
    (url) => url.pathname === "/api/v1/tenants/t1/service-principals",
    (route) =>
      route.fulfill({ json: { data: principals, meta: { has_more: false } } }),
  );
  await page.route(
    (url) => url.pathname === "/api/v1/tenants/t1/registries",
    (route) => {
      const mirror =
        new URL(route.request().url()).searchParams.get("kind") === "mirror";
      return route.fulfill({
        json: {
          data: mirror
            ? [
                {
                  id: "reg-npm",
                  display_name: "npm-public",
                  ecosystem: "npm",
                  kind: "mirror",
                  state: "active",
                },
                {
                  id: "reg-oci",
                  display_name: "oci-hub",
                  ecosystem: "oci",
                  kind: "mirror",
                  state: "active",
                },
              ]
            : [],
          meta: { has_more: false },
        },
      });
    },
  );
  await page.route(
    (url) => url.pathname === `${ORG}/providers`,
    (route) => route.fulfill({ json: { data: world.providers } }),
  );
  await page.route(
    (url) => url.pathname === `${POLICIES}/test`,
    (route) => {
      const body = route.request().postDataJSON() as Record<string, unknown>;
      world.tested.push(body);
      const id = String(body.policy_id);
      const target = world.policies.find((p) => p.id === id);
      const ok = target !== undefined && body.ref === (target.ref || body.ref);
      return route.fulfill({
        json: {
          matched: ok,
          winner: ok ? target : null,
          results: [
            {
              policy_id: id,
              matches: ok,
              selected: ok,
              failed_condition: ok ? "" : "ref",
              pattern: target?.ref ?? "",
              actual: String(body.ref),
            },
          ],
        },
      });
    },
  );
  await page.route(
    (url) => url.pathname === POLICIES,
    (route) => {
      const req = route.request();
      if (req.method() === "POST") {
        const body = req.postDataJSON() as Record<string, unknown>;
        world.created.push(body);
        const created = policy(
          "33333333-cccc-4ccc-8ccc-333333333333",
          String(body.repository),
          {
            provider: String(body.provider),
            ref: String(body.ref),
            environment: String(body.environment),
            service_principal_id: String(body.service_principal_id),
            service_principal_name:
              body.service_principal_id === "sp2" ? "pull-only" : "release",
            permissions: body.permissions as string[],
            registry_scope: body.registry_scope as "all" | "selected",
            registry_ids: (body.registry_ids as string[]) ?? [],
          },
        );
        world.policies = [created, ...world.policies];
        return route.fulfill({ status: 201, json: created });
      }
      if (world.listStatus !== null)
        return route.fulfill({
          status: world.listStatus,
          json: {
            error: { code: "forbidden", message: world.listMessage },
          },
        });
      const url = new URL(req.url());
      const q = (url.searchParams.get("q") ?? "").toLowerCase();
      const providersFilter = url.searchParams.get("provider")?.split(",");
      const matches = world.policies.filter(
        (p) =>
          (!q || p.repository.toLowerCase().includes(q)) &&
          (!providersFilter || providersFilter.includes(p.provider)),
      );
      return route.fulfill({
        json: {
          data: matches,
          meta: { has_more: false, total: matches.length },
        },
      });
    },
  );
  await page.route(
    (url) =>
      url.pathname.startsWith(`${POLICIES}/`) &&
      !url.pathname.endsWith("/test"),
    (route) => {
      const req = route.request();
      const id = new URL(req.url()).pathname.split("/").pop() ?? "";
      const found = world.policies.find((p) => p.id === id);
      if (!found)
        return route.fulfill({
          status: 404,
          json: {
            error: { code: "not_found", message: "trust policy not found" },
          },
        });
      if (req.method() === "DELETE") {
        world.deleted.push(id);
        world.policies = world.policies.filter((p) => p.id !== id);
        return route.fulfill({ status: 204 });
      }
      if (req.method() === "PATCH") {
        const body = req.postDataJSON() as Record<string, unknown>;
        world.patched.push(body);
        Object.assign(found, body);
      }
      return route.fulfill({ json: found });
    },
  );
}
