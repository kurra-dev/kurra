import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { SsoBinding, SsoConnection } from "../../lib/types-sso";
import { Tenants } from "./tenants";
import type { TenantsSearch } from "./tenants-state";
import {
  AT,
  callsOf,
  json,
  newWorld,
  stubTenantsApi,
  type TenantsWorld,
} from "./tenants-stub";

const READ = ["org_tenants:read", "org_tenants:write", "sso_connections:read"];
const owner: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [...READ, "sso_connections:write"],
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
};
const auditor: Me = { ...owner, permissions: READ };
const noSso: Me = { ...owner, permissions: ["org_tenants:read"] };

const connection = (id: string, name: string): SsoConnection => ({
  id,
  organization_id: "o1",
  protocol: "oidc",
  name,
  enabled: true,
  status: "active",
  managed: false,
  has_client_secret: true,
  login_url: `https://kurra.example/sso/${id}/login`,
  created_at: AT,
  updated_at: AT,
});

const NAMES: Record<string, string> = { t1: "platform-team", t2: "data-eng" };

/** One binding; an empty value makes the tenant's catch-all. */
const binding = (
  id: string,
  tenant: string,
  role: string,
  value: string,
  position: number,
): SsoBinding => ({
  id,
  connection_id: "c1",
  tenant: { id: tenant, name: NAMES[tenant] ?? tenant },
  attribute: value === "" ? "" : "groups",
  value,
  catch_all: value === "",
  position: value === "" ? 0 : position,
  role: { id: role, name: role },
  created_at: AT,
  updated_at: AT,
});

const BINDINGS = [
  binding("b3", "t1", "reader", "", 0),
  binding("b2", "t1", "admin", "on-call", 2),
  binding("b1", "t1", "publisher", "engineering", 1),
  binding("b4", "t2", "security_manager", "engineering", 1),
];

/** The tenants fake, with the SSO routes answered from `sso`. */
function stub(
  sso: { connections?: SsoConnection[]; bindings?: SsoBinding[] } = {},
): TenantsWorld {
  const world = newWorld();
  const connections = sso.connections ?? [connection("c1", "Okta")];
  const bindings = sso.bindings ?? BINDINGS;
  const base = "/api/v1/organizations/o1/sso-connections";
  world.fail = ({ method, path }) => {
    if (!path.startsWith(base)) return undefined;
    if (path === base) return json({ data: connections });
    if (/\/bindings$/.test(path))
      return method === "GET"
        ? json({ data: bindings })
        : json({ data: [] }, 201);
    if (/\/bindings\/[^/]+$/.test(path))
      return method === "DELETE" ? json(null, 204) : json(bindings[0]);
    if (/\/binding-order$/.test(path)) return json({ data: [] });
    return undefined;
  };
  stubTenantsApi(world);
  return world;
}

function Harness({ me, start }: { me: Me; start: TenantsSearch }) {
  const [search, setSearch] = useState<TenantsSearch>(start);
  return (
    <AuthProvider me={me}>
      <Tenants
        search={search}
        navigate={() => undefined}
        onSearchChange={(patch) => setSearch((prev) => ({ ...prev, ...patch }))}
      />
    </AuthProvider>
  );
}

function renderPage(me: Me, start: TenantsSearch) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <Harness me={me} start={start} />
    </QueryClientProvider>,
    { toast: true },
  );
}

const renderDrawer = (me: Me = owner, tenant = "t1") =>
  renderPage(me, { tenant });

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

const section = async (tenantName = "platform-team") => {
  const drawer = await screen.findByRole("dialog", { name: tenantName });
  const heading = await within(drawer).findByRole("heading", {
    name: "Single sign-on access",
  });
  return heading.closest("section") as HTMLElement;
};

const rulesOf = async (box: HTMLElement, tenantName = "platform-team") =>
  within(
    await within(box).findByRole("list", {
      name: `Sign-in rules for ${tenantName}`,
    }),
  )
    .getAllByRole("listitem")
    .map((li) => li.textContent);

describe("Tenants: a tenant's single sign-on access", () => {
  it("shows this tenant's rules only, in order, with Anyone else last", async () => {
    stub();
    renderDrawer();
    const box = await section();
    expect(within(box).getByText("Connection: Okta")).toBeInTheDocument();
    expect(
      await within(box).findByText(
        "People signing in through Okta get the first role that matches, checked top to bottom.",
      ),
    ).toBeInTheDocument();
    expect(await rulesOf(box)).toEqual([
      "1groups contains engineering → Publisher",
      "2groups contains on-call → Admin",
      "Anyone else → Reader",
    ]);
  });

  it("says No access for Anyone else in a tenant without a catch-all", async () => {
    stub();
    renderDrawer(owner, "t2");
    const box = await section("data-eng");
    expect(await rulesOf(box, "data-eng")).toEqual([
      "1groups contains engineering → Security manager",
      "Anyone else → No access",
    ]);
  });

  it("lets an owner add a rule to this tenant only", async () => {
    const world = stub();
    const { user } = renderDrawer();
    const box = await section();
    await user.click(
      await within(box).findByRole("button", { name: "Add a rule" }),
    );
    const dialog = await screen.findByRole("dialog", {
      name: "Add a rule for platform-team",
    });
    expect(
      within(dialog).getByRole("textbox", { name: /^Attribute/ }),
    ).toHaveValue("groups");
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Value/ }),
      "finance",
    );
    await user.click(within(dialog).getByRole("button", { name: "Add rule" }));
    await waitFor(() =>
      expect(
        callsOf(world, "POST", /sso-connections\/c1\/bindings$/),
      ).toHaveLength(1),
    );
    expect(
      callsOf(world, "POST", /sso-connections\/c1\/bindings$/)[0]?.body,
    ).toEqual({
      attribute: "groups",
      value: "finance",
      targets: [{ tenant_id: "t1", role: "reader" }],
    });
  });

  it("lets an owner move a rule up and delete one", async () => {
    const world = stub();
    const { user } = renderDrawer();
    const box = await section();
    expect(
      await within(box).findByRole("button", {
        name: "Move groups contains engineering → Publisher up",
      }),
    ).toBeDisabled();
    await user.click(
      within(box).getByRole("button", {
        name: "Move groups contains on-call → Admin up",
      }),
    );
    await waitFor(() =>
      expect(callsOf(world, "PUT", /binding-order$/)).toHaveLength(1),
    );
    const put = callsOf(world, "PUT", /binding-order$/)[0];
    expect(put?.path).toMatch(/\/c1\/tenants\/t1\/binding-order$/);
    expect(put?.body).toEqual({ binding_ids: ["b2", "b1"] });

    await user.click(
      within(box).getByRole("button", {
        name: "Delete groups contains engineering → Publisher",
      }),
    );
    const dialog = await screen.findByRole("alertdialog", {
      name: "Delete rule",
    });
    await user.click(
      within(dialog).getByRole("button", { name: "Delete rule" }),
    );
    await waitFor(() =>
      expect(callsOf(world, "DELETE", /bindings\/b1$/)).toHaveLength(1),
    );
  });

  it("sets Anyone else in a tenant without one", async () => {
    const world = stub();
    const { user } = renderDrawer(owner, "t2");
    const box = await section("data-eng");
    await user.click(
      await within(box).findByRole("button", {
        name: "Edit what anyone else gets",
      }),
    );
    const dialog = await screen.findByRole("dialog", {
      name: "Anyone else in data-eng",
    });
    await user.click(within(dialog).getByRole("radio", { name: "A role" }));
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(callsOf(world, "POST", /bindings$/)).toHaveLength(1),
    );
    expect(callsOf(world, "POST", /bindings$/)[0]?.body).toEqual({
      attribute: "",
      value: "",
      targets: [{ tenant_id: "t2", role: "reader" }],
    });
  });

  it("clears Anyone else by choosing No access", async () => {
    const world = stub();
    const { user } = renderDrawer();
    const box = await section();
    await user.click(
      await within(box).findByRole("button", {
        name: "Edit what anyone else gets",
      }),
    );
    const dialog = await screen.findByRole("dialog", {
      name: "Anyone else in platform-team",
    });
    await user.click(within(dialog).getByRole("radio", { name: "No access" }));
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(callsOf(world, "DELETE", /bindings\/b3$/)).toHaveLength(1),
    );
  });

  it("is read-only without sso_connections:write", async () => {
    stub();
    renderDrawer(auditor);
    const box = await section();
    expect(await rulesOf(box)).toHaveLength(3);
    expect(within(box).queryAllByRole("button")).toHaveLength(0);
  });

  it("picks the connection when there are several", async () => {
    stub({
      connections: [connection("c1", "Okta"), connection("c2", "Entra")],
    });
    renderDrawer();
    const box = await section();
    expect(
      within(box).getByRole("combobox", { name: "Connection" }),
    ).toBeInTheDocument();
    expect(within(box).queryByText("Connection: Okta")).toBeNull();
  });

  it("is left out, asking nothing, without sso_connections:read", async () => {
    const world = stub();
    renderDrawer(noSso);
    await screen.findByRole("dialog", { name: "platform-team" });
    expect(screen.queryByText("Single sign-on access")).toBeNull();
    expect(callsOf(world, "GET", /sso-connections/)).toEqual([]);
  });

  it("is left out when the organization has no connection", async () => {
    const world = stub({ connections: [] });
    renderDrawer();
    await screen.findByRole("dialog", { name: "platform-team" });
    await waitFor(() =>
      expect(callsOf(world, "GET", /sso-connections$/).length).toBeGreaterThan(
        0,
      ),
    );
    expect(screen.queryByText("Single sign-on access")).toBeNull();
  });
});

// The sign-in rules decide who gets into a tenant, so a grant by hand is not offered beside them.
describe("Tenants: Give access with single sign-on", () => {
  it("is not offered while a connection is enabled", async () => {
    stub();
    renderDrawer();
    const drawer = await screen.findByRole("dialog", { name: "platform-team" });
    await section();
    expect(
      within(drawer).queryByRole("button", { name: "Give access" }),
    ).toBeNull();
  });

  it("is offered when every connection is disabled", async () => {
    const world = stub({
      connections: [{ ...connection("c1", "Okta"), enabled: false }],
    });
    renderDrawer();
    const drawer = await screen.findByRole("dialog", { name: "platform-team" });
    await waitFor(() =>
      expect(callsOf(world, "GET", /sso-connections$/).length).toBeGreaterThan(
        0,
      ),
    );
    expect(
      await within(drawer).findByRole("button", { name: "Give access" }),
    ).toBeInTheDocument();
  });

  it("is offered without single sign-on", async () => {
    stub({ connections: [] });
    renderDrawer();
    const drawer = await screen.findByRole("dialog", { name: "platform-team" });
    expect(
      await within(drawer).findByRole("button", { name: "Give access" }),
    ).toBeInTheDocument();
  });

  it("leaves Add me as out of Add tenant while a connection is enabled", async () => {
    const world = stub();
    renderPage(owner, { new: "add" });
    const dialog = await screen.findByRole("dialog", { name: "Add tenant" });
    await waitFor(() =>
      expect(callsOf(world, "GET", /sso-connections$/).length).toBeGreaterThan(
        0,
      ),
    );
    await waitFor(() =>
      expect(
        within(dialog).queryByRole("combobox", { name: /Add me as/ }),
      ).toBeNull(),
    );
  });

  it("says in Add tenant that a sign-in rule gives access at the next sign-in", async () => {
    stub();
    renderPage(owner, { new: "add" });
    const dialog = await screen.findByRole("dialog", { name: "Add tenant" });
    expect(
      await within(dialog).findByText(/Add a sign-in rule for it/),
    ).toBeInTheDocument();
    expect(
      within(dialog).queryByText(/until you give yourself access/),
    ).toBeNull();
  });
});
