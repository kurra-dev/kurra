import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { axe, renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { OrgMember } from "../../lib/types-activity";
import type { OrgMembership } from "../../lib/types-org-members";
import { OrgMembers } from "./org-members";
import type { OrgMembersSearch } from "./org-members-state";

const AT = "2026-09-01T10:00:00Z";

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

// The organization keys of each organization role.
const VIEWER_KEYS = [
  "organizations:read",
  "org_tenants:read",
  "org_settings:read",
  "entitlements:read",
];
const AUDITOR_KEYS = [...VIEWER_KEYS, "org_memberships:read", "org_audit:read"];
const OWNER_KEYS = [
  ...AUDITOR_KEYS,
  "org_memberships:write",
  "org_settings:write",
  "org_tenants:write",
];

const owner: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["users:read", ...OWNER_KEYS],
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};
const auditor: Me = { ...owner, permissions: AUDITOR_KEYS };
const viewer: Me = { ...owner, permissions: VIEWER_KEYS };
const tenantAdmin: Me = {
  ...owner,
  permissions: ["users:read", "users:write", "roles:read"],
};

const person = (
  email: string,
  userId: string,
  tenant = "platform-team",
): OrgMember => ({
  email,
  tenants: [
    { tenant_id: "t1", tenant_name: tenant, user_id: userId, role: "admin" },
  ],
});
const membership = (
  user_id: string,
  role: OrgMembership["role"],
): OrgMembership => ({ user_id, role, organization_id: "o1", created_at: AT });

interface World {
  people: OrgMember[];
  memberships: OrgMembership[];
  advancedRbac: boolean;
  listStatus?: number;
  postError?: () => Response;
  deleteError?: () => Response;
}
const world = (over: Partial<World> = {}): World => ({
  people: [
    person("ada@acme.test", "u1"),
    person("bob@acme.test", "u2"),
    person("cy@acme.test", "u3", "data-eng"),
    person("dee@acme.test", "u4"),
  ],
  memberships: [membership("u1", "owner"), membership("u2", "auditor")],
  advancedRbac: true,
  ...over,
});

type Fetch = ReturnType<typeof stub>;
function stub(w: World) {
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const p = new URL(input, "http://x").pathname;
    const method = init?.method ?? "GET";
    const body = () => JSON.parse(String(init?.body ?? "{}"));
    if (p === "/api/v1/organizations/o1/entitlements")
      return json({ advanced_rbac: w.advancedRbac });
    if (p === "/api/v1/organizations/o1/roles")
      return json({
        data: [
          { role: "owner", permissions: OWNER_KEYS, licensed: true },
          {
            role: "auditor",
            permissions: AUDITOR_KEYS,
            licensed: w.advancedRbac,
          },
          {
            role: "viewer",
            permissions: VIEWER_KEYS,
            licensed: w.advancedRbac,
          },
        ],
      });
    if (p === "/api/v1/permissions")
      return json({
        data: [
          {
            key: "organizations:read",
            description: "Read the organization's record",
            scope: "org",
            verb_class: "read",
            registry_scoped: false,
          },
          {
            key: "org_audit:read",
            description: "Read the organization's activity",
            scope: "org",
            verb_class: "read",
            registry_scoped: false,
          },
        ],
      });
    if (p === "/api/v1/organizations/o1/members")
      return json({ data: w.people });
    if (p === "/api/v1/organizations/o1/memberships") {
      if (method === "POST") {
        if (w.postError) return w.postError();
        const b = body();
        const existing = w.memberships.find((m) => m.user_id === b.user_id);
        const next = membership(b.user_id, b.role);
        w.memberships = [
          ...w.memberships.filter((m) => m.user_id !== b.user_id),
          next,
        ];
        return json(next, existing ? 200 : 201);
      }
      if (w.listStatus) return failure(w.listStatus, "forbidden", "forbidden");
      return json({ data: w.memberships });
    }
    const one = /^\/api\/v1\/organizations\/o1\/memberships\/([^/]+)$/.exec(p);
    if (one && method === "DELETE") {
      if (w.deleteError) return w.deleteError();
      w.memberships = w.memberships.filter((m) => m.user_id !== one[1]);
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

function Harness({ me, start }: { me: Me; start: OrgMembersSearch }) {
  const [search, setSearch] = useState<OrgMembersSearch>(start);
  return (
    <AuthProvider me={me}>
      <OrgMembers
        search={search}
        onSearchChange={(patch) => setSearch((prev) => ({ ...prev, ...patch }))}
      />
    </AuthProvider>
  );
}

function renderPage(me: Me = owner, start: OrgMembersSearch = {}) {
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
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
});
afterEach(() => {
  vi.unstubAllGlobals();
});

const table = () =>
  screen.findByRole("table", { name: "Organization members" });
const rowOf = async (text: string) => {
  const t = await table();
  await within(t).findByText(text);
  return within(t).getByText(text).closest("[role=row]") as HTMLElement;
};
type U = ReturnType<typeof renderPage>["user"];
const openMenu = async (u: U, who: string, item: string) => {
  const row = await rowOf(who);
  await u.click(
    within(row).getByRole("button", { name: `Actions for ${who}` }),
  );
  return screen.findByRole("menuitem", { name: item });
};

describe("Organization members: list", () => {
  it("lists who holds which organization role, by email, owners first, with your own row marked", async () => {
    stub(world());
    renderPage();
    const ada = await rowOf("ada@acme.test");
    expect(within(ada).getByText("Owner")).toBeInTheDocument();
    expect(within(ada).getByText("You")).toBeInTheDocument();
    const bob = await rowOf("bob@acme.test");
    expect(within(bob).getByText("Auditor")).toBeInTheDocument();
    // People without an organization role are not rows.
    expect(screen.queryByText("cy@acme.test")).toBeNull();
    expect(document.title).toBe("Organization members | Kurra");
  });

  it("narrows the list by search text, and says when nobody matches", async () => {
    stub(world());
    const { user } = renderPage();
    await rowOf("ada@acme.test");
    const box = screen.getByRole("searchbox", {
      name: "Search organization members",
    });
    await user.type(box, "auditor");
    await waitFor(() => expect(screen.queryByText("ada@acme.test")).toBeNull());
    expect(await rowOf("bob@acme.test")).toBeTruthy();
    await user.clear(box);
    await user.type(box, "nobody-here");
    expect(await screen.findByText("No matching members")).toBeInTheDocument();
  });

  it("shows user ids when the list of people can't be read, and says so", async () => {
    stub(world({ people: [] }));
    renderPage({
      ...owner,
      permissions: owner.permissions.filter((p) => p !== "org_tenants:read"),
    });
    await rowOf("u1");
    expect(
      screen.getAllByText(/Names couldn't be loaded/).length,
    ).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: /^Grant role/ })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
  });

  it("lets every column sort from its header", async () => {
    stub(world());
    renderPage();
    await rowOf("ada@acme.test");
    expectEveryColumnSortable(await table());
  });

  it("sorts by the role header, owner first, and reverses on a second click", async () => {
    stub(world());
    const { user: u } = renderPage();
    const t = await table();
    await rowOf("ada@acme.test");
    const order = () =>
      within(t)
        .getAllByRole("row")
        .slice(1)
        .map((r) => /ada@|bob@/.exec(r.textContent ?? "")?.[0]);
    const header = within(t).getByRole("button", {
      name: /^Organization role/,
    });
    await u.click(header);
    expect(order()).toEqual(["ada@", "bob@"]);
    await u.click(header);
    expect(order()).toEqual(["bob@", "ada@"]);
  });

  it("has no axe violations", async () => {
    stub(world());
    const { container } = renderPage();
    await rowOf("ada@acme.test");
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Organization members: gates", () => {
  it("a tenant admin without an organization role: the no-access state, and no organization calls", async () => {
    const fn = stub(world());
    renderPage(tenantAdmin);
    expect(
      await screen.findByRole("heading", {
        name: "You need access to view organization members",
      }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/Organization access comes from an organization role/),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Grant role" })).toBeNull();
    expect(paths(fn).filter((p) => p.includes("/organizations/"))).toEqual([]);
  });

  it("a viewer (no org_memberships:read) gets the same no-access state", async () => {
    const fn = stub(world());
    renderPage(viewer);
    await screen.findByRole("heading", {
      name: "You need access to view organization members",
    });
    expect(paths(fn)).not.toContain("/api/v1/organizations/o1/memberships");
  });

  it("an API 403 shows the no-access state too", async () => {
    stub(world({ listStatus: 403 }));
    renderPage();
    expect(
      await screen.findByRole("heading", {
        name: "You need access to view organization members",
      }),
    ).toBeInTheDocument();
  });

  it("an auditor reads the list; Grant, Change role and Remove are unavailable with the reason", async () => {
    stub(world());
    const { user: u } = renderPage(auditor);
    await rowOf("bob@acme.test");
    const grant = screen.getByRole("button", { name: /^Grant role/ });
    expect(grant).toHaveAttribute("aria-disabled", "true");
    const change = await openMenu(u, "bob@acme.test", "Change role");
    expect(change).toHaveAttribute("aria-disabled", "true");
    expect(
      screen.getAllByText(/org_memberships:write permission/).length,
    ).toBeGreaterThan(0);
  });
});

describe("Organization members: grant", () => {
  it("grants a role to a person without one: the picker lists only them, and the role defaults to Viewer", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    await rowOf("ada@acme.test");
    await u.click(screen.getByRole("button", { name: "Grant role" }));
    const dialog = await screen.findByRole("dialog", {
      name: "Grant organization role",
    });
    expect(within(dialog).getByRole("radio", { name: "Viewer" })).toBeChecked();
    const people = await within(dialog).findByRole("radiogroup", {
      name: "Person",
    });
    // Only the people without an organization role: not ada (owner) or bob (auditor).
    expect(within(people).getAllByRole("radio")).toHaveLength(2);
    expect(
      within(people).getByRole("radio", { name: "dee@acme.test" }),
    ).toBeInTheDocument();
    await u.click(within(people).getByRole("radio", { name: "cy@acme.test" }));
    await u.click(within(dialog).getByRole("radio", { name: "Auditor" }));
    await u.click(within(dialog).getByRole("button", { name: "Grant role" }));
    await waitFor(() =>
      expect(calls(fn, "POST", "/api/v1/organizations/o1/memberships")).toEqual(
        [{ user_id: "u3", role: "auditor" }],
      ),
    );
    expect(
      await screen.findByText("Granted the Auditor role to cy@acme.test"),
    ).toBeInTheDocument();
    expect(await rowOf("cy@acme.test")).toBeInTheDocument();
  });

  it("uses a searchable combobox when many people can be granted a role", async () => {
    stub(
      world({
        people: Array.from({ length: 15 }, (_, i) =>
          person(`p${i}@acme.test`, `p${i}`),
        ),
        memberships: [membership("p0", "owner")],
      }),
    );
    renderPage({ ...owner, user_id: "p0" }, { grant: true });
    const dialog = await screen.findByRole("dialog", {
      name: "Grant organization role",
    });
    await waitFor(() =>
      expect(
        within(dialog).getByRole("combobox", { name: /^Person/ }).tagName,
      ).toBe("INPUT"),
    );
  });

  it("asks for a person before sending anything", async () => {
    const fn = stub(world());
    const { user: u } = renderPage(owner, { grant: true });
    const dialog = await screen.findByRole("dialog", {
      name: "Grant organization role",
    });
    await screen.findByText("ada@acme.test");
    await u.click(within(dialog).getByRole("button", { name: "Grant role" }));
    expect(
      (await within(dialog).findAllByText("Choose a person.")).length,
    ).toBeGreaterThan(0);
    expect(calls(fn, "POST", "/api/v1/organizations/o1/memberships")).toEqual(
      [],
    );
  });

  it("without advanced RBAC: auditor and viewer are unavailable with the reason in view, and no role is preselected", async () => {
    stub(world({ advancedRbac: false }));
    const { user: u } = renderPage(owner, { grant: true });
    const dialog = await screen.findByRole("dialog", {
      name: "Grant organization role",
    });
    await waitFor(() =>
      expect(
        within(dialog).getByRole("radio", { name: "Auditor" }),
      ).toHaveAttribute("aria-disabled", "true"),
    );
    expect(
      within(dialog).getByRole("radio", { name: "Viewer" }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(
      within(dialog).getByRole("radio", { name: "Owner" }),
    ).not.toHaveAttribute("aria-disabled");
    expect(
      within(dialog).getByRole("radio", { name: "Owner" }),
    ).not.toBeChecked();
    expect(
      within(dialog).getByText(
        "The auditor and viewer roles require the Enterprise plan. Owner is available on every plan.",
      ),
    ).toBeInTheDocument();
    // Picking an unavailable role does nothing.
    await u.click(within(dialog).getByRole("radio", { name: "Viewer" }));
    expect(
      within(dialog).getByRole("radio", { name: "Viewer" }),
    ).not.toBeChecked();
  });

  it("shows the server's refusal of an unlicensed role on the role field", async () => {
    stub(
      world({
        postError: () =>
          failure(403, "forbidden", "not licensed", [
            { field: "role", message: "not licensed" },
          ]),
      }),
    );
    const { user: u } = renderPage(owner, { grant: true });
    const dialog = await screen.findByRole("dialog", {
      name: "Grant organization role",
    });
    await screen.findByText("ada@acme.test");
    await u.click(
      await within(dialog).findByRole("radio", { name: "dee@acme.test" }),
    );
    await u.click(within(dialog).getByRole("button", { name: "Grant role" }));
    expect(
      (
        await within(dialog).findAllByText(
          /This role requires the Enterprise plan/,
        )
      ).length,
    ).toBeGreaterThan(0);
  });
});

describe("Organization members: change and remove", () => {
  it("changes a role from the row menu", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    await u.click(await openMenu(u, "bob@acme.test", "Change role"));
    const dialog = await screen.findByRole("dialog", {
      name: "Change organization role for bob@acme.test",
    });
    expect(
      within(dialog).getByText("Current role: Auditor."),
    ).toBeInTheDocument();
    await u.click(within(dialog).getByRole("radio", { name: "Owner" }));
    await u.click(within(dialog).getByRole("button", { name: "Change role" }));
    await waitFor(() =>
      expect(calls(fn, "POST", "/api/v1/organizations/o1/memberships")).toEqual(
        [{ user_id: "u2", role: "owner" }],
      ),
    );
    expect(
      await screen.findByText(
        "Changed the organization role of bob@acme.test to Owner",
      ),
    ).toBeInTheDocument();
  });

  it("the only owner: Change role and Remove are unavailable in the row menu, with the reason", async () => {
    stub(world());
    const { user: u } = renderPage();
    const change = await openMenu(u, "ada@acme.test", "Change role");
    expect(change).toHaveAttribute("aria-disabled", "true");
    expect(
      screen.getByRole("menuitem", { name: /^Remove role/ }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("the only owner: a linked Change role dialog says so and refuses before sending", async () => {
    const fn = stub(world());
    const { user: u } = renderPage(owner, { edit: "u1" });
    const dialog = await screen.findByRole("dialog", {
      name: "Change organization role for ada@acme.test",
    });
    expect(
      within(dialog).getAllByText(
        "ada@acme.test is the only owner of this organization. Make someone else an owner first.",
      ).length,
    ).toBeGreaterThan(0);
    await u.click(within(dialog).getByRole("radio", { name: "Auditor" }));
    await u.click(within(dialog).getByRole("button", { name: "Change role" }));
    expect(calls(fn, "POST", "/api/v1/organizations/o1/memberships")).toEqual(
      [],
    );
  });

  it("shows the last-owner 409 as a clear inline error in the change dialog", async () => {
    stub(
      world({
        memberships: [membership("u1", "owner"), membership("u2", "owner")],
        postError: () =>
          failure(409, "conflict", "cannot demote the last owner", [
            {
              field: "user_id",
              message: "is the only owner of this organization",
            },
          ]),
      }),
    );
    const { user: u } = renderPage(owner, { edit: "u2" });
    const dialog = await screen.findByRole("dialog", {
      name: "Change organization role for bob@acme.test",
    });
    await u.click(within(dialog).getByRole("radio", { name: "Viewer" }));
    await u.click(within(dialog).getByRole("button", { name: "Change role" }));
    expect(
      (
        await within(dialog).findAllByText(
          /The organization would be left without an owner/,
        )
      ).length,
    ).toBeGreaterThan(0);
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("removes a role after confirming, and keeps tenant access", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    await u.click(await openMenu(u, "bob@acme.test", "Remove role"));
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent(
      "bob@acme.test loses the Auditor organization role right away.",
    );
    expect(dialog).toHaveTextContent(
      "Their account and their roles in tenants stay as they are.",
    );
    await u.click(within(dialog).getByRole("button", { name: "Remove role" }));
    await waitFor(() =>
      expect(
        calls(fn, "DELETE", "/api/v1/organizations/o1/memberships/u2"),
      ).toHaveLength(1),
    );
    expect(
      await screen.findByText("Removed the organization role of bob@acme.test"),
    ).toBeInTheDocument();
  });

  it("shows the last-owner 409 inline in the remove confirmation", async () => {
    stub(
      world({
        memberships: [membership("u1", "owner"), membership("u2", "owner")],
        deleteError: () =>
          failure(409, "conflict", "cannot remove the last owner"),
      }),
    );
    const { user: u } = renderPage();
    await u.click(await openMenu(u, "bob@acme.test", "Remove role"));
    const dialog = await screen.findByRole("alertdialog");
    // An owner's removal is typed.
    await u.type(within(dialog).getByRole("textbox"), "bob@acme.test");
    await u.click(within(dialog).getByRole("button", { name: "Remove role" }));
    expect(
      await within(dialog).findByText(
        /The organization would be left without an owner/,
      ),
    ).toBeInTheDocument();
  });
});

describe("Organization members: organization roles", () => {
  const rolesSection = async () =>
    (await screen.findByRole("region", { name: "Organization roles" })).closest(
      "section",
    ) as HTMLElement;

  const detail = (section: HTMLElement) =>
    section.querySelector<HTMLElement>('[data-slot="org-role-detail"]')!;

  it("lists the three roles and shows the first one's detail, under a stable anchor", async () => {
    stub(world());
    renderPage();
    const section = await rolesSection();
    expect(section.id).toBe("organization-roles");
    expect(
      within(section).getByText(/built in and can't be changed/),
    ).toBeInTheDocument();
    const list = await within(section).findByRole("listbox", {
      name: "Organization roles",
    });
    const options = within(list).getAllByRole("option");
    expect(options.map((o) => o.getAttribute("data-id"))).toEqual([
      "owner",
      "auditor",
      "viewer",
    ]);
    expect(options[0]).toHaveAttribute("aria-selected", "true");
    expect(detail(section)).toHaveAttribute("data-role", "owner");
    expect(
      within(detail(section)).getByText(/Manages the organization: settings/),
    ).toBeInTheDocument();
    expect(
      within(section).queryByText("Requires the Enterprise plan."),
    ).toBeNull();
  });

  it("selecting a role shows its permissions with the catalog's descriptions", async () => {
    stub(world());
    const { user: u } = renderPage();
    const section = await rolesSection();
    await u.click(
      await within(section).findByRole("option", { name: /^Viewer/ }),
    );
    const panel = detail(section);
    expect(panel).toHaveAttribute("data-role", "viewer");
    expect(
      await within(panel).findByText("Read the organization's record"),
    ).toBeInTheDocument();
    expect(within(panel).getByText("organizations:read")).toBeInTheDocument();
    // A key the catalog doesn't describe still shows.
    expect(within(panel).getByText("org_settings:read")).toBeInTheDocument();
    expect(within(panel).queryByText("org_audit:read")).toBeNull();
  });

  it("a link to the anchor lands focus on the section", async () => {
    stub(world());
    window.location.hash = "#organization-roles";
    try {
      renderPage();
      const section = await rolesSection();
      await waitFor(() => expect(section).toHaveFocus());
    } finally {
      window.location.hash = "";
    }
  });

  it("marks the roles the plan doesn't include", async () => {
    stub(world({ advancedRbac: false }));
    renderPage();
    const section = await rolesSection();
    await within(section).findByRole("option", { name: /^Viewer/ });
    const locked = within(section)
      .getAllByText("Requires the Enterprise plan.")
      .map((b) =>
        b.closest('[data-slot="list-item"]')?.getAttribute("data-id"),
      );
    expect(locked).toEqual(["auditor", "viewer"]);
  });
});
