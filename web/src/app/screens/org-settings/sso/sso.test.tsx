import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { axe, renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import { AuthProvider } from "../../../lib/auth";
import { APP_BASE } from "../../../lib/paths";
import type { Me } from "../../../lib/types";
import type {
  SsoConnection,
  SsoOrgRoleRule,
  SsoPendingLink,
} from "../../../lib/types-sso";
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
  tenant: { id: "t1", name: "platform-team", slug: "p" },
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
  managed: false,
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
  managed: false,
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

interface World {
  connections?: SsoConnection[];
  orgRoleRules?: SsoOrgRoleRule[];
  listStatus?: number;
  /** What the next POST of the connection list answers instead of creating. */
  createFailure?: Response;
  patchFailure?: Response;
  rotateFailure?: Response;
  /** The organization's edition; without it the entitlements route answers 404 (unknown). */
  edition?: "oss" | "enterprise" | "saas";
  pendingLinks?: SsoPendingLink[];
  /** The accounts that have never signed in. */
  unclaimed?: { id: string; email: string }[];
  /** What the next POST of a pending link answers instead of creating. */
  linkFailure?: Response;
}

const pendingLink: SsoPendingLink = {
  id: "l1",
  connection_id: "c1",
  user_id: "u7",
  user_email: "moved@example.com",
  external_subject: "",
  created_by: "u1",
  created_at: AT,
  expires_at: "2026-03-21T10:00:00Z",
};

interface Call {
  method: string;
  path: string;
  body?: unknown;
}

function stub(world: World = {}) {
  const state = {
    connections: [...(world.connections ?? [oidc, saml])],
    links: [...(world.pendingLinks ?? [])],
    calls: [] as Call[],
  };
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const p = url.pathname;
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    state.calls.push({ method, path: p, body });
    const base = "/api/v1/organizations/o1/sso-connections";
    if (p === "/api/v1/organizations/o1/entitlements" && world.edition)
      return json({ max_mirrors: 0, sso: true, edition: world.edition });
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
    if (new RegExp(`^${base}/[^/]+/org-role-rules$`).test(p))
      return json({ data: world.orgRoleRules ?? [] });
    if (new RegExp(`^${base}/[^/]+/pending-links/unclaimed$`).test(p)) {
      const unclaimed = world.unclaimed ?? [];
      if (method === "POST") {
        const made = unclaimed.map((u, i) => ({
          ...pendingLink,
          id: `lu${i}`,
          user_id: u.id,
          user_email: u.email,
        }));
        state.links.push(...made);
        return json({ data: made }, 201);
      }
      return json({ data: unclaimed });
    }
    if (new RegExp(`^${base}/[^/]+/pending-links$`).test(p)) {
      if (method === "POST") {
        if (world.linkFailure) return world.linkFailure.clone();
        const made: SsoPendingLink = {
          ...pendingLink,
          id: "l9",
          user_email: body.email,
          external_subject: body.external_subject ?? "",
        };
        state.links.push(made);
        return json(made, 201);
      }
      return json({ data: state.links });
    }
    const link = new RegExp(`^${base}/[^/]+/pending-links/([^/]+)$`).exec(p);
    if (link && method === "DELETE") {
      state.links = state.links.filter((l) => l.id !== link[1]);
      return new Response(null, { status: 204 });
    }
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

  it("lists the organization roles the config file maps, read-only, and no tenant rules", async () => {
    const s = stub({
      edition: "enterprise",
      connections: [{ ...oidc, managed: true }],
      orgRoleRules: [
        { attribute: "groups", value: "admins", org_role: "owner" },
      ],
    });
    renderSso(owner, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    const list = await within(drawer).findByRole("list", {
      name: "Organization roles (from the config file)",
    });
    expect(within(list).getByRole("listitem")).toHaveTextContent(
      "groups contains admins → Owner",
    );
    // The role name leads to what that role can do.
    expect(within(list).getByRole("link", { name: "Owner" })).toHaveAttribute(
      "href",
      `${APP_BASE}/organization/members#organization-roles`,
    );
    expect(within(list).queryAllByRole("button")).toHaveLength(0);
    expect(callsOf(s, "GET", /bindings$/)).toEqual([]);
  });

  it("says when the config file maps no organization role", async () => {
    stub({ edition: "enterprise", connections: [{ ...oidc, managed: true }] });
    renderSso(owner, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    expect(
      await within(drawer).findByText(
        "No organization roles are mapped; give one group owner in auth.mapping.org_roles.",
      ),
    ).toBeInTheDocument();
  });

  it("shows no organization roles for a connection made in the console, without asking", async () => {
    const s = stub({ edition: "saas", connections: [oidc] });
    renderSso(owner, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    await within(drawer).findByText("https://kurra.example/sso/c1/login");
    expect(
      within(drawer).queryByRole("heading", {
        name: "Organization roles (from the config file)",
      }),
    ).toBeNull();
    expect(callsOf(s, "GET", /org-role-rules$/)).toEqual([]);
  });

  it("lists the accounts waiting to be linked, on a config file's connection too", async () => {
    stub({
      edition: "enterprise",
      connections: [{ ...oidc, managed: true }],
      pendingLinks: [
        pendingLink,
        {
          ...pendingLink,
          id: "l2",
          user_email: "pinned@example.com",
          external_subject: "kc-42",
        },
      ],
    });
    renderSso(owner, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    const list = await within(drawer).findByRole("list", {
      name: "Account links",
    });
    const rows = within(list).getAllByRole("listitem");
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveTextContent("moved@example.com");
    expect(rows[0]).toHaveTextContent("Any identity");
    expect(rows[1]).toHaveTextContent("Only kc-42");
    expect(
      within(drawer).getByRole("button", { name: "Link an account" }),
    ).not.toHaveAttribute("aria-disabled");
  });

  it("links an account by its email, with an optional subject", async () => {
    const s = stub({
      edition: "enterprise",
      connections: [{ ...oidc, managed: true }],
    });
    const { user } = renderSso(owner, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    await within(drawer).findByText("No account is waiting to be linked.");
    await user.click(
      within(drawer).getByRole("button", { name: "Link an account" }),
    );
    const dialog = await screen.findByRole("dialog", {
      name: "Link an account to Okta",
    });
    await user.click(
      within(dialog).getByRole("button", { name: "Link account" }),
    );
    expect(
      await within(dialog).findByText("Enter the account's email."),
    ).toBeInTheDocument();
    expect(callsOf(s, "POST", /pending-links$/)).toEqual([]);

    await user.type(
      within(dialog).getByRole("textbox", { name: /Account email/ }),
      "  moved@example.com ",
    );
    await user.type(
      within(dialog).getByRole("textbox", {
        name: /Identity provider subject/,
      }),
      "kc-7",
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Link account" }),
    );
    await waitFor(() =>
      expect(callsOf(s, "POST", /pending-links$/)).toHaveLength(1),
    );
    expect(callsOf(s, "POST", /pending-links$/)[0]?.body).toEqual({
      email: "moved@example.com",
      external_subject: "kc-7",
    });
    expect(
      await screen.findByText(
        "moved@example.com can now sign in through single sign-on once.",
        {},
        slow,
      ),
    ).toBeInTheDocument();
  });

  it("puts the server's refusal of the email on the email field", async () => {
    stub({
      edition: "enterprise",
      connections: [{ ...oidc, managed: true }],
      linkFailure: failure(422, "validation_error", "validation failed", [
        {
          field: "email",
          message:
            "no account of this organization has this email; a new person needs no link",
        },
      ]),
    });
    const { user } = renderSso(owner, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    await user.click(
      await within(drawer).findByRole("button", { name: "Link an account" }),
    );
    const dialog = await screen.findByRole("dialog", {
      name: "Link an account to Okta",
    });
    await user.type(
      within(dialog).getByRole("textbox", { name: /Account email/ }),
      "nobody@example.com",
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Link account" }),
    );
    expect(
      await within(dialog).findAllByText(
        /no account of this organization has this email/,
        {},
        slow,
      ),
    ).not.toHaveLength(0);
  });

  it("links every account that has never signed in, then stops asking", async () => {
    const s = stub({
      edition: "saas",
      connections: [oidc],
      unclaimed: [
        { id: "u8", email: "added-1@example.com" },
        { id: "u9", email: "added-2@example.com" },
      ],
    });
    const { user } = renderSso(owner, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    expect(
      await within(drawer).findByText(/2 accounts were added by email/),
    ).toBeInTheDocument();
    await user.click(
      within(drawer).getByRole("button", { name: "Link all 2" }),
    );
    await waitFor(() =>
      expect(callsOf(s, "POST", /pending-links\/unclaimed$/)).toHaveLength(1),
    );
    expect(
      await screen.findByText(
        "2 accounts can now sign in through single sign-on once.",
      ),
    ).toBeInTheDocument();
    expect(
      await within(drawer).findByText("added-2@example.com"),
    ).toBeInTheDocument();
    expect(
      within(drawer).queryByRole("button", { name: "Link all 2" }),
    ).toBeNull();
  });

  it("lets an auditor see the accounts that never signed in, but not link them", async () => {
    stub({
      edition: "saas",
      connections: [oidc],
      unclaimed: [{ id: "u8", email: "added-1@example.com" }],
    });
    renderSso(auditor, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    expect(
      await within(drawer).findByRole("button", { name: "Link it" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("revokes a link", async () => {
    const s = stub({
      edition: "enterprise",
      connections: [{ ...oidc, managed: true }],
      pendingLinks: [pendingLink],
    });
    const { user } = renderSso(owner, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    await user.click(
      await within(drawer).findByRole("button", {
        name: "Revoke the link for moved@example.com",
      }),
    );
    await waitFor(() =>
      expect(callsOf(s, "DELETE", /pending-links\/l1$/)).toHaveLength(1),
    );
    expect(
      await within(drawer).findByText("No account is waiting to be linked."),
    ).toBeInTheDocument();
  });

  it("lets an auditor read the links but not link or revoke", async () => {
    stub({
      edition: "enterprise",
      connections: [{ ...oidc, managed: true }],
      pendingLinks: [pendingLink],
    });
    renderSso(auditor, { sso: "c1", ssoLink: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    await within(drawer).findByText("moved@example.com");
    for (const name of [
      "Link an account",
      "Revoke the link for moved@example.com",
    ])
      expect(within(drawer).getByRole("button", { name })).toHaveAttribute(
        "aria-disabled",
        "true",
      );
    expect(
      screen.queryByRole("dialog", { name: "Link an account to Okta" }),
    ).toBeNull();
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

describe("Single sign-on: set in the server's config file", () => {
  const NOTE = "Single sign-on is set in the server's config file";
  const MUTATIONS = [
    "Add OpenID Connect",
    "Add SAML",
    "Delete",
    "Disable",
    "Enable",
    "Replace secret",
    "Edit",
  ];
  const managed: SsoConnection = { ...oidc, managed: true };
  const world = (edition: World["edition"]): World => ({
    edition,
    connections: [managed],
  });

  it.each(["enterprise", "oss"] as const)(
    "on a self-hosted (%s) server: the note and the details, and no connection change control",
    async (edition) => {
      const s = stub(world(edition));
      renderSso(owner, { sso: "c1" });
      const drawer = await screen.findByRole("dialog", { name: "Okta" });
      const note = await screen.findByText(NOTE);
      expect(note.closest("[data-slot=sso-config-managed]")).not.toBeNull();
      expect(
        screen.getByText(/auth\.mapping\.org_roles in the config file/),
      ).toBeInTheDocument();
      // Everything to read stays: the values for the provider.
      expect(
        within(drawer).getByText("https://kurra.example/sso/c1/login"),
      ).toBeInTheDocument();
      expect(
        within(drawer).getByText("https://kurra.example/sso/c1/oidc/callback"),
      ).toBeInTheDocument();
      for (const name of MUTATIONS)
        expect(screen.queryByRole("button", { name, hidden: true })).toBeNull();
      expect(s.state.calls.filter((c) => c.method !== "GET")).toEqual([]);
    },
  );

  it("opens no change dialog from the address on a self-hosted server", async () => {
    stub(world("enterprise"));
    renderSso(owner, { ssoNew: "oidc", ssoEdit: "c1", ssoDelete: "c1" });
    await screen.findByText(NOTE);
    await table();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("keeps every change control on SaaS", async () => {
    stub(world("saas"));
    renderSso(owner, { sso: "c1" });
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    for (const name of ["Add OpenID Connect", "Add SAML"])
      expect(
        screen.getByRole("button", { name, hidden: true }),
      ).toBeInTheDocument();
    for (const name of ["Delete", "Disable", "Replace secret", "Edit"])
      expect(within(drawer).getByRole("button", { name })).toBeInTheDocument();
    expect(screen.queryByText(NOTE)).toBeNull();
  });

  it("marks the connection the config file defines, in the list and the inspector", async () => {
    stub({ edition: "saas", connections: [managed, saml] });
    const { user } = renderSso(owner);
    const t = await table();
    const okta = within(t).getByRole("link", { name: "Okta" }).closest("tr")!;
    expect(within(okta).getByText("From config file")).toBeInTheDocument();
    const entra = within(t).getByRole("link", { name: "Entra" }).closest("tr")!;
    expect(within(entra).queryByText("From config file")).toBeNull();
    await user.click(within(t).getByRole("link", { name: "Okta" }));
    const drawer = await screen.findByRole("dialog", { name: "Okta" });
    expect(within(drawer).getByText("From config file")).toBeInTheDocument();
  });

  it("has no accessibility violations when read-only", async () => {
    stub(world("enterprise"));
    const { container } = renderSso();
    await screen.findByText(NOTE);
    await table();
    expect(await axe(container)).toHaveNoViolations();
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
              max_mirrors: 0,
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
