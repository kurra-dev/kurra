// Fixtures for Organization > Settings > Single sign-on: the connections (GET and POST .../sso-connections, PATCH and
// DELETE one), their mapping rules and the access preview, applied to the world as the server would. Layered on the
// organization settings fixture, with the plan's `sso` flag and the people's SSO permissions added.
import type { Page } from "@playwright/test";

import { mockOrgSettings, newWorld as newSettingsWorld } from "./org-settings";
import type { OrgSettingsWorld } from "./org-settings";
import { me } from "./shell";

const at = "2026-03-14T10:00:00Z";
const BASE = "/api/v1/organizations/o1/sso-connections";

const SSO_READ = "sso_connections:read";
const SSO_WRITE = "sso_connections:write";

/** An organization owner: reads and writes organization settings and single sign-on. */
export const ssoOwnerMe = {
  ...me,
  permissions: [
    ...me.permissions,
    "organizations:write",
    "org_settings:write",
    "org_tenants:read",
    SSO_READ,
    SSO_WRITE,
  ],
};

/** The auditor organization role: reads single sign-on, writes nothing. */
export const ssoAuditorMe = {
  ...me,
  org_role: "auditor" as const,
  permissions: [
    "artifacts:read",
    "registries:read",
    "organizations:read",
    "org_tenants:read",
    "org_settings:read",
    "entitlements:read",
    SSO_READ,
  ],
};

export interface Connection {
  id: string;
  organization_id: string;
  protocol: "oidc" | "saml";
  name: string;
  enabled: boolean;
  status: "active" | "disabled";
  oidc_issuer?: string;
  oidc_client_id?: string;
  oidc_scopes?: string[];
  has_client_secret: boolean;
  saml_idp_sso_url?: string;
  saml_idp_entity_id?: string;
  saml_idp_cert_expires_at?: string;
  saml_sp_entity_id?: string;
  default_tenant_id?: string;
  default_role?: string;
  login_url: string;
  callback_url?: string;
  acs_url?: string;
  metadata_url?: string;
  created_at: string;
  updated_at: string;
}

export interface Rule {
  id: string;
  organization_id: string;
  connection_id: string;
  attribute: string;
  match: "exact";
  value: string;
  tenant_id: string;
  role: string;
  created_at: string;
}

export const okta: Connection = {
  id: "c1",
  organization_id: "o1",
  protocol: "oidc",
  name: "Okta",
  enabled: true,
  status: "active",
  oidc_issuer: "https://idp.example.com",
  oidc_client_id: "client",
  oidc_scopes: ["openid", "profile", "email", "groups"],
  has_client_secret: true,
  login_url: "https://kurra.example/sso/c1/login",
  callback_url: "https://kurra.example/sso/c1/oidc/callback",
  created_at: at,
  updated_at: at,
};

export const entra: Connection = {
  id: "c2",
  organization_id: "o1",
  protocol: "saml",
  name: "Entra",
  enabled: false,
  status: "disabled",
  has_client_secret: false,
  saml_idp_sso_url: "https://idp.example.com/sso",
  saml_idp_entity_id: "https://idp.example.com/meta",
  saml_idp_cert_expires_at: "2099-01-01T00:00:00Z",
  saml_sp_entity_id: "https://kurra.example/sso/c2/saml/metadata",
  login_url: "https://kurra.example/sso/c2/login",
  acs_url: "https://kurra.example/sso/c2/saml/acs",
  metadata_url: "https://kurra.example/sso/c2/saml/metadata",
  created_at: at,
  updated_at: at,
};

export const rule = (
  id: string,
  value: string,
  tenant: string,
  role: string,
): Rule => ({
  id,
  organization_id: "o1",
  connection_id: "c1",
  attribute: "groups",
  match: "exact",
  value,
  tenant_id: tenant,
  role,
  created_at: at,
});

export interface SsoWorld extends OrgSettingsWorld {
  sso: boolean;
  connections: Connection[];
  rules: Rule[];
  /** What the page sent. */
  created: unknown[];
  addedRules: unknown[];
  previews: unknown[];
  patched: unknown[];
}

export function newSsoWorld(over: Partial<SsoWorld> = {}): SsoWorld {
  return {
    ...newSettingsWorld(),
    sso: true,
    connections: [okta, entra],
    rules: [
      rule("r1", "engineering", "t1", "publisher"),
      rule("r2", "engineering", "t2", "reader"),
      rule("r3", "on-call", "t1", "admin"),
    ],
    created: [],
    addedRules: [],
    previews: [],
    patched: [],
    ...over,
  };
}

const SYSTEM_ROLES = [
  "admin",
  "security_manager",
  "publisher",
  "reader",
  "auditor",
];

export async function mockSso(
  page: Page,
  world: SsoWorld,
  options: { me?: unknown } = {},
) {
  await mockOrgSettings(page, world, { me: options.me ?? ssoOwnerMe });
  // The plan: the shell's flags with `sso` as the world says (the later route wins).
  await page.route(
    (url) => url.pathname === "/api/v1/organizations/o1/entitlements",
    (route) =>
      route.fulfill({
        json: {
          max_tenants: 5,
          max_upstreams: 10,
          workload_identity: true,
          sso: world.sso,
          ...(world.edition ? { edition: world.edition } : {}),
        },
      }),
  );
  await page.route(
    (url) => url.pathname === "/api/v1/organizations/o1/tenants",
    (route) =>
      route.fulfill({
        json: {
          data: [
            ["t1", "Platform"],
            ["t2", "Payments"],
            ["t3", "Data"],
          ].map(([id, name]) => ({
            id,
            name,
            organization_id: "o1",
            slug: id,
            max_upstreams: 0,
            created_at: at,
          })),
          meta: { has_more: false },
        },
      }),
  );
  await page.route(
    (url) => /^\/api\/v1\/tenants\/[^/]+\/roles$/.test(url.pathname),
    (route) =>
      route.fulfill({
        json: {
          data: SYSTEM_ROLES.map((name) => ({
            id: name,
            name,
            is_system: true,
            permissions: [],
            created_at: at,
            updated_at: at,
          })),
        },
      }),
  );
  await page.route(
    (url) => url.pathname.startsWith(BASE),
    async (route) => {
      const req = route.request();
      const path = new URL(req.url()).pathname.slice(BASE.length);
      const method = req.method();
      const body = req.postData() ? req.postDataJSON() : undefined;

      if (path === "") {
        if (method === "POST") {
          world.created.push(body);
          const made: Connection = {
            ...okta,
            id: "c9",
            name: body.name,
            protocol: body.protocol,
            login_url: "https://kurra.example/sso/c9/login",
            callback_url: "https://kurra.example/sso/c9/oidc/callback",
          };
          world.connections.push(made);
          return route.fulfill({ status: 201, json: made });
        }
        return route.fulfill({ json: { data: world.connections } });
      }
      if (path.endsWith("/mapping-rules")) {
        if (method === "POST") {
          world.addedRules.push(body);
          const made = (
            body.targets as { tenant_id: string; role: string }[]
          ).map((t: { tenant_id: string; role: string }, i: number) =>
            rule(`n${world.rules.length + i}`, body.value, t.tenant_id, t.role),
          );
          world.rules.push(...made);
          return route.fulfill({ status: 201, json: { data: made } });
        }
        return route.fulfill({ json: { data: world.rules } });
      }
      const removal = /\/mapping-rules\/([^/]+)$/.exec(path);
      if (removal && method === "DELETE") {
        world.rules = world.rules.filter((r) => r.id !== removal[1]);
        return route.fulfill({ status: 204 });
      }
      if (path.endsWith("/mapping-preview")) {
        world.previews.push(body);
        const groups: string[] = body.attributes?.groups ?? [];
        const matched = world.rules.filter((r) => groups.includes(r.value));
        return route.fulfill({
          json: {
            access: matched.length > 0,
            used_default: false,
            grants: matched.map((r) => ({
              tenant_id: r.tenant_id,
              role: r.role,
              rule_ids: [r.id],
              source: "rule",
            })),
            skipped: [],
            matched_rule_ids: matched.map((r) => r.id),
          },
        });
      }
      const one = /^\/([^/]+)$/.exec(path);
      if (one && method === "PATCH") {
        world.patched.push(body);
        const at2 = world.connections.findIndex((c) => c.id === one[1]);
        const current = world.connections[at2] as Connection;
        const next = {
          ...current,
          ...body,
          status: (body.enabled ?? current.enabled) ? "active" : "disabled",
        } as Connection;
        world.connections[at2] = next;
        return route.fulfill({ json: next });
      }
      if (one && method === "DELETE") {
        world.connections = world.connections.filter((c) => c.id !== one[1]);
        return route.fulfill({ status: 204 });
      }
      return route.fulfill({
        status: 404,
        json: { error: { code: "not_found", message: "no" } },
      });
    },
  );
}
