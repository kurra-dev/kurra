import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { axe, renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { PermissionInfo, RoleRecord } from "../../lib/types-roles";
import type {
  ServicePrincipal,
  ServicePrincipalToken,
} from "../../lib/types-service-principals";
import { ServicePrincipals } from "./service-principals";
import type { ServicePrincipalsSearch } from "./service-principals-state";

const AT = "2026-09-01T10:00:00Z";
const SECRET = "kurra_0123456789abcdef0123456789abcdef";
const BASE = "/api/v1/tenants/t1/service-principals";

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

const CATALOG: PermissionInfo[] = (
  [
    ["artifacts:read", "read", "tenant"],
    ["npm:pull", "pull", "registry"],
    ["npm:publish", "publish", "registry"],
    ["npm:delete", "delete", "registry"],
    ["oci:pull", "pull", "registry"],
    ["oci:publish", "publish", "registry"],
    ["tokens:write", "write", "tenant"],
    ["users:read", "read", "tenant"],
  ] as const
).map(([key, verb_class, scope]) => ({
  key,
  description: `About ${key}.`,
  verb_class,
  scope,
  registry_scoped: scope === "registry",
}));

const role = (
  name: string,
  permissions: string[],
  is_system = false,
): RoleRecord => ({
  id: `r-${name}`,
  name,
  is_system,
  permissions,
  created_at: AT,
  updated_at: AT,
});
const ROLES: RoleRecord[] = [
  role("admin", ["users:read", "npm:pull"], true),
  role(
    "publisher",
    ["artifacts:read", "npm:pull", "npm:publish", "oci:pull", "oci:publish"],
    true,
  ),
  role("reader", ["artifacts:read", "npm:pull", "oci:pull"], true),
  role("npm-only", ["npm:pull"]),
  role("mixed", ["npm:pull", "users:read"]),
  role("oci-pusher", ["oci:publish"]),
];

// An admin who holds every registry permission but oci:publish and npm:delete.
const admin: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "service_principals:read",
    "service_principals:write",
    "roles:read",
    "artifacts:read",
    "npm:pull",
    "npm:publish",
    "oci:pull",
    "users:read",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};
const auditor: Me = {
  ...admin,
  role: "auditor",
  permissions: ["service_principals:read", "artifacts:read"],
};
const reader: Me = {
  ...admin,
  role: "reader",
  permissions: ["artifacts:read", "npm:pull"],
};

const principal = (
  id: string,
  name: string,
  roleName: string,
  extra: Partial<ServicePrincipal> = {},
): ServicePrincipal => ({
  id,
  tenant_id: "t1",
  name,
  description: "",
  role: roleName,
  disabled: false,
  token_count: 0,
  created_at: AT,
  updated_at: AT,
  ...extra,
});
const token = (
  id: string,
  name: string,
  extra: Partial<ServicePrincipalToken> = {},
): ServicePrincipalToken => ({
  id,
  tenant_id: "t1",
  name,
  role: "publisher",
  created_at: AT,
  scope: { permissions: ["npm:pull"], registry_scope: "all", registry_ids: [] },
  service_principal_id: "sp1",
  ...extra,
});

interface World {
  principals: ServicePrincipal[];
  tokens: Record<string, ServicePrincipalToken[]>;
  listStatus?: number;
  createError?: () => Response;
  patchError?: () => Response;
  mintError?: () => Response;
  /** The server's token_count per principal, when it differs from the token list (more pages than loaded). */
  tokenCounts?: Record<string, number>;
}
const world = (over: Partial<World> = {}): World => ({
  principals: [
    principal("sp1", "release", "publisher", {
      description: "Publishes from main",
    }),
    principal("sp2", "nightly", "reader", {
      disabled: true,
      disabled_at: AT,
    }),
  ],
  tokens: { sp1: [token("k1", "ci")], sp2: [] },
  ...over,
});

type Fetch = ReturnType<typeof stub>;
function stub(w: World) {
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const p = url.pathname;
    const method = init?.method ?? "GET";
    const body = () => JSON.parse(String(init?.body ?? "{}"));
    // Like the server: token_count is the principal's live tokens at the time of the read.
    const live = (sp: ServicePrincipal): ServicePrincipal => ({
      ...sp,
      token_count: w.tokenCounts?.[sp.id] ?? (w.tokens[sp.id] ?? []).length,
    });
    if (p === "/api/v1/permissions") return json({ data: CATALOG });
    if (p === "/api/v1/tenants/t1/roles") return json({ data: ROLES });
    if (p === "/api/v1/tenants/t1/registries")
      return json({
        data:
          url.searchParams.get("kind") === "mirror"
            ? [
                {
                  id: "reg-npm",
                  display_name: "npm-public",
                  ecosystem: "npm",
                  kind: "mirror",
                  state: "active",
                },
              ]
            : [],
        meta: { has_more: false },
      });
    if (p === BASE) {
      if (method === "POST") {
        if (w.createError) return w.createError();
        const b = body();
        const created = principal(
          `sp${w.principals.length + 1}`,
          b.name,
          b.role,
          {
            ...(b.description ? { description: b.description } : {}),
          },
        );
        w.principals.push(created);
        w.tokens[created.id] = [];
        return json(created, 201);
      }
      if (w.listStatus)
        return failure(w.listStatus, "not_implemented", "not available");
      return json({ data: w.principals.map(live), meta: { has_more: false } });
    }
    let m = /^\/api\/v1\/tenants\/t1\/service-principals\/([^/]+)$/.exec(p);
    if (m) {
      const sp = w.principals.find((x) => x.id === m![1]);
      if (!sp) return failure(404, "not_found", "service principal not found");
      if (method === "GET") return json(live(sp));
      if (method === "PATCH") {
        if (w.patchError) return w.patchError();
        Object.assign(sp, body());
        return json(live(sp));
      }
      if (method === "DELETE") {
        w.principals = w.principals.filter((x) => x.id !== sp.id);
        return new Response(null, { status: 204 });
      }
    }
    m = /^\/api\/v1\/tenants\/t1\/service-principals\/([^/]+)\/tokens$/.exec(p);
    if (m) {
      const id = m[1]!;
      if (method === "GET")
        return json({ data: w.tokens[id] ?? [], meta: { has_more: false } });
      if (w.mintError) return w.mintError();
      const b = body();
      const minted = token(`k${Date.now()}`, b.name, {
        plaintext: SECRET,
        expires_at: "2026-12-01T00:00:00Z",
        scope: {
          permissions: b.permissions,
          registry_scope: b.registry_scope,
          registry_ids: b.registry_ids ?? [],
        },
      });
      w.tokens[id] = [
        ...(w.tokens[id] ?? []),
        { ...minted, plaintext: undefined },
      ];
      return json(minted, 201);
    }
    m =
      /^\/api\/v1\/tenants\/t1\/service-principals\/([^/]+)\/tokens\/([^/]+)$/.exec(
        p,
      );
    if (m && method === "DELETE") {
      w.tokens[m[1]!] = (w.tokens[m[1]!] ?? []).filter((x) => x.id !== m![2]);
      return new Response(null, { status: 204 });
    }
    return failure(404, "not_found", `unmocked ${method} ${p}`);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

const calls = (fn: Fetch, method: string, path: string) =>
  fn.mock.calls
    .filter(
      ([u, i]) =>
        new URL(String(u), "http://x").pathname === path &&
        ((i as RequestInit | undefined)?.method ?? "GET") === method,
    )
    .map(([, i]) =>
      JSON.parse(String((i as RequestInit | undefined)?.body ?? "null")),
    );
const paths = (fn: Fetch) =>
  fn.mock.calls.map(([u]) => new URL(String(u), "http://x").pathname);

let current: ServicePrincipalsSearch = {};
function Harness({ me, start }: { me: Me; start: ServicePrincipalsSearch }) {
  const [search, setSearch] = useState<ServicePrincipalsSearch>(start);
  current = search;
  return (
    <AuthProvider me={me}>
      <ServicePrincipals
        search={search}
        listHref="/dashboard/access/service-principals"
        onSearchChange={(patch) => setSearch((prev) => ({ ...prev, ...patch }))}
      />
    </AuthProvider>
  );
}

function renderPage(me: Me = admin, start: ServicePrincipalsSearch = {}) {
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

beforeEach(() => {
  current = {};
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
      takeRecords() {
        return [];
      }
    },
  );
});
afterEach(() => {
  vi.unstubAllGlobals();
  toast.clear();
});

const table = () => screen.findByRole("table", { name: "Service principals" });
const rowOf = async (name: string) => {
  const t = await table();
  await within(t).findByText(name);
  return within(t).getByText(name).closest("[role=row]") as HTMLElement;
};
type U = ReturnType<typeof renderPage>["user"];
const openMenu = async (u: U, name: string, item: string | RegExp) => {
  const row = await rowOf(name);
  await u.click(
    within(row).getByRole("button", { name: `Actions for ${name}` }),
  );
  return screen.findByRole("menuitem", { name: item });
};

describe("Service principals: list", () => {
  it("lists each principal with its role and status", async () => {
    stub(world());
    renderPage();
    const release = await rowOf("release");
    expect(within(release).getByText("Publisher")).toBeInTheDocument();
    expect(within(release).getByText("Active")).toBeInTheDocument();
    expect(
      within(release).getByText("Publishes from main"),
    ).toBeInTheDocument();
    const nightly = await rowOf("nightly");
    expect(within(nightly).getByText("Reader")).toBeInTheDocument();
    expect(within(nightly).getByText("Turned off")).toBeInTheDocument();
  });

  it("shows each principal's live tokens from the server's token_count", async () => {
    const fn = stub(world({ tokenCounts: { sp1: 1234, sp2: 0 } }));
    renderPage();
    expect(
      within(await table()).getByRole("columnheader", { name: "Tokens" }),
    ).toBeInTheDocument();
    expect(
      within(await rowOf("release")).getByText("1,234"),
    ).toBeInTheDocument();
    expect(within(await rowOf("nightly")).getByText("0")).toBeInTheDocument();
    // The count is the server's: no principal's tokens are read for the list.
    expect(paths(fn).filter((p) => p.endsWith("/tokens"))).toEqual([]);
    expect(document.title).toBe("Service principals | kurra");
  });

  it("lets every column sort from its header", async () => {
    stub(world());
    renderPage();
    await rowOf("release");
    expectEveryColumnSortable(await table());
  });

  it("sorts by the name header and reverses on a second click", async () => {
    stub(world());
    const { user: u } = renderPage();
    const t = await table();
    await rowOf("release");
    const order = () =>
      within(t)
        .getAllByRole("row")
        .slice(1)
        .map((r) => /release|nightly/.exec(r.textContent ?? "")?.[0]);
    expect(order()).toEqual(["release", "nightly"]);
    const header = within(t).getByRole("button", { name: /^Name/ });
    await u.click(header);
    expect(order()).toEqual(["nightly", "release"]);
    await u.click(header);
    expect(order()).toEqual(["release", "nightly"]);
  });

  it("has no axe violations", async () => {
    stub(world());
    const { container } = renderPage();
    await rowOf("release");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("offers Create in the empty state", async () => {
    stub(world({ principals: [] }));
    renderPage();
    expect(
      await screen.findByText("No service principals yet"),
    ).toBeInTheDocument();
    expect(
      screen.getAllByRole("button", { name: "Create service principal" })
        .length,
    ).toBeGreaterThan(0);
  });

  it("says when the deployment keeps no service principals (501)", async () => {
    stub(world({ listStatus: 501 }));
    renderPage();
    expect(
      await screen.findByText("Service principals aren’t available"),
    ).toBeInTheDocument();
  });
});

describe("Service principals: gates", () => {
  it("without service_principals:read: the no-access state, and no service principal calls", async () => {
    const fn = stub(world());
    renderPage(reader);
    expect(
      await screen.findByRole("heading", {
        name: "You need access to view service principals",
      }),
    ).toBeInTheDocument();
    expect(paths(fn).filter((p) => p.includes("service-principals"))).toEqual(
      [],
    );
  });

  it("an auditor reads the list; Create, Edit, Turn off and Delete are unavailable with the reason", async () => {
    stub(world());
    const { user: u } = renderPage(auditor);
    await rowOf("release");
    expect(
      screen.getByRole("button", { name: /^Create service principal/ }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(
      screen.getAllByText(/service_principals:write permission/).length,
    ).toBeGreaterThan(0);
    const edit = await openMenu(u, "release", "Edit");
    expect(edit).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByRole("menuitem", { name: /^Turn off/ })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
    expect(
      screen.getByRole("menuitem", { name: /^Delete service principal/ }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("an auditor's principal page: Create token unavailable, Revoke unavailable", async () => {
    stub(world());
    renderPage(auditor, { principal: "sp1" });
    await screen.findByRole("heading", { level: 1, name: "release" });
    const tokens = await screen.findByRole("table", {
      name: "Tokens of release",
    });
    await within(tokens).findByText("ci");
    expect(
      screen.getByRole("button", { name: /^Create token/ }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(
      within(tokens).getByRole("button", { name: /^Revoke token ci/ }),
    ).toHaveAttribute("aria-disabled", "true");
  });
});

describe("Service principals: create", () => {
  const dialog = () =>
    screen.findByRole("dialog", { name: "Create service principal" });

  it("offers publisher, reader and custom roles of registry permissions only; one you don't fully hold is unavailable", async () => {
    stub(world());
    renderPage(admin, { create: true });
    const d = await dialog();
    const roles = await within(d).findByRole("radiogroup", { name: "Role" });
    await waitFor(() =>
      expect(within(roles).getAllByRole("radio")).toHaveLength(4),
    );
    expect(
      within(roles).getByRole("radio", { name: "Publisher" }),
    ).toBeInTheDocument();
    expect(
      within(roles).getByRole("radio", { name: "Reader" }),
    ).toBeInTheDocument();
    expect(
      within(roles).getByRole("radio", { name: "npm-only" }),
    ).toBeInTheDocument();
    // Admin and a custom role with a tenant permission can't limit a principal.
    expect(within(roles).queryByRole("radio", { name: "Admin" })).toBeNull();
    expect(within(roles).queryByRole("radio", { name: "mixed" })).toBeNull();
    // The caller lacks oci:publish, which this role grants; publisher grants it too.
    expect(
      within(roles).getByRole("radio", { name: "oci-pusher" }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(
      within(roles).getByRole("radio", { name: "Publisher" }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(
      within(roles).getByRole("radio", { name: "Reader" }),
    ).not.toHaveAttribute("aria-disabled");
  });

  it("asks for a name and a role before sending anything", async () => {
    const fn = stub(world());
    const { user: u } = renderPage(admin, { create: true });
    const d = await dialog();
    await u.click(
      within(d).getByRole("button", { name: "Create service principal" }),
    );
    expect(
      (await within(d).findAllByText("Enter a name.")).length,
    ).toBeGreaterThan(0);
    expect(within(d).getAllByText("Choose a role.").length).toBeGreaterThan(0);
    expect(calls(fn, "POST", BASE)).toEqual([]);
  });

  it("creates one and opens its page", async () => {
    const fn = stub(world());
    const { user: u } = renderPage(admin, { create: true });
    const d = await dialog();
    await u.type(within(d).getByRole("textbox", { name: /^Name/ }), " deploy ");
    await u.click(await within(d).findByRole("radio", { name: "Reader" }));
    await u.click(
      within(d).getByRole("button", { name: "Create service principal" }),
    );
    await waitFor(() =>
      expect(calls(fn, "POST", BASE)).toEqual([
        { name: "deploy", role: "reader" },
      ]),
    );
    expect(
      await screen.findByText("Service principal deploy created"),
    ).toBeInTheDocument();
    expect(
      await screen.findByRole("heading", { level: 1, name: "deploy" }),
    ).toBeInTheDocument();
    expect(current.principal).toBe("sp3");
  });

  it("puts a refused role (422) on the role field", async () => {
    stub(
      world({
        createError: () =>
          failure(422, "validation_error", "role must be publisher", [
            { field: "role", message: "must be publisher, reader or ..." },
          ]),
      }),
    );
    const { user: u } = renderPage(admin, { create: true });
    const d = await dialog();
    await u.type(within(d).getByRole("textbox", { name: /^Name/ }), "x");
    await u.click(await within(d).findByRole("radio", { name: "Reader" }));
    await u.click(
      within(d).getByRole("button", { name: "Create service principal" }),
    );
    expect(
      (
        await within(d).findAllByText(
          /This role can’t limit a service principal/,
        )
      ).length,
    ).toBeGreaterThan(0);
  });

  it("names the permissions of a refused role (403 escalation)", async () => {
    stub(
      world({
        createError: () =>
          failure(403, "permission_escalation", "escalation", [
            { field: "permissions", message: "oci:publish" },
          ]),
      }),
    );
    const { user: u } = renderPage(admin, { create: true });
    const d = await dialog();
    await u.type(within(d).getByRole("textbox", { name: /^Name/ }), "x");
    await u.click(await within(d).findByRole("radio", { name: "Reader" }));
    await u.click(
      within(d).getByRole("button", { name: "Create service principal" }),
    );
    expect(
      (await within(d).findAllByText(/whose permissions you hold yourself/))
        .length,
    ).toBeGreaterThan(0);
    expect(
      within(d)
        .getAllByText("oci:publish")
        .some((el) => el.tagName === "CODE"),
    ).toBe(true);
  });

  it("puts a taken name (409) on the name field", async () => {
    stub(
      world({
        createError: () =>
          failure(409, "conflict", "name taken", [
            { field: "name", message: "is already used" },
          ]),
      }),
    );
    const { user: u } = renderPage(admin, { create: true });
    const d = await dialog();
    await u.type(within(d).getByRole("textbox", { name: /^Name/ }), "release");
    await u.click(await within(d).findByRole("radio", { name: "Reader" }));
    await u.click(
      within(d).getByRole("button", { name: "Create service principal" }),
    );
    expect(
      (
        await within(d).findAllByText(
          /Another service principal in this tenant/,
        )
      ).length,
    ).toBeGreaterThan(0);
  });
});

describe("Service principals: edit, turn off and on, delete", () => {
  it("edits from the row menu and sends only what changed", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    await u.click(await openMenu(u, "nightly", "Edit"));
    const d = await screen.findByRole("dialog", { name: "Edit nightly" });
    expect(within(d).getByText("Current role: Reader.")).toBeInTheDocument();
    await u.click(await within(d).findByRole("radio", { name: "npm-only" }));
    await u.click(within(d).getByRole("button", { name: "Save changes" }));
    await waitFor(() =>
      expect(calls(fn, "PATCH", `${BASE}/sp2`)).toEqual([{ role: "npm-only" }]),
    );
    expect(
      await screen.findByText("Changes to nightly saved"),
    ).toBeInTheDocument();
  });

  it("turns a principal off after a one-click confirmation", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    await u.click(await openMenu(u, "release", "Turn off"));
    const d = await screen.findByRole("alertdialog");
    expect(d).toHaveTextContent(
      "Every token of release stops working until you turn it on again.",
    );
    await u.click(within(d).getByRole("button", { name: "Turn off" }));
    await waitFor(() =>
      expect(calls(fn, "PATCH", `${BASE}/sp1`)).toEqual([{ disabled: true }]),
    );
    expect(
      await screen.findByText("Service principal release turned off"),
    ).toBeInTheDocument();
  });

  it("turns a principal on after a confirmation", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    await u.click(await openMenu(u, "nightly", "Turn on"));
    const d = await screen.findByRole("dialog", { name: "Turn on nightly?" });
    await u.click(within(d).getByRole("button", { name: "Turn on" }));
    await waitFor(() =>
      expect(calls(fn, "PATCH", `${BASE}/sp2`)).toEqual([{ disabled: false }]),
    );
    expect(
      await screen.findByText("Service principal nightly turned on"),
    ).toBeInTheDocument();
  });

  it("deletes after typing the name, saying its tokens are revoked", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    await u.click(await openMenu(u, "release", "Delete service principal"));
    const d = await screen.findByRole("alertdialog");
    expect(d).toHaveTextContent(
      "Deleting release permanently revokes all of its tokens. You can’t undo this.",
    );
    await u.type(within(d).getByRole("textbox"), "release");
    await u.click(
      within(d).getByRole("button", { name: "Delete service principal" }),
    );
    await waitFor(() =>
      expect(paths(fn).filter((p) => p === `${BASE}/sp1`)).toContain(
        `${BASE}/sp1`,
      ),
    );
    await waitFor(() =>
      expect(
        fn.mock.calls.some(
          ([url, init]) =>
            new URL(String(url), "http://x").pathname === `${BASE}/sp1` &&
            (init as RequestInit | undefined)?.method === "DELETE",
        ),
      ).toBe(true),
    );
    expect(
      await screen.findByText("Service principal release deleted"),
    ).toBeInTheDocument();
  });
});

describe("Service principals: detail and tokens", () => {
  it("opens from the list and shows its facts and tokens", async () => {
    stub(world());
    const { user: u } = renderPage();
    const row = await rowOf("release");
    await u.click(within(row).getByRole("link", { name: "release" }));
    expect(
      await screen.findByRole("heading", { level: 1, name: "release" }),
    ).toBeInTheDocument();
    expect(current.principal).toBe("sp1");
    const tokens = await screen.findByRole("table", {
      name: "Tokens of release",
    });
    expect(await within(tokens).findByText("ci")).toBeInTheDocument();
    expect(
      within(tokens).getByText("1 permission on all registries"),
    ).toBeInTheDocument();
    expect(screen.getByText("1 token")).toBeInTheDocument();
    expect(document.title).toBe("release | Service principals | kurra");
  });

  it("lets every column of the tokens sort from its header", async () => {
    stub(world());
    renderPage(admin, { principal: "sp1" });
    const tokens = await screen.findByRole("table", {
      name: "Tokens of release",
    });
    await within(tokens).findByText("ci");
    expectEveryColumnSortable(tokens);
  });

  it("sorts the tokens by name and reverses on a second click", async () => {
    stub(
      world({
        tokens: { sp1: [token("k1", "ci"), token("k2", "alpha")], sp2: [] },
      }),
    );
    const { user: u } = renderPage(admin, { principal: "sp1" });
    const tokens = await screen.findByRole("table", {
      name: "Tokens of release",
    });
    await within(tokens).findByText("ci");
    const order = () =>
      within(tokens)
        .getAllByRole("row")
        .slice(1)
        .map((r) => /alpha|ci/.exec(r.textContent ?? "")?.[0]);
    expect(order()).toEqual(["ci", "alpha"]);
    const header = within(tokens).getByRole("button", { name: /^Name/ });
    await u.click(header);
    expect(order()).toEqual(["alpha", "ci"]);
    await u.click(header);
    expect(order()).toEqual(["ci", "alpha"]);
  });

  it("states the server's token count in the facts, not the loaded rows", async () => {
    stub(world({ tokenCounts: { sp1: 120 } }));
    renderPage(admin, { principal: "sp1" });
    const tokens = await screen.findByRole("table", {
      name: "Tokens of release",
    });
    await within(tokens).findByText("ci");
    expect(screen.getByText("120 tokens")).toBeInTheDocument();
    expect(screen.queryByText("1 token")).not.toBeInTheDocument();
  });

  it("goes back to the list from the breadcrumb", async () => {
    stub(world());
    const { user: u } = renderPage(admin, { principal: "sp1" });
    await screen.findByRole("heading", { level: 1, name: "release" });
    await u.click(screen.getByRole("link", { name: "Service principals" }));
    expect(await rowOf("nightly")).toBeInTheDocument();
    expect(current.principal).toBeUndefined();
  });

  it("a turned off principal: a notice with Turn on, and Create token unavailable with the reason", async () => {
    stub(world());
    renderPage(admin, { principal: "sp2" });
    await screen.findByRole("heading", { level: 1, name: "nightly" });
    expect(
      screen.getByText(
        "This service principal is turned off. None of its tokens work until it’s turned on again.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /^Create token/ }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(
      screen.getAllByText(
        "Turn on the service principal before creating a token.",
      ).length,
    ).toBeGreaterThan(0);
  });

  it("says when a linked principal doesn't exist", async () => {
    stub(world());
    renderPage(admin, { principal: "gone" });
    expect(
      await screen.findByText("That service principal doesn’t exist"),
    ).toBeInTheDocument();
  });

  it("expands a token row to show its permissions by group and its registries by name", async () => {
    stub(
      world({
        tokens: {
          sp1: [
            token("k1", "ci", {
              scope: {
                permissions: ["npm:publish", "npm:pull"],
                registry_scope: "selected",
                registry_ids: ["reg-npm", "reg-gone"],
              },
            }),
          ],
          sp2: [],
        },
      }),
    );
    const { user: u } = renderPage(admin, { principal: "sp1" });
    const tokens = await screen.findByRole("table", {
      name: "Tokens of release",
    });
    await within(tokens).findByText("ci");
    expect(
      within(tokens).getByText("2 permissions on 2 registries"),
    ).toBeInTheDocument();
    expect(within(tokens).queryByText("npm:publish")).toBeNull();
    await u.click(
      within(tokens).getByRole("button", { name: "Show details for ci" }),
    );
    expect(await within(tokens).findByText("npm-public")).toBeInTheDocument();
    expect(within(tokens).getByText("reg-gone")).toBeInTheDocument();
    expect(
      within(tokens).getByText(/Deleted or not visible to you/),
    ).toBeInTheDocument();
    expect(within(tokens).getByText("npm:publish")).toBeInTheDocument();
    expect(within(tokens).getByText("npm:pull")).toBeInTheDocument();
    // A found registry links to its page; a missing one stays plain text.
    expect(
      within(tokens).getByRole("link", { name: "npm-public" }),
    ).toHaveAttribute("href", "/dashboard/registry/mirrors?mirror=reg-npm");
    expect(within(tokens).queryByRole("link", { name: "reg-gone" })).toBeNull();
    // Each permission key is one pill in a list named by its group.
    const pull = within(tokens).getByRole("list", { name: "Pull packages" });
    expect(
      within(pull)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual(["npm:pull"]);
    expect(within(pull).queryByRole("button")).toBeNull();
    const publish = within(tokens).getByRole("list", {
      name: "Publish packages",
    });
    expect(
      within(publish)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual(["npm:publish"]);
  });

  it("links the role to the Roles page by id", async () => {
    stub(world());
    renderPage(admin, { principal: "sp1" });
    await screen.findByRole("heading", { level: 1, name: "release" });
    const link = await screen.findByRole("link", { name: "Publisher" });
    expect(link).toHaveAttribute(
      "href",
      "/dashboard/access/rbac/roles?role=r-publisher",
    );
  });

  it("leaves the role as text without roles:read", async () => {
    stub(world());
    renderPage(
      {
        ...admin,
        permissions: admin.permissions.filter((p) => p !== "roles:read"),
      },
      { principal: "sp1" },
    );
    await screen.findByRole("heading", { level: 1, name: "release" });
    expect(screen.getByText("Publisher")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Publisher" })).toBeNull();
  });

  it.each([
    ["with a token", "sp1", "release"],
    ["without a token", "sp2", "nightly"],
  ])(
    "keeps Edit in the header and Create token in the Tokens section, %s",
    async (_label, id, name) => {
      stub(world());
      renderPage(admin, { principal: id });
      await screen.findByRole("heading", { level: 1, name });
      const header = document.querySelector(
        '[data-slot="page-header"]',
      ) as HTMLElement;
      expect(
        within(header).getByRole("button", { name: "Edit" }),
      ).toBeInTheDocument();
      expect(
        within(header).queryByRole("button", { name: /Create token/ }),
      ).toBeNull();
      const section = document.querySelector(
        '[data-slot="account-section-header"]',
      ) as HTMLElement;
      expect(
        within(section).getByRole("button", { name: /Create token/ }),
      ).toBeInTheDocument();
    },
  );

  it("says an unrestricted token reaches every registry when expanded", async () => {
    stub(world());
    const { user: u } = renderPage(admin, { principal: "sp1" });
    const tokens = await screen.findByRole("table", {
      name: "Tokens of release",
    });
    await within(tokens).findByText("ci");
    await u.click(
      within(tokens).getByRole("button", { name: "Show details for ci" }),
    );
    expect(
      await within(tokens).findByText(
        "Every registry in this tenant, including ones created later",
      ),
    ).toBeInTheDocument();
  });

  it("revokes a token after a confirmation", async () => {
    const fn = stub(world());
    const { user: u } = renderPage(admin, { principal: "sp1" });
    const tokens = await screen.findByRole("table", {
      name: "Tokens of release",
    });
    await within(tokens).findByText("ci");
    expect(screen.getByText("1 token")).toBeInTheDocument();
    await u.click(
      within(tokens).getByRole("button", { name: "Revoke token ci" }),
    );
    const d = await screen.findByRole("alertdialog");
    expect(d).toHaveTextContent(
      "Revoking ci permanently stops it from working. You can’t undo this.",
    );
    await u.click(within(d).getByRole("button", { name: "Revoke token" }));
    await waitFor(() =>
      expect(
        fn.mock.calls.some(
          ([url, init]) =>
            new URL(String(url), "http://x").pathname ===
              `${BASE}/sp1/tokens/k1` &&
            (init as RequestInit | undefined)?.method === "DELETE",
        ),
      ).toBe(true),
    );
    expect(await screen.findByText("Token ci revoked")).toBeInTheDocument();
    // The principal is read again, so its count follows the revoke.
    expect(await screen.findByText("0 tokens")).toBeInTheDocument();
  });
});

describe("Service principals: create token", () => {
  const perm = (key: string) => screen.queryByRole("checkbox", { name: key });
  async function openMint(w: World = world(), me: Me = admin) {
    const fn = stub(w);
    const utils = renderPage(me, { principal: "sp1", form: "token" });
    await screen.findByRole("heading", {
      level: 1,
      name: "Create token for release",
    });
    await screen.findByRole("checkbox", { name: /npm:pull/ });
    return { ...utils, fn };
  }
  const submit = () => screen.getByRole("button", { name: "Create token" });
  const nameBox = () => screen.getByRole("textbox", { name: /^name/i });

  it("offers only registry permissions within the principal's role that you hold", async () => {
    await openMint();
    expect(perm("npm:pull")).toBeInTheDocument();
    expect(perm("npm:publish")).toBeInTheDocument();
    expect(perm("oci:pull")).toBeInTheDocument();
    // In the role, but not held.
    expect(perm("oci:publish")).toBeNull();
    // Held, but not a registry permission.
    expect(perm("artifacts:read")).toBeNull();
    expect(perm("users:read")).toBeNull();
    // A registry permission outside the role.
    expect(perm("npm:delete")).toBeNull();
    expect(document.title).toBe("Create token for release | kurra");
  });

  it("adds the role's publish permissions when Start from changes to publish", async () => {
    const { user: u } = await openMint();
    expect(perm("npm:pull")).toBeChecked();
    expect(perm("npm:publish")).not.toBeChecked();
    await u.click(screen.getByRole("combobox", { name: "Start from" }));
    await u.click(
      await screen.findByRole("option", { name: "Install, pull, and publish" }),
    );
    expect(perm("npm:publish")).toBeChecked();
    expect(perm("npm:pull")).toBeChecked();
  });

  it("turns the publish starting point off, with the reason, for a reader-bounded principal", async () => {
    const w = world();
    w.principals.push(principal("sp3", "mirror-sync", "reader"));
    w.tokens.sp3 = [];
    stub(w);
    const { user: u } = renderPage(admin, { principal: "sp3", form: "token" });
    await screen.findByRole("checkbox", { name: /npm:pull/ });
    expect(perm("npm:publish")).toBeNull();
    expect(screen.getByText(/role allows no publishing/)).toBeInTheDocument();
    await u.click(screen.getByRole("combobox", { name: "Start from" }));
    expect(
      await screen.findByRole("option", { name: "Install, pull, and publish" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("creates the token, says registry_scope out loud, and shows the secret once", async () => {
    const { user: u, fn } = await openMint();
    await u.type(nameBox(), "release pipeline");
    await u.click(submit());
    const reveal = await screen.findByRole("group", { name: "Token created" });
    expect(calls(fn, "POST", `${BASE}/sp1/tokens`)).toEqual([
      {
        name: "release pipeline",
        permissions: ["npm:pull", "oci:pull"],
        registry_scope: "all",
        expires_in_days: 90,
      },
    ]);
    // Back on the principal's page, the secret in its own dialog and not in the DOM while masked.
    expect(current.form).toBeUndefined();
    expect(reveal.textContent).not.toContain(SECRET);
    const dialog = screen.getByRole("dialog");
    await u.click(within(dialog).getByRole("checkbox"));
    await waitFor(() =>
      expect(
        within(dialog).getByRole("button", { name: "Done" }),
      ).not.toHaveAttribute("aria-disabled", "true"),
    );
    await u.click(within(dialog).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.body.textContent).not.toContain(SECRET);
    expect(
      await screen.findByRole("table", { name: "Tokens of release" }),
    ).toBeInTheDocument();
    // The principal is read again after the mint: its count includes the new token.
    expect(await screen.findByText("2 tokens")).toBeInTheDocument();
  });

  it("explains a permission outside the principal's role (422), naming it", async () => {
    const { user: u } = await openMint(
      world({
        mintError: () =>
          failure(
            422,
            "validation_error",
            "the service principal's role does not grant every requested permission",
            [
              {
                field: "permissions",
                message:
                  "npm:pull is not granted by the service principal's role",
              },
            ],
          ),
      }),
    );
    await u.type(nameBox(), "ci");
    await u.click(submit());
    expect(
      (await screen.findAllByText("Outside the service principal’s role"))
        .length,
    ).toBeGreaterThan(0);
    expect(
      screen.getAllByText("npm:pull").some((el) => el.tagName === "CODE"),
    ).toBe(true);
    // The page and the choices stay.
    expect(nameBox()).toHaveValue("ci");
  });

  it("explains a turned off principal (409)", async () => {
    const { user: u } = await openMint(
      world({
        mintError: () =>
          failure(409, "conflict", "the service principal is disabled"),
      }),
    );
    await u.type(nameBox(), "ci");
    await u.click(submit());
    expect(
      (
        await screen.findAllByText(
          "This service principal is turned off. Turn it on, then create the token.",
        )
      ).length,
    ).toBeGreaterThan(0);
  });

  it("names permissions you don't hold (403 escalation), as the personal token form does", async () => {
    const { user: u } = await openMint(
      world({
        mintError: () =>
          failure(403, "permission_escalation", "escalation", [
            { field: "permissions", message: "npm:publish" },
          ]),
      }),
    );
    await u.type(nameBox(), "ci");
    await u.click(submit());
    expect(
      await screen.findByText("Can't create this token"),
    ).toBeInTheDocument();
  });

  it("is not offered for a turned off principal", async () => {
    const fn = stub(world());
    renderPage(admin, { principal: "sp2", form: "token" });
    expect(
      await screen.findByText("This service principal is turned off"),
    ).toBeInTheDocument();
    expect(paths(fn)).not.toContain("/api/v1/permissions");
  });

  it("without service_principals:write explains instead of drawing the form", async () => {
    const fn = stub(world());
    renderPage(auditor, { principal: "sp1", form: "token" });
    expect(
      await screen.findByText("You can’t create tokens for service principals"),
    ).toBeInTheDocument();
    expect(paths(fn)).not.toContain("/api/v1/permissions");
  });
});
