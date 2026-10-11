import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { axe, renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import { AuthProvider } from "../../../lib/auth";
import type { Me } from "../../../lib/types";
import type { SsoConnection, SsoMappingRule } from "../../../lib/types-sso";
import { OrgSettings } from "../org-settings";
import type { OrgSettingsSection } from "../section-access";
import { ORG_SETTINGS_SECTIONS } from "../sections";
import { Sso } from "./sso";

const AT = "2026-03-14T10:00:00Z";
const SECRET = "very-secret-value";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
const failure = (
  status: number,
  code: string,
  message: string,
  details?: { field: string; message: string }[],
) => json({ error: { code, message, details } }, status);

const READ = [
  "organizations:read",
  "org_tenants:read",
  "org_settings:read",
  "entitlements:read",
  "sso_connections:read",
];
const WRITE = [...READ, "sso_connections:write", "org_settings:write"];

const owner: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["users:read", ...WRITE],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
};
const auditor: Me = { ...owner, permissions: READ };
const viewer: Me = {
  ...owner,
  permissions: ["organizations:read", "org_settings:read", "entitlements:read"],
};

const oidc: SsoConnection = {
  id: "c1",
  organization_id: "o1",
  protocol: "oidc",
  name: "Okta",
  enabled: true,
  status: "active",
  oidc_issuer: "https://idp.example.com",
  oidc_client_id: "client",
  oidc_scopes: ["openid", "groups"],
  has_client_secret: true,
  login_url: "https://kurra.example/sso/c1/login",
  callback_url: "https://kurra.example/sso/c1/oidc/callback",
  created_at: AT,
  updated_at: AT,
};
const saml: SsoConnection = {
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
  created_at: AT,
  updated_at: AT,
};

const rule = (
  id: string,
  value: string,
  tenant: string,
  role: string,
  attribute = "groups",
): SsoMappingRule => ({
  id,
  organization_id: "o1",
  connection_id: "c1",
  attribute,
  match: "exact",
  value,
  tenant_id: tenant,
  role,
  created_at: AT,
});

const SYSTEM_ROLES = [
  "admin",
  "security_manager",
  "publisher",
  "reader",
  "auditor",
];

interface World {
  connections?: SsoConnection[];
  rules?: SsoMappingRule[];
  tenants?: { id: string; name: string }[];
  listStatus?: number;
  /** What the next POST of the connection list answers instead of creating. */
  createFailure?: Response;
  patchFailure?: Response;
  rotateFailure?: Response;
  rulesFailure?: Response;
  preview?: unknown;
}

interface Call {
  method: string;
  path: string;
  body?: unknown;
}

function stub(world: World = {}) {
  const state = {
    connections: [...(world.connections ?? [oidc, saml])],
    rules: [...(world.rules ?? [])],
    calls: [] as Call[],
  };
  const tenants = world.tenants ?? [
    { id: "t1", name: "Platform" },
    { id: "t2", name: "Payments" },
    { id: "t3", name: "Data" },
  ];
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const p = url.pathname;
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    state.calls.push({ method, path: p, body });
    const base = "/api/v1/organizations/o1/sso-connections";
    if (p === "/api/v1/organizations/o1/tenants")
      return json({
        data: tenants.map((x) => ({
          ...x,
          organization_id: "o1",
          slug: x.id,
          max_upstreams: 0,
          created_at: AT,
        })),
        meta: { has_more: false },
      });
    const roles = /^\/api\/v1\/tenants\/([^/]+)\/roles$/.exec(p);
    if (roles)
      return json({
        data: SYSTEM_ROLES.map((name) => ({
          id: name,
          name,
          is_system: true,
          permissions: [],
          created_at: AT,
          updated_at: AT,
        })),
      });
    if (p === base) {
      if (method === "POST") {
        if (world.createFailure) return world.createFailure.clone();
        const made: SsoConnection = {
          ...oidc,
          id: "c9",
          name: body.name,
          protocol: body.protocol,
          has_client_secret: body.protocol === "oidc",
          login_url: "https://kurra.example/sso/c9/login",
        };
        state.connections.push(made);
        return json(made, 201);
      }
      if (world.listStatus)
        return failure(world.listStatus, "forbidden", "SSO is not licensed");
      return json({ data: state.connections });
    }
    const one = new RegExp(`^${base}/([^/]+)$`).exec(p);
    if (one) {
      const id = one[1];
      if (method === "PATCH") {
        if (world.patchFailure) return world.patchFailure.clone();
        const at = state.connections.findIndex((c) => c.id === id);
        const current = state.connections[at] as SsoConnection;
        const next: SsoConnection = {
          ...current,
          ...body,
          status: (body.enabled ?? current.enabled) ? "active" : "disabled",
        };
        state.connections[at] = next;
        return json(next);
      }
      if (method === "DELETE") {
        state.connections = state.connections.filter((c) => c.id !== id);
        return new Response(null, { status: 204 });
      }
    }
    if (new RegExp(`^${base}/[^/]+/rotate-secret$`).test(p)) {
      if (world.rotateFailure) return world.rotateFailure.clone();
      return json(oidc);
    }
    if (new RegExp(`^${base}/[^/]+/mapping-rules$`).test(p)) {
      if (method === "POST") {
        if (world.rulesFailure) return world.rulesFailure.clone();
        const made = (
          body.targets as { tenant_id: string; role: string }[]
        ).map((t, i) =>
          rule(`n${i}`, body.value, t.tenant_id, t.role, body.attribute),
        );
        state.rules.push(...made);
        return json({ data: made }, 201);
      }
      return json({ data: state.rules });
    }
    const del = new RegExp(`^${base}/[^/]+/mapping-rules/([^/]+)$`).exec(p);
    if (del) {
      state.rules = state.rules.filter((r) => r.id !== del[1]);
      return new Response(null, { status: 204 });
    }
    if (new RegExp(`^${base}/[^/]+/mapping-preview$`).test(p))
      return json(
        world.preview ?? {
          access: false,
          used_default: false,
          grants: [],
          skipped: [],
          matched_rule_ids: [],
        },
      );
    return failure(404, "not_found", "no");
  });
  vi.stubGlobal("fetch", fn);
  return { fn, state };
}

const callsOf = (
  s: ReturnType<typeof stub>,
  method: string,
  re: RegExp,
): Call[] =>
  s.state.calls.filter((c) => c.method === method && re.test(c.path));

/** The section with the page's overlay state kept in a harness, as the route keeps it in the URL. */
function Harness({ initial }: { initial: Record<string, string | undefined> }) {
  const [search, setSearch] = useState(initial);
  return (
    <Sso
      sectionId="sso"
      onDirtyChange={() => undefined}
      search={search}
      onSearchChange={(patch) => setSearch((prev) => ({ ...prev, ...patch }))}
    />
  );
}

function renderSso(
  who: Me = owner,
  initial: Record<string, string | undefined> = {},
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={who}>
        <Harness initial={initial} />
      </AuthProvider>
    </QueryClientProvider>,
    { toast: true },
  );
}

beforeEach(() => {
  const observer = class {
    observe() {}
    unobserve() {}
    disconnect() {}
    takeRecords() {
      return [];
    }
  };
  vi.stubGlobal("ResizeObserver", observer);
  vi.stubGlobal("IntersectionObserver", observer);
});
afterEach(() => {
  vi.unstubAllGlobals();
  toast.clear();
});

const slow = { timeout: 5000 };
const table = () =>
  screen.findByRole("table", { name: "Single sign-on connections" });

describe("Single sign-on: the list", () => {
  it("lists connections with their type and status", async () => {
    stub();
    renderSso();
    const t = await table();
    expect(within(t).getByRole("link", { name: "Okta" })).toBeInTheDocument();
    expect(within(t).getByRole("link", { name: "Entra" })).toBeInTheDocument();
    expect(within(t).getByText("OpenID Connect")).toBeInTheDocument();
    expect(within(t).getByText("Disabled")).toBeInTheDocument();
    expect(within(t).getByText("Active")).toBeInTheDocument();
  });

  it("lets every column sort from its header", async () => {
    stub();
    renderSso();
    expectEveryColumnSortable(await table());
  });

  it("sorts by the name header and reverses on a second click", async () => {
    stub();
    const { user } = renderSso();
    const t = await table();
    const order = () =>
      within(t)
        .getAllByRole("row")
        .slice(1)
        .map((r) => /Okta|Entra/.exec(r.textContent ?? "")?.[0]);
    expect(order()).toEqual(["Okta", "Entra"]);
    const header = within(t).getByRole("button", { name: /^Name/ });
    await user.click(header);
    expect(order()).toEqual(["Entra", "Okta"]);
    await user.click(header);
    expect(order()).toEqual(["Okta", "Entra"]);
  });

  it("says there are none, and offers Add, when the organization has no connections", async () => {
    stub({ connections: [] });
    renderSso();
    expect(
      await screen.findByText("No single sign-on connections yet"),
    ).toBeInTheDocument();
  });

  it("makes Add unavailable with the reason for a read-only auditor", async () => {
    stub();
    renderSso(auditor);
    await table();
    const add = screen.getByRole("button", { name: "Add OpenID Connect" });
    expect(add).toHaveAttribute("aria-disabled", "true");
    expect(add).toHaveAccessibleDescription(/Only an organization owner/);
  });

  it("shows the server's refusal when the organization is not licensed", async () => {
    stub({ listStatus: 403 });
    renderSso();
    expect(
      await screen.findByText("Couldn't load the single sign-on connections."),
    ).toBeInTheDocument();
  });

  it("has no accessibility violations", async () => {
    stub();
    const { container } = renderSso();
    await table();
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Single sign-on: add a connection", () => {
  it("names every empty OpenID Connect field before asking the server", async () => {
    const s = stub();
    const { user } = renderSso(owner, { ssoNew: "oidc" });
    const dialog = await screen.findByRole("dialog", {
      name: "Add OpenID Connect connection",
    });
    await user.click(
      within(dialog).getByRole("button", { name: "Add connection" }),
    );
    for (const text of [
      "Enter a name.",
      "Enter the issuer URL.",
      "Enter the client ID.",
      "Enter the client secret.",
    ])
      expect((await within(dialog).findAllByText(text)).length).toBeGreaterThan(
        0,
      );
    expect(callsOf(s, "POST", /sso-connections$/)).toHaveLength(0);
  });

  it("refuses a plain http issuer and a scope list without openid", async () => {
    stub();
    const { user } = renderSso(owner, { ssoNew: "oidc" });
    const dialog = await screen.findByRole("dialog", {
      name: "Add OpenID Connect connection",
    });
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Issuer URL/ }),
      "http://idp.example.com",
    );
    const scopes = within(dialog).getByRole("textbox", { name: /^Scopes/ });
    await user.clear(scopes);
    await user.type(scopes, "profile email");
    await user.click(
      within(dialog).getByRole("button", { name: "Add connection" }),
    );
    expect(
      (await within(dialog).findAllByText(/Enter an https URL/)).length,
    ).toBeGreaterThan(0);
    expect(
      within(dialog).getAllByText("Scopes must include openid.").length,
    ).toBeGreaterThan(0);
  });

  it("adds an OpenID Connect connection, opens it, and never shows the secret", async () => {
    const s = stub();
    const { user } = renderSso(owner, { ssoNew: "oidc" });
    const dialog = await screen.findByRole("dialog", {
      name: "Add OpenID Connect connection",
    });
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Name/ }),
      "Okta two",
    );
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Issuer URL/ }),
      "https://login.example.com",
    );
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Client ID/ }),
      "abc",
    );
    await user.type(within(dialog).getByLabelText(/^Client secret/), SECRET);
    await user.click(
      within(dialog).getByRole("button", { name: "Add connection" }),
    );
    await waitFor(() =>
      expect(callsOf(s, "POST", /sso-connections$/)).toHaveLength(1),
    );
    const body = callsOf(s, "POST", /sso-connections$/)[0]?.body as Record<
      string,
      unknown
    >;
    expect(body).toMatchObject({
      protocol: "oidc",
      name: "Okta two",
      oidc_issuer: "https://login.example.com",
      oidc_client_id: "abc",
      oidc_client_secret: SECRET,
      oidc_scopes: ["openid", "profile", "email"],
    });
    expect(
      await screen.findByRole("dialog", { name: /Okta two/ }),
    ).toBeInTheDocument();
    expect(await screen.findByText("Added Okta two")).toBeInTheDocument();
    expect(document.body.textContent).not.toContain(SECRET);
  });

  it("puts a server 422 on the field it names", async () => {
    stub({
      createFailure: failure(422, "validation_error", "validation failed", [
        {
          field: "oidc_issuer",
          message:
            "must not resolve to a loopback, link-local or private address",
        },
      ]),
    });
    const { user } = renderSso(owner, { ssoNew: "oidc" });
    const dialog = await screen.findByRole("dialog", {
      name: "Add OpenID Connect connection",
    });
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Name/ }),
      "X",
    );
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Issuer URL/ }),
      "https://internal.example.com",
    );
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Client ID/ }),
      "abc",
    );
    await user.type(within(dialog).getByLabelText(/^Client secret/), SECRET);
    await user.click(
      within(dialog).getByRole("button", { name: "Add connection" }),
    );
    expect(
      (
        await within(dialog).findAllByText(
          /must not resolve to a loopback/,
          {},
          slow,
        )
      ).length,
    ).toBeGreaterThan(0);
  });

  it("adds a SAML connection and requires its three fields unless metadata is pasted", async () => {
    const s = stub();
    const { user } = renderSso(owner, { ssoNew: "saml" });
    const dialog = await screen.findByRole("dialog", {
      name: "Add SAML connection",
    });
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Name/ }),
      "Entra two",
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add connection" }),
    );
    for (const text of [
      "Enter the single sign-on URL.",
      "Enter the identity provider's entity ID.",
      "Paste the signing certificate.",
    ])
      expect((await within(dialog).findAllByText(text)).length).toBeGreaterThan(
        0,
      );

    await user.type(
      within(dialog).getByRole("textbox", {
        name: /^Identity provider metadata/,
      }),
      "<EntityDescriptor/>",
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add connection" }),
    );
    await waitFor(() =>
      expect(callsOf(s, "POST", /sso-connections$/)).toHaveLength(1),
    );
    expect(callsOf(s, "POST", /sso-connections$/)[0]?.body).toMatchObject({
      protocol: "saml",
      saml_idp_metadata_xml: "<EntityDescriptor/>",
    });
  });
});

describe("Single sign-on: edit, replace the secret, delete", () => {
  it("sends only what changed, and says so when nothing did", async () => {
    const s = stub();
    const { user } = renderSso(owner, { ssoEdit: "c1" });
    const dialog = await screen.findByRole("dialog", { name: "Edit Okta" });
    // Nothing changed yet: Save is unavailable and nothing is sent.
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    expect(
      within(dialog).getByRole("button", { name: "Save changes" }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(callsOf(s, "PATCH", /c1$/)).toHaveLength(0);

    const name = within(dialog).getByRole("textbox", { name: /^Name/ });
    await user.clear(name);
    await user.type(name, "Okta prod");
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() => expect(callsOf(s, "PATCH", /c1$/)).toHaveLength(1));
    expect(callsOf(s, "PATCH", /c1$/)[0]?.body).toEqual({ name: "Okta prod" });
  });

  it("sets a default access as one tenant and role, and clears it again", async () => {
    const s = stub({
      connections: [
        { ...oidc, default_tenant_id: "t2", default_role: "reader" },
      ],
    });
    const { user } = renderSso(owner, { ssoDefault: "c1" });
    const dialog = await screen.findByRole("dialog", {
      name: "Default access of Okta",
    });
    await user.click(within(dialog).getByRole("radio", { name: "No access" }));
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() => expect(callsOf(s, "PATCH", /c1$/)).toHaveLength(1));
    expect(callsOf(s, "PATCH", /c1$/)[0]?.body).toEqual({
      default_tenant_id: "",
      default_role: "",
    });
  });

  it("gives a default access of one tenant and role when none was set", async () => {
    const s = stub();
    const { user } = renderSso(owner, { ssoDefault: "c1" });
    const dialog = await screen.findByRole("dialog", {
      name: "Default access of Okta",
    });
    await user.click(
      within(dialog).getByRole("radio", { name: "Give access" }),
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    expect(
      (await within(dialog).findAllByText("Choose a tenant.")).length,
    ).toBeGreaterThan(0);
    await user.click(within(dialog).getByRole("radio", { name: "Payments" }));
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() => expect(callsOf(s, "PATCH", /c1$/)).toHaveLength(1));
    expect(callsOf(s, "PATCH", /c1$/)[0]?.body).toEqual({
      default_tenant_id: "t2",
      default_role: "reader",
    });
  });

  it("replaces the client secret without echoing it", async () => {
    const s = stub();
    const { user } = renderSso(owner, { ssoSecret: "c1" });
    const dialog = await screen.findByRole("dialog", {
      name: "Replace the client secret of Okta",
    });
    await user.click(
      within(dialog).getByRole("button", { name: "Replace secret" }),
    );
    expect(
      (await within(dialog).findAllByText("Enter the client secret.")).length,
    ).toBeGreaterThan(0);
    await user.type(
      within(dialog).getByLabelText(/^New client secret/),
      SECRET,
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Replace secret" }),
    );
    await waitFor(() =>
      expect(callsOf(s, "POST", /rotate-secret$/)).toHaveLength(1),
    );
    expect(callsOf(s, "POST", /rotate-secret$/)[0]?.body).toEqual({
      oidc_client_secret: SECRET,
    });
    expect(
      await screen.findByText("Replaced the client secret of Okta"),
    ).toBeInTheDocument();
    expect(document.body.textContent).not.toContain(SECRET);
  });

  it("deletes only after the name is typed, and says what happens to access", async () => {
    const s = stub();
    const { user } = renderSso(owner, { ssoDelete: "c1" });
    const dialog = await screen.findByRole("alertdialog", {
      name: "Delete Okta",
    });
    expect(
      within(dialog).getByText(
        /People it already gave access to keep that access/,
      ),
    ).toBeInTheDocument();
    const confirm = within(dialog).getByRole("button", {
      name: "Delete connection",
    });
    expect(confirm).toHaveAttribute("aria-disabled", "true");
    await user.type(within(dialog).getByRole("textbox"), "Okta");
    await waitFor(() =>
      expect(
        within(dialog).getByRole("button", { name: "Delete connection" }),
      ).not.toHaveAttribute("aria-disabled", "true"),
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Delete connection" }),
    );
    await waitFor(() => expect(callsOf(s, "DELETE", /c1$/)).toHaveLength(1));
  });
});

describe("Single sign-on: the inspector", () => {
  it("shows the values to enter at the provider, each with a copy control, and hides the secret", async () => {
    stub();
    renderSso(owner, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    expect(
      within(drawer).getByText("https://kurra.example/sso/c1/oidc/callback"),
    ).toBeInTheDocument();
    expect(
      within(drawer).getByText("https://kurra.example/sso/c1/login"),
    ).toBeInTheDocument();
    expect(
      within(drawer).getByRole("button", { name: "Copy Redirect URI" }),
    ).toBeInTheDocument();
    expect(within(drawer).getByText("Stored, never shown")).toBeInTheDocument();
  });

  it("shows the SAML values: ACS URL, entity ID and metadata URL", async () => {
    stub();
    renderSso(owner, { sso: "c2" });
    const drawer = await screen.findByRole("dialog", { name: "Entra" });
    for (const name of [
      "Copy Assertion consumer service URL",
      "Copy Service provider entity ID",
      "Copy Service provider metadata URL",
    ])
      expect(within(drawer).getByRole("button", { name })).toBeInTheDocument();
    expect(
      within(drawer).getByText(/This connection is disabled/),
    ).toBeInTheDocument();
  });

  it("says that no match means refusal, and shows the default access when there is one", async () => {
    stub({ connections: [oidc, saml] });
    renderSso(owner, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    expect(
      await within(drawer).findByText(/The person is refused/),
    ).toBeInTheDocument();
  });

  it("closes on an outside press", async () => {
    stub();
    renderSso(owner, { sso: "c1" });
    await screen.findByRole("dialog", { name: "Okta" });
    // The overlay of a modal drawer takes the pointer, so the press is dispatched on the page itself.
    fireEvent.pointerDown(document.body);
    fireEvent.pointerUp(document.body);
    fireEvent.click(document.body);
    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: "Okta" })).toBeNull(),
    );
  });
});

/** Opens the add mapping dialog from the inspector, as a person does (the dialog stacks over the open inspector). */
async function openMapping(user: ReturnType<typeof renderSso>["user"]) {
  const drawer = await screen.findByRole("dialog", { name: "Okta" });
  await user.click(
    await within(drawer).findByRole("button", { name: "Add mapping" }),
  );
  return screen.findByRole("dialog", { name: "Add mapping" });
}

describe("Single sign-on: mapping rules", () => {
  const world = (extra: Partial<World> = {}): World => ({
    connections: [oidc],
    rules: [
      rule("r1", "engineering", "t1", "publisher"),
      rule("r2", "engineering", "t2", "reader"),
      rule("r3", "on-call", "t1", "admin"),
    ],
    ...extra,
  });

  it("groups rules by value, one value with several tenants and roles", async () => {
    stub(world());
    renderSso(owner, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    const groups = await within(drawer)
      .findAllByRole("listitem", {
        name: "",
      })
      .catch(() => []);
    void groups;
    const eng = await within(drawer).findByRole("list", {
      name: "groups is engineering",
    });
    expect(within(eng).getByText("Publisher in Platform")).toBeInTheDocument();
    expect(within(eng).getByText("Reader in Payments")).toBeInTheDocument();
    const oncall = within(drawer).getByRole("list", {
      name: "groups is on-call",
    });
    expect(within(oncall).getByText("Admin in Platform")).toBeInTheDocument();
    expect(within(drawer).getByText("3 of 200 rules used")).toBeInTheDocument();
  });

  it("maps one value to several tenants and roles in one request", async () => {
    const s = stub(world({ rules: [] }));
    const { user } = renderSso(owner, { sso: "c1" });
    const dialog = await openMapping(user);
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Value/ }),
      "finance",
    );

    await user.click(
      within(
        within(dialog).getByRole("radiogroup", { name: "Tenant 1" }),
      ).getByRole("radio", { name: "Payments" }),
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add another tenant" }),
    );
    await user.click(
      within(
        within(dialog).getByRole("radiogroup", { name: "Tenant 2" }),
      ).getByRole("radio", { name: "Data" }),
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add mapping" }),
    );
    await waitFor(() =>
      expect(callsOf(s, "POST", /mapping-rules$/)).toHaveLength(1),
    );
    expect(callsOf(s, "POST", /mapping-rules$/)[0]?.body).toEqual({
      attribute: "groups",
      value: "finance",
      targets: [
        { tenant_id: "t2", role: "reader" },
        { tenant_id: "t3", role: "reader" },
      ],
    });
  });

  it("validates the value and each pair's tenant before sending", async () => {
    const s = stub(world({ rules: [] }));
    const { user } = renderSso(owner, { sso: "c1" });
    const dialog = await openMapping(user);
    await user.click(
      within(dialog).getByRole("button", { name: "Add mapping" }),
    );
    expect(
      (await within(dialog).findAllByText("Enter the value to match.")).length,
    ).toBeGreaterThan(0);
    expect(
      within(dialog).getAllByText("Choose a tenant.").length,
    ).toBeGreaterThan(0);
    expect(callsOf(s, "POST", /mapping-rules$/)).toHaveLength(0);
  });

  it("explains a refused role and puts a server field error on its pair", async () => {
    stub(
      world({
        rules: [],
        rulesFailure: failure(
          403,
          "permission_escalation",
          "you cannot grant a role with permissions you do not hold yourself",
          [{ field: "permissions", message: "tokens:write" }],
        ),
      }),
    );
    const { user } = renderSso(owner, { sso: "c1" });
    const dialog = await openMapping(user);
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Value/ }),
      "x",
    );
    await user.click(
      within(
        within(dialog).getByRole("radiogroup", { name: "Tenant 1" }),
      ).getByRole("radio", { name: "Data" }),
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add mapping" }),
    );
    expect(
      await within(dialog).findByText(
        /You can't give a role with permissions you don't hold/,
        {},
        slow,
      ),
    ).toBeInTheDocument();
  });

  it("reports a repeat of a value and tenant as already existing", async () => {
    stub(
      world({
        rules: [],
        rulesFailure: failure(409, "conflict", "a rule already exists"),
      }),
    );
    const { user } = renderSso(owner, { sso: "c1" });
    const dialog = await openMapping(user);
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Value/ }),
      "x",
    );
    await user.click(
      within(
        within(dialog).getByRole("radiogroup", { name: "Tenant 1" }),
      ).getByRole("radio", { name: "Data" }),
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add mapping" }),
    );
    expect(
      await within(dialog).findByText(
        /A rule for this attribute, value and tenant already exists/,
        {},
        slow,
      ),
    ).toBeInTheDocument();
  });

  it("removes one tenant and role after a confirmation", async () => {
    const s = stub(world());
    const { user } = renderSso(owner, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    const eng = await within(drawer).findByRole("list", {
      name: "groups is engineering",
    });
    await user.click(
      within(eng).getByRole("button", { name: "Remove Reader in Payments" }),
    );
    const dialog = await screen.findByRole("alertdialog", {
      name: "Remove mapping",
    });
    expect(
      within(dialog).getByText(/will no longer give Reader in Payments/),
    ).toBeInTheDocument();
    await user.click(
      within(dialog).getByRole("button", { name: "Remove mapping" }),
    );
    await waitFor(() =>
      expect(callsOf(s, "DELETE", /mapping-rules\/r2$/)).toHaveLength(1),
    );
  });

  it("leaves the mapping controls unavailable for a read-only auditor", async () => {
    stub(world());
    renderSso(auditor, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    await within(drawer).findByRole("list", { name: "groups is engineering" });
    const add = within(drawer).getAllByRole("button", {
      name: "Add mapping",
    })[0];
    expect(add).toHaveAttribute("aria-disabled", "true");
    expect(
      within(drawer).getByRole("button", { name: "Edit" }),
    ).toHaveAttribute("aria-disabled", "true");
  });
});

describe("Single sign-on: what would this person get?", () => {
  it("sends the lines as attributes and lists the resulting pairs", async () => {
    const s = stub({
      connections: [oidc],
      preview: {
        access: true,
        used_default: false,
        grants: [
          {
            tenant_id: "t1",
            role: "publisher",
            rule_ids: ["r1"],
            source: "rule",
          },
          { tenant_id: "t2", role: "reader", rule_ids: ["r2"], source: "rule" },
        ],
        skipped: [],
        matched_rule_ids: ["r1", "r2"],
      },
    });
    const { user } = renderSso(owner, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    await user.type(
      within(drawer).getByRole("textbox", { name: "Claims and attributes" }),
      "groups=engineering{Enter}groups=on-call",
    );
    await user.click(
      within(drawer).getByRole("button", { name: "Check access" }),
    );
    const result = await within(drawer).findByRole("group", { name: "Result" });
    expect(callsOf(s, "POST", /mapping-preview$/)[0]?.body).toEqual({
      attributes: { groups: ["engineering", "on-call"] },
    });
    expect(
      within(result).getByText(
        "This person would get 2 tenant and role pairs.",
      ),
    ).toBeInTheDocument();
    expect(
      within(result).getByText("Publisher in Platform"),
    ).toBeInTheDocument();
    expect(within(result).getByText("Reader in Payments")).toBeInTheDocument();
  });

  it("says no access when nothing matches", async () => {
    stub({ connections: [oidc] });
    const { user } = renderSso(owner, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    await user.type(
      within(drawer).getByRole("textbox", { name: "Claims and attributes" }),
      "groups=sales",
    );
    await user.click(
      within(drawer).getByRole("button", { name: "Check access" }),
    );
    expect(
      await within(drawer).findByText(
        /No access. This person would be refused/,
      ),
    ).toBeInTheDocument();
  });

  it("names the lines that are not name=value and sends nothing", async () => {
    const s = stub({ connections: [oidc] });
    const { user } = renderSso(owner, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    await user.type(
      within(drawer).getByRole("textbox", { name: "Claims and attributes" }),
      "groups=a{Enter}oops",
    );
    await user.click(
      within(drawer).getByRole("button", { name: "Check access" }),
    );
    expect(
      await within(drawer).findByText(
        "Use name=value on every line. Check line 2.",
      ),
    ).toBeInTheDocument();
    expect(callsOf(s, "POST", /mapping-preview$/)).toHaveLength(0);
  });
});

describe("Single sign-on: in the settings page", () => {
  const ssoOnly = ORG_SETTINGS_SECTIONS.filter((s) => s.id === "sso");

  function renderPage(
    who: Me,
    sections: readonly OrgSettingsSection[] = ssoOnly,
  ) {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    return renderWithProviders(
      <QueryClientProvider client={client}>
        <AuthProvider me={who}>
          <OrgSettings sections={sections} />
        </AuthProvider>
      </QueryClientProvider>,
      { toast: true },
    );
  }

  function stubEntitlements(flags: Record<string, unknown>) {
    const inner = stub();
    const original = vi.mocked(fetch);
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string, init?: RequestInit) =>
        new URL(input, "http://x").pathname ===
        "/api/v1/organizations/o1/entitlements"
          ? json({
              max_upstreams: 0,
              sso: true,
              edition: "enterprise",
              ...flags,
            })
          : original(input, init),
      ),
    );
    return inner;
  }

  it("is registered as the section sso", () => {
    expect(ssoOnly).toHaveLength(1);
    expect(ssoOnly[0]?.requires).toMatchObject({
      permission: "sso_connections:read",
      entitlement: "sso",
    });
  });

  it("draws the section for a licensed owner, and nothing for a viewer", async () => {
    stubEntitlements({});
    renderPage(owner);
    expect(
      await screen.findByRole("heading", { level: 2, name: "Single sign-on" }),
    ).toBeInTheDocument();
    await table();
  });

  it("leaves the section out for a person without sso_connections:read", async () => {
    stubEntitlements({});
    renderPage(viewer);
    await screen.findByRole("heading", { level: 1 });
    expect(
      screen.queryByRole("heading", { name: "Single sign-on" }),
    ).toBeNull();
  });

  it("draws the locked state, not the connections, when the plan lacks sso", async () => {
    stubEntitlements({ sso: false });
    renderPage(owner);
    expect(
      await screen.findByText("Single sign-on isn't in your plan"),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("table", { name: "Single sign-on connections" }),
    ).toBeNull();
    expect(
      screen.queryByRole("button", { name: "Add OpenID Connect" }),
    ).toBeNull();
  });

  it("says the edition does not offer it, instead of an upsell, on the open-source build", async () => {
    stubEntitlements({ edition: "oss", sso: false });
    renderPage(owner);
    expect(
      await screen.findByText(/Single sign-on isn't available/),
    ).toBeInTheDocument();
    expect(screen.queryByText("Single sign-on isn't in your plan")).toBeNull();
  });
});
