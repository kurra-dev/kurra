import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { axe, renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { MemberInvite, TenantUser } from "../../lib/types-members";
import type { RoleRecord } from "../../lib/types-roles";
import { Members } from "./members";
import type { MembersSearch } from "./members-state";

const AT = "2026-03-01T10:00:00Z";
const RECENT = new Date(Date.now() - 2 * 86_400_000).toISOString();
const OLD = "2025-01-01T10:00:00Z";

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

const ALL = [
  "users:read",
  "users:write",
  "sessions:revoke",
  "roles:read",
  "entitlements:read",
];
const admin: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ALL,
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};
const viewer: Me = { ...admin, permissions: ["users:read"] };
const nobody: Me = { ...admin, permissions: ["usage:read"] };

const user = (
  id: string,
  email: string,
  role: string,
  extra: Partial<TenantUser> = {},
): TenantUser => ({
  id,
  email,
  role,
  organization_id: "o1",
  created_at: AT,
  ...extra,
});

const USERS = (): TenantUser[] => [
  user("u1", "ada@acme.test", "admin", { last_active_at: RECENT }),
  user("u2", "bob@acme.test", "publisher", { last_active_at: OLD }),
  user("u3", "cy@acme.test", "reader"),
  user("u4", "dee@acme.test", "Deploy bot", { last_active_at: RECENT }),
];

const role = (id: string, name: string, system: boolean): RoleRecord => ({
  id,
  name,
  is_system: system,
  permissions: [],
  created_at: AT,
  updated_at: AT,
});
const ROLES = [
  role("r-admin", "admin", true),
  role("r-publisher", "publisher", true),
  role("r-reader", "reader", true),
  role("r-bot", "Deploy bot", false),
];

interface World {
  users: TenantUser[];
  invites: MemberInvite[];
  roles: RoleRecord[];
  customRoles: boolean;
  /** Page size; set to exercise paging. */
  pageSize?: number;
  usersStatus?: number;
  invitePostError?: () => Response;
  userPostError?: () => Response;
  rolePutError?: () => Response;
  sessionsStatus?: number;
  /** The instance signs people in with single sign-on. */
  sso?: boolean;
}
const world = (over: Partial<World> = {}): World => ({
  users: USERS(),
  invites: [
    {
      id: "i1",
      tenant_id: "t1",
      github_login: "octocat",
      role: "publisher",
      invited_by: "u1",
      expired: false,
      expires_at: new Date(Date.now() + 10 * 86_400_000).toISOString(),
      created_at: AT,
    },
  ],
  roles: ROLES,
  customRoles: true,
  ...over,
});

const activityOf = (u: TenantUser) =>
  !u.last_active_at
    ? "never"
    : Date.now() - Date.parse(u.last_active_at) <= 30 * 86_400_000
      ? "active_30d"
      : "inactive";

/** The list as the server serves it: filtered, sorted and cut into pages, with the filtered count in `meta.total`. */
function listUsers(w: World, url: URL) {
  const q = (url.searchParams.get("q") ?? "").toLowerCase();
  const roles = url.searchParams.getAll("role");
  const activity = url.searchParams.getAll("activity");
  const sort = url.searchParams.get("sort") ?? "email";
  const sign = url.searchParams.get("dir") === "desc" ? -1 : 1;
  const keyOf = (u: TenantUser): string | number => {
    switch (sort) {
      case "role":
        return u.role;
      case "last_active_at":
        return u.last_active_at ? Date.parse(u.last_active_at) : -Infinity;
      case "created_at":
        return Date.parse(u.created_at);
      default:
        return u.email;
    }
  };
  const matching = w.users
    .filter(
      (u) =>
        (!q || u.email.toLowerCase().includes(q)) &&
        (roles.length === 0 || roles.includes(u.role)) &&
        (activity.length === 0 || activity.includes(activityOf(u))),
    )
    .sort((a, b) => {
      const x = keyOf(a);
      const y = keyOf(b);
      const order =
        typeof x === "string" && typeof y === "string"
          ? x.localeCompare(y)
          : Number(x) - Number(y);
      return sign * order || a.email.localeCompare(b.email);
    });
  const size = w.pageSize ?? 100;
  const start = Number(url.searchParams.get("cursor") ?? 0);
  const more = start + size < matching.length;
  return {
    data: matching.slice(start, start + size),
    meta: {
      total: matching.length,
      has_more: more,
      ...(more ? { next_cursor: String(start + size) } : {}),
    },
  };
}

const SSO_ID = "6f1c2a9e-3b4d-4e5f-8a7b-9c0d1e2f3a4b";

type Fetch = ReturnType<typeof stub>;
function stub(w: World) {
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const method = init?.method ?? "GET";
    const p = url.pathname;
    const body = () => JSON.parse(String(init?.body ?? "{}"));
    if (p === "/oauth/providers")
      return json({
        data: w.sso
          ? [{ id: "sso", name: "Acme", login_url: `/sso/${SSO_ID}/login` }]
          : [
              {
                id: "github",
                name: "GitHub",
                login_url: "/oauth/github/login",
              },
            ],
      });
    if (p === "/api/v1/organizations/o1/entitlements")
      return json({ custom_roles: w.customRoles, advanced_rbac: true });
    if (p === "/api/v1/tenants/t1/roles") return json({ data: w.roles });
    if (p === "/api/v1/tenants/t1/users") {
      if (method === "POST") {
        if (w.userPostError) return w.userPostError();
        const b = body();
        const created = user("u-new", b.email, b.role);
        w.users = [...w.users, created];
        return json(created, 201);
      }
      if (w.usersStatus) return failure(w.usersStatus, "forbidden", "no");
      return json(listUsers(w, url));
    }
    const roleMatch = /^\/api\/v1\/tenants\/t1\/users\/([^/]+)\/role$/.exec(p);
    if (roleMatch && method === "PUT") {
      if (w.rolePutError) return w.rolePutError();
      const u = w.users.find((x) => x.id === roleMatch[1]);
      if (!u) return failure(404, "not_found", "user not found");
      u.role = body().role;
      return json({ user_id: u.id, role: u.role });
    }
    const sessMatch = /^\/api\/v1\/tenants\/t1\/users\/([^/]+)\/sessions$/.exec(
      p,
    );
    if (sessMatch && method === "GET") return json({ data: [] });
    if (sessMatch && method === "DELETE") {
      if (w.sessionsStatus)
        return failure(w.sessionsStatus, "not_found", "nope");
      return new Response(null, { status: 204 });
    }
    const userMatch = /^\/api\/v1\/tenants\/t1\/users\/([^/]+)$/.exec(p);
    if (userMatch && method === "DELETE") {
      if (!w.users.some((x) => x.id === userMatch[1]))
        return failure(404, "not_found", "user not found");
      w.users = w.users.filter((x) => x.id !== userMatch[1]);
      return new Response(null, { status: 204 });
    }
    if (p === "/api/v1/tenants/t1/invites") {
      if (method === "POST") {
        if (w.invitePostError) return w.invitePostError();
        const b = body();
        const created: MemberInvite = {
          id: "i-new",
          tenant_id: "t1",
          github_login: b.github_login,
          role: b.role,
          expired: false,
          expires_at: new Date(Date.now() + 14 * 86_400_000).toISOString(),
          created_at: AT,
        };
        w.invites = [...w.invites, created];
        return json(created, 201);
      }
      return json(w.invites);
    }
    const invMatch = /^\/api\/v1\/tenants\/t1\/invites\/([^/]+)$/.exec(p);
    if (invMatch && method === "DELETE") {
      w.invites = w.invites.filter((i) => i.id !== invMatch[1]);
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

interface Spies {
  search?: (s: MembersSearch) => void;
}

function Harness({
  me,
  start,
  spies,
}: {
  me: Me;
  start: MembersSearch;
  spies: Spies;
}) {
  const [search, setSearch] = useState<MembersSearch>(start);
  return (
    <AuthProvider me={me}>
      <Members
        search={search}
        rolesPath="/dashboard/access/rbac/roles"
        onSearchChange={(patch) =>
          setSearch((prev) => {
            const next = { ...prev, ...patch };
            spies.search?.(next);
            return next;
          })
        }
      />
    </AuthProvider>
  );
}

function renderPage(
  me: Me = admin,
  start: MembersSearch = {},
  spies: Spies = {},
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <Harness me={me} start={start} spies={spies} />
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
});

const table = () => screen.findByRole("table", { name: "Members" });
const rowOf = (t: HTMLElement, email: string) =>
  within(t)
    .getByText(email, { selector: "a" })
    .closest("[role=row]") as HTMLElement;
const emails = async () => {
  const t = await table();
  return within(t)
    .getAllByRole("row")
    .slice(1)
    .map((r) => within(r).getByRole("link").textContent ?? "");
};
type U = ReturnType<typeof renderPage>["user"];

const openMenu = async (u: U, email: string, item: string) => {
  const t = await table();
  await waitFor(() =>
    expect(within(t).getAllByRole("row").length).toBeGreaterThan(1),
  );
  await u.click(
    within(rowOf(t, email)).getByRole("button", {
      name: `Actions for ${email}`,
    }),
  );
  await u.click(await screen.findByRole("menuitem", { name: item }));
};

describe("Members: list", () => {
  it("lists members by email with role, last activity and added date", async () => {
    stub(world());
    renderPage();
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(5));
    expect(await emails()).toEqual([
      "ada@acme.test",
      "bob@acme.test",
      "cy@acme.test",
      "dee@acme.test",
    ]);
    const ada = rowOf(t, "ada@acme.test");
    expect(ada).toHaveTextContent("You");
    expect(ada).toHaveTextContent("Admin");
    expect(rowOf(t, "cy@acme.test")).toHaveTextContent("Never");
    expect(
      rowOf(t, "bob@acme.test").querySelector('[data-slot="timestamp"]'),
    ).not.toBeNull();
    expect(document.title).toBe("Members | Kurra");
  });

  it("reads members 100 a page and has one bounded, self-scrolling ledger", async () => {
    const fn = stub(world());
    renderPage();
    await table();
    await screen.findByText("bob@acme.test");
    expect(
      fn.mock.calls.some(([u]) => String(u).includes("/users?limit=100")),
    ).toBe(true);
    expect(
      document.querySelectorAll('[data-slot="table"][data-scroll=self]').length,
    ).toBeGreaterThanOrEqual(1);
  });

  it("shows the first-run state with its own Add when there are none", async () => {
    stub(world({ users: [], invites: [] }));
    renderPage();
    expect(await screen.findByText("No members yet")).toBeInTheDocument();
    expect(
      (await screen.findAllByRole("button", { name: "Add member" })).length,
    ).toBeGreaterThan(0);
  });

  it("says there is no permission and asks nothing without users:read", async () => {
    const fn = stub(world());
    renderPage(nobody);
    expect(
      await screen.findByText("You need access to view members"),
    ).toBeInTheDocument();
    expect(paths(fn).some((p) => p.endsWith("/users"))).toBe(false);
    expect(screen.queryByRole("table", { name: "Members" })).toBeNull();
    expect(
      screen.queryByRole("button", { name: /request access/i }),
    ).toBeNull();
  });

  it("treats a 403 from the API as no permission", async () => {
    stub(world({ usersStatus: 403 }));
    renderPage();
    expect(
      await screen.findByText("You need access to view members"),
    ).toBeInTheDocument();
  });

  it("shows an error with Try again when the list fails", async () => {
    stub(world({ usersStatus: 500 }));
    renderPage();
    expect(
      await screen.findByText(/^Couldn't load members\. /),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Try again" }),
    ).toBeInTheDocument();
  });

  it("has no axe violations", async () => {
    stub(world());
    const { container } = renderPage();
    await table();
    await screen.findByText("bob@acme.test");
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Members: search and filters", () => {
  it("searches email; the URL follows and the chip clears", async () => {
    stub(world());
    const spy = vi.fn();
    const { user: u } = renderPage(admin, {}, { search: spy });
    await table();
    await screen.findByText("bob@acme.test");
    const box = screen.getByRole("searchbox", { name: "Search members" });
    await u.type(box, "bob");
    await waitFor(() =>
      expect(spy).toHaveBeenLastCalledWith(
        expect.objectContaining({ q: "bob" }),
      ),
    );
    await waitFor(async () =>
      expect(await emails()).toEqual(["bob@acme.test"]),
    );
    await u.click(screen.getByRole("button", { name: /Search: bob/ }));
    await waitFor(async () => expect((await emails()).length).toBe(4));
  });

  it("filters by role and by activity from the URL, and offers Clear filters", async () => {
    stub(world());
    const first = renderPage(admin, { role: "publisher,reader" });
    await waitFor(async () =>
      expect(await emails()).toEqual(["bob@acme.test", "cy@acme.test"]),
    );
    first.unmount();
    stub(world());
    renderPage(admin, { activity: "never" });
    await waitFor(async () => expect(await emails()).toEqual(["cy@acme.test"]));
    toast.clear();
  });

  it("filters to stale and recent activity", async () => {
    stub(world());
    const a = renderPage(admin, { activity: "stale" });
    await waitFor(async () =>
      expect(await emails()).toEqual(["bob@acme.test"]),
    );
    a.unmount();
    stub(world());
    renderPage(admin, { activity: "recent" });
    await waitFor(async () =>
      expect(await emails()).toEqual(["ada@acme.test", "dee@acme.test"]),
    );
  });

  it("explains an empty result and clears the filters", async () => {
    stub(world());
    const spy = vi.fn();
    const { user: u } = renderPage(admin, { q: "zzz" }, { search: spy });
    expect(await screen.findByText("No members match")).toBeInTheDocument();
    await u.click(screen.getByRole("button", { name: "Clear filters" }));
    await waitFor(() =>
      expect(spy).toHaveBeenLastCalledWith(
        expect.objectContaining({ q: undefined }),
      ),
    );
  });

  it("sorts by the column header and writes the URL", async () => {
    stub(world());
    const spy = vi.fn();
    const { user: u } = renderPage(admin, {}, { search: spy });
    const t = await table();
    await screen.findByText("bob@acme.test");
    await u.click(within(t).getByRole("button", { name: /^Role/ }));
    await waitFor(() =>
      expect(spy).toHaveBeenLastCalledWith(
        expect.objectContaining({ sort: "role", dir: "asc" }),
      ),
    );
  });

  it("lets every column sort from its header", async () => {
    stub(world());
    renderPage();
    expectEveryColumnSortable(await table());
  });

  it("sorts the loaded rows by a column the server cannot order, and reverses on a second click", async () => {
    const users = USERS();
    users[0]!.status = "active";
    users[1]!.status = "pending";
    users[2]!.status = "active";
    users[3]!.status = "pending";
    stub(world({ users }));
    const spy = vi.fn();
    const { user: u } = renderPage(admin, {}, { search: spy });
    await screen.findByText("bob@acme.test");
    const header = within(await table()).getByRole("button", {
      name: /^Status/,
    });
    await u.click(header);
    await waitFor(async () =>
      expect(await emails()).toEqual([
        "ada@acme.test",
        "cy@acme.test",
        "bob@acme.test",
        "dee@acme.test",
      ]),
    );
    expect(spy).toHaveBeenLastCalledWith(
      expect.objectContaining({ sort: "status", dir: "asc" }),
    );
    await u.click(header);
    await waitFor(async () =>
      expect(await emails()).toEqual([
        "bob@acme.test",
        "dee@acme.test",
        "ada@acme.test",
        "cy@acme.test",
      ]),
    );
  });

  it("asks the server for email order while a column it cannot order is sorted", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    await screen.findByText("bob@acme.test");
    const t = await table();
    await u.click(within(t).getByRole("button", { name: /^Sign-in/ }));
    await waitFor(() =>
      expect(
        within(t).getByRole("columnheader", { name: /^Sign-in/ }),
      ).toHaveAttribute("aria-sort", "ascending"),
    );
    const reads = fn.mock.calls
      .map(([x]) => new URL(String(x), "http://x"))
      .filter((x) => x.pathname === "/api/v1/tenants/t1/users");
    expect(reads).toHaveLength(1);
    expect(reads[0]!.searchParams.get("sort")).toBe("email");
    expect(reads[0]!.searchParams.get("dir")).toBe("asc");
  });
});

describe("Members: paging", () => {
  it("offers Load more and reads the next page", async () => {
    const fn = stub(world({ pageSize: 2 }));
    const { user: u } = renderPage();
    await screen.findByText("bob@acme.test");
    expect(screen.queryByText("cy@acme.test")).toBeNull();
    await u.click(screen.getByRole("button", { name: "Load more members" }));
    expect(await screen.findByText("cy@acme.test")).toBeInTheDocument();
    expect(
      fn.mock.calls.filter(([x]) => String(x).includes("cursor=2")).length,
    ).toBe(1);
  });

  it("says how many of the matching members are shown", async () => {
    stub(world({ pageSize: 2 }));
    renderPage();
    expect(
      await screen.findByText("Showing 2 of 4 members"),
    ).toBeInTheDocument();
  });
});

describe("Members: gates", () => {
  it("offers no Add under single sign-on, even at ?new=", async () => {
    stub(world({ users: [], invites: [], sso: true }));
    renderPage(admin, { new: "email" });
    expect(
      await screen.findByText(/appear here once they do/),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Add member" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("dialog", { name: "Add member" }),
    ).not.toBeInTheDocument();
  });

  it("makes every write unavailable with the permission named for a read-only viewer", async () => {
    stub(world());
    const { user: u } = renderPage(viewer);
    await table();
    await screen.findByText("bob@acme.test");
    const add = await screen.findByRole("button", { name: "Add member" });
    expect(add).toHaveAttribute("aria-disabled", "true");
    const t = await table();
    await u.click(
      within(rowOf(t, "bob@acme.test")).getByRole("button", {
        name: "Actions for bob@acme.test",
      }),
    );
    expect(
      await screen.findByRole("menuitem", { name: "Change role" }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(
      screen.getByRole("menuitem", { name: "Revoke sessions" }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(
      screen.getByRole("menuitem", { name: "Remove member" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("does not offer removing yourself", async () => {
    stub(world());
    const { user: u } = renderPage();
    const t = await table();
    await screen.findByText("bob@acme.test");
    await u.click(
      within(rowOf(t, "ada@acme.test")).getByRole("button", {
        name: "Actions for ada@acme.test",
      }),
    );
    expect(
      await screen.findByRole("menuitem", { name: "Remove member" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("does not offer changing or removing the only admin", async () => {
    stub(
      world({
        users: [
          user("u1", "ada@acme.test", "admin"),
          user("u2", "bob@acme.test", "publisher"),
        ],
      }),
    );
    const { user: u } = renderPage();
    const t = await table();
    await screen.findByText("bob@acme.test");
    await u.click(
      within(rowOf(t, "ada@acme.test")).getByRole("button", {
        name: "Actions for ada@acme.test",
      }),
    );
    expect(
      await screen.findByRole("menuitem", { name: "Change role" }),
    ).toHaveAttribute("aria-disabled", "true");
  });
});

describe("Members: add", () => {
  const openAdd = async (u: U) => {
    await screen.findByText("bob@acme.test");
    await u.click(await screen.findByRole("button", { name: "Add member" }));
    return screen.findByRole("dialog", { name: "Add member" });
  };
  const submit = (u: U, dialog: HTMLElement, label: string) =>
    u.click(within(dialog).getByRole("button", { name: label }));

  it("invites a GitHub login with the baseline role and says so", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    const dialog = await openAdd(u);
    await u.type(within(dialog).getByLabelText(/^GitHub username/), "@hubot");
    await submit(u, dialog, "Create invite");
    await waitFor(() =>
      expect(calls(fn, "POST", "/api/v1/tenants/t1/invites")).toEqual([
        { github_login: "hubot", role: "reader" },
      ]),
    );
    expect(
      await screen.findByText("Invite created for hubot"),
    ).toBeInTheDocument();
    expect(await screen.findByText("hubot")).toBeInTheDocument();
  });

  it("validates before sending", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    const dialog = await openAdd(u);
    await submit(u, dialog, "Create invite");
    expect(
      (await within(dialog).findAllByText("Enter a GitHub username.")).length,
    ).toBeGreaterThan(0);
    await u.type(
      within(dialog).getByLabelText(/^GitHub username/),
      "bad--name",
    );
    await submit(u, dialog, "Create invite");
    expect(
      (await within(dialog).findAllByText(/single hyphens/)).length,
    ).toBeGreaterThan(0);
    await u.clear(within(dialog).getByLabelText(/^GitHub username/));
    await u.type(within(dialog).getByLabelText(/^GitHub username/), "OctoCat");
    await submit(u, dialog, "Create invite");
    expect(
      (await within(dialog).findAllByText(/already has a pending invite/))
        .length,
    ).toBeGreaterThan(0);
    expect(calls(fn, "POST", "/api/v1/tenants/t1/invites")).toEqual([]);
  });

  it("puts a server conflict on the field and keeps the dialog open", async () => {
    stub(
      world({
        invitePostError: () =>
          failure(409, "conflict", "pending invite exists"),
      }),
    );
    const { user: u } = renderPage();
    const dialog = await openAdd(u);
    await u.type(within(dialog).getByLabelText(/^GitHub username/), "hubot");
    await submit(u, dialog, "Create invite");
    expect(
      (await within(dialog).findAllByText(/already has a pending invite/))
        .length,
    ).toBeGreaterThan(0);
    expect(
      screen.getByRole("dialog", { name: "Add member" }),
    ).toBeInTheDocument();
  });

  it("says when the plan has no room for another member", async () => {
    stub(
      world({
        userPostError: () =>
          failure(403, "quota_exceeded", "member limit reached"),
      }),
    );
    const { user: u } = renderPage();
    const dialog = await openAdd(u);
    await u.click(within(dialog).getByRole("radio", { name: "Add by email" }));
    await u.type(within(dialog).getByLabelText(/^Email/), "new@acme.test");
    await submit(u, dialog, "Add member");
    expect(
      (await within(dialog).findAllByText(/member limit is reached/)).length,
    ).toBeGreaterThan(0);
  });

  it("adds by email with the chosen role in one call", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    const dialog = await openAdd(u);
    await u.click(within(dialog).getByRole("radio", { name: "Add by email" }));
    await u.type(within(dialog).getByLabelText(/^Email/), "new@acme.test");
    await u.click(within(dialog).getByRole("combobox", { name: /^Role/ }));
    await u.click(await screen.findByRole("option", { name: "Publisher" }));
    await submit(u, dialog, "Add member");
    await waitFor(() =>
      expect(calls(fn, "POST", "/api/v1/tenants/t1/users")).toEqual([
        { email: "new@acme.test", role: "publisher" },
      ]),
    );
    expect(calls(fn, "PUT", "/api/v1/tenants/t1/users/u-new/role")).toEqual([]);
    expect(
      await screen.findByText("Added new@acme.test as a member"),
    ).toBeInTheDocument();
    expect(await screen.findByText("new@acme.test")).toBeInTheDocument();
  });

  it("refuses an email that is already a member before asking the server", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    const dialog = await openAdd(u);
    await u.click(within(dialog).getByRole("radio", { name: "Add by email" }));
    await u.type(within(dialog).getByLabelText(/^Email/), "BOB@acme.test");
    await submit(u, dialog, "Add member");
    expect(
      (
        await within(dialog).findAllByText(
          "This email address already belongs to a member of this tenant.",
        )
      ).length,
    ).toBeGreaterThan(0);
    expect(calls(fn, "POST", "/api/v1/tenants/t1/users")).toEqual([]);
  });

  it("offers custom roles in the picker when the plan has them", async () => {
    stub(world());
    const { user: u } = renderPage();
    const dialog = await openAdd(u);
    await u.click(within(dialog).getByRole("combobox", { name: /^Role/ }));
    expect(
      await screen.findByRole("option", { name: "Deploy bot" }),
    ).toBeInTheDocument();
  });

  it("offers the system roles only without custom roles", async () => {
    stub(world({ customRoles: false }));
    const { user: u } = renderPage();
    const dialog = await openAdd(u);
    await u.click(within(dialog).getByRole("combobox", { name: /^Role/ }));
    expect(
      await screen.findByRole("option", { name: "Auditor" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: "Deploy bot" })).toBeNull();
  });

  it("opens from the URL on the email tab", async () => {
    stub(world());
    renderPage(admin, { new: "email" });
    const dialog = await screen.findByRole("dialog", { name: "Add member" });
    expect(within(dialog).getByLabelText(/^Email/)).toBeInTheDocument();
  });
});

describe("Members: change role", () => {
  it("changes a member's role and refreshes the row", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    await openMenu(u, "bob@acme.test", "Change role");
    const dialog = await screen.findByRole("dialog", {
      name: "Change role for bob@acme.test",
    });
    expect(dialog).toHaveTextContent("Current role: Publisher");
    await u.click(within(dialog).getByRole("combobox", { name: /^Role/ }));
    await u.click(await screen.findByRole("option", { name: "Reader" }));
    await u.click(within(dialog).getByRole("button", { name: "Change role" }));
    await waitFor(() =>
      expect(calls(fn, "PUT", "/api/v1/tenants/t1/users/u2/role")).toEqual([
        { role: "reader" },
      ]),
    );
    expect(
      await screen.findByText("Changed the role of bob@acme.test to Reader"),
    ).toBeInTheDocument();
  });

  it("refuses an unchanged role", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    await openMenu(u, "bob@acme.test", "Change role");
    const dialog = await screen.findByRole("dialog", {
      name: "Change role for bob@acme.test",
    });
    // Nothing changed yet: the form itself holds the submit back.
    const submit = within(dialog).getByRole("button", { name: "Change role" });
    expect(submit).toHaveAttribute("aria-disabled", "true");
    await u.click(submit);
    expect(calls(fn, "PUT", "/api/v1/tenants/t1/users/u2/role")).toEqual([]);
  });

  it("warns when changing your own role", async () => {
    stub(
      world({
        users: [
          user("u1", "ada@acme.test", "admin"),
          user("u2", "bob@acme.test", "admin"),
        ],
      }),
    );
    renderPage(admin, { edit: "u1" });
    const dialog = await screen.findByRole("dialog", {
      name: "Change role for ada@acme.test",
    });
    await waitFor(() => expect(dialog).toHaveTextContent("your own account"));
  });

  it("blocks demoting the only admin", async () => {
    const fn = stub(
      world({
        users: [
          user("u1", "ada@acme.test", "admin"),
          user("u2", "bob@acme.test", "publisher"),
        ],
      }),
    );
    const { user: u } = renderPage(admin, { edit: "u1" });
    const dialog = await screen.findByRole("dialog", {
      name: "Change role for ada@acme.test",
    });
    await u.click(within(dialog).getByRole("combobox", { name: /^Role/ }));
    await u.click(await screen.findByRole("option", { name: "Publisher" }));
    await u.click(within(dialog).getByRole("button", { name: "Change role" }));
    expect(
      (
        await within(dialog).findAllByText(
          /at least one member with the Admin role/,
        )
      ).length,
    ).toBeGreaterThan(0);
    expect(calls(fn, "PUT", "/api/v1/tenants/t1/users/u1/role")).toEqual([]);
  });

  it("shows the server's refusal on the role field", async () => {
    stub(
      world({
        rolePutError: () =>
          failure(422, "validation_error", "bad role", [
            { field: "role", message: "must be admin" },
          ]),
      }),
    );
    const { user: u } = renderPage(admin, { edit: "u2" });
    const dialog = await screen.findByRole("dialog", {
      name: "Change role for bob@acme.test",
    });
    await u.click(within(dialog).getByRole("combobox", { name: /^Role/ }));
    await u.click(await screen.findByRole("option", { name: "Reader" }));
    await u.click(within(dialog).getByRole("button", { name: "Change role" }));
    expect(
      (await within(dialog).findAllByText(/isn't available in this tenant/))
        .length,
    ).toBeGreaterThan(0);
  });

  it("uses a searchable combobox when there are many custom roles", async () => {
    const many = [
      ...ROLES,
      ...Array.from({ length: 12 }, (_, i) =>
        role(`c${i}`, `Custom ${i}`, false),
      ),
    ];
    stub(world({ roles: many }));
    renderPage(admin, { edit: "u2" });
    const dialog = await screen.findByRole("dialog", {
      name: "Change role for bob@acme.test",
    });
    await waitFor(() =>
      expect(within(dialog).getByRole("combobox").tagName).toBe("INPUT"),
    );
  });
});

describe("Members: sign out and remove", () => {
  it("revokes a member's sessions with one click", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    await openMenu(u, "bob@acme.test", "Revoke sessions");
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent("Their tokens keep working");
    await u.click(
      within(dialog).getByRole("button", { name: "Revoke sessions" }),
    );
    await waitFor(() =>
      expect(
        calls(fn, "DELETE", "/api/v1/tenants/t1/users/u2/sessions"),
      ).toHaveLength(1),
    );
    expect(
      await screen.findByText("Sessions revoked for bob@acme.test"),
    ).toBeInTheDocument();
  });

  it("explains when revoking sessions is not available on the deployment", async () => {
    stub(world({ sessionsStatus: 404 }));
    const { user: u } = renderPage();
    await openMenu(u, "bob@acme.test", "Revoke sessions");
    const dialog = await screen.findByRole("alertdialog");
    await u.click(
      within(dialog).getByRole("button", { name: "Revoke sessions" }),
    );
    expect(
      await within(dialog).findByText(/isn't available here/),
    ).toBeInTheDocument();
  });

  it("removes only after the email is typed, in one call", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    await openMenu(u, "bob@acme.test", "Remove member");
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent("only tenant");
    const confirm = within(dialog).getByRole("button", {
      name: "Remove member",
    });
    expect(confirm).toHaveAttribute("aria-disabled", "true");
    await u.type(within(dialog).getByRole("textbox"), "bob@acme.test");
    await u.click(
      within(dialog).getByRole("button", { name: "Remove member" }),
    );
    await waitFor(() =>
      expect(calls(fn, "DELETE", "/api/v1/tenants/t1/users/u2")).toHaveLength(
        1,
      ),
    );
    expect(
      calls(fn, "DELETE", "/api/v1/tenants/t1/users/u2/sessions"),
    ).toHaveLength(0);
    expect(
      await screen.findByText("Removed bob@acme.test"),
    ).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText("bob@acme.test")).toBeNull());
  });

  it("reports a member who is already gone", async () => {
    const w = world();
    stub(w);
    const { user: u } = renderPage();
    await openMenu(u, "bob@acme.test", "Remove member");
    const dialog = await screen.findByRole("alertdialog");
    w.users = w.users.filter((x) => x.id !== "u2");
    await u.type(within(dialog).getByRole("textbox"), "bob@acme.test");
    await u.click(
      within(dialog).getByRole("button", { name: "Remove member" }),
    );
    expect(
      await within(dialog).findByText(/no longer a member/),
    ).toBeInTheDocument();
  });
});

describe("Members: drawer", () => {
  it("opens from the URL with the role link and the actions, and never asks for the member's tokens", async () => {
    const fn = stub(world());
    renderPage(admin, { member: "u2" });
    const drawer = await screen.findByRole("dialog", {
      name: /bob@acme.test/,
    });
    expect(
      await within(drawer).findByRole("link", {
        name: "View role details",
      }),
    ).toHaveAttribute("href", "/dashboard/access/rbac/roles?role=r-publisher");
    expect(within(drawer).queryByText("ci-deploy (Publisher)")).toBeNull();
    expect(
      within(drawer).queryByRole("link", { name: "Manage tokens" }),
    ).toBeNull();
    expect(
      fn.mock.calls.some(([input]) => String(input).includes("/tokens")),
    ).toBe(false);
    for (const name of ["Remove member", "Revoke sessions", "Change role"])
      expect(within(drawer).getByRole("button", { name })).toBeInTheDocument();
    expect(
      within(drawer).queryByRole("button", { name: "Close" }),
    ).not.toBeNull();
  });

  it("opens a row into the drawer and writes the URL", async () => {
    stub(world());
    const spy = vi.fn();
    const { user: u } = renderPage(admin, {}, { search: spy });
    const t = await table();
    await screen.findByText("bob@acme.test");
    await u.click(within(rowOf(t, "bob@acme.test")).getByRole("link"));
    await waitFor(() =>
      expect(spy).toHaveBeenLastCalledWith(
        expect.objectContaining({ member: "u2" }),
      ),
    );
    expect(
      await screen.findByRole("dialog", { name: /bob@acme.test/ }),
    ).toBeInTheDocument();
  });

  it("does not link the role when the Roles page is not available", async () => {
    stub(world({ customRoles: false }));
    renderPage(admin, { member: "u2" });
    const drawer = await screen.findByRole("dialog", { name: /bob@acme.test/ });
    expect(
      await within(drawer).findByText(/Role details need the roles:read/),
    ).toBeInTheDocument();
  });

  it("says so for a member who is not in this tenant", async () => {
    stub(world());
    renderPage(admin, { member: "nope" });
    expect(
      await screen.findByText("That member isn't in this tenant"),
    ).toBeInTheDocument();
  });
});

describe("Members: pending invites", () => {
  it("lists them with the inviter and revokes one", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    const invites = await screen.findByRole("table", {
      name: "Pending invites",
    });
    await waitFor(() => expect(invites).toHaveTextContent("octocat"));
    expect(invites).toHaveTextContent("ada@acme.test");
    await u.click(
      within(invites).getByRole("button", { name: "Actions for octocat" }),
    );
    await u.click(
      await screen.findByRole("menuitem", { name: "Revoke invite" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    await u.click(
      within(dialog).getByRole("button", { name: "Revoke invite" }),
    );
    await waitFor(() =>
      expect(calls(fn, "DELETE", "/api/v1/tenants/t1/invites/i1")).toHaveLength(
        1,
      ),
    );
    expect(
      await screen.findByText("Invite for octocat revoked"),
    ).toBeInTheDocument();
  });

  it("lets every column of the invites sort from its header", async () => {
    stub(world());
    renderPage();
    expectEveryColumnSortable(
      await screen.findByRole("table", { name: "Pending invites" }),
    );
  });

  it("sorts the invites by login and reverses on a second click", async () => {
    const w = world();
    w.invites = [
      ...w.invites,
      { ...w.invites[0]!, id: "i2", github_login: "alpha" },
    ];
    stub(w);
    const { user: u } = renderPage();
    const invites = await screen.findByRole("table", {
      name: "Pending invites",
    });
    const logins = () =>
      within(invites)
        .getAllByRole("row")
        .slice(1)
        .map((r) => /alpha|octocat/.exec(r.textContent ?? "")?.[0]);
    await waitFor(() => expect(logins()).toEqual(["octocat", "alpha"]));
    const header = within(invites).getByRole("button", {
      name: /^GitHub username/,
    });
    await u.click(header);
    expect(logins()).toEqual(["alpha", "octocat"]);
    await u.click(header);
    expect(logins()).toEqual(["octocat", "alpha"]);
  });

  it("shows nothing when there are none", async () => {
    stub(world({ invites: [] }));
    renderPage();
    await screen.findByText("bob@acme.test");
    expect(screen.queryByRole("table", { name: "Pending invites" })).toBeNull();
  });
});

describe("Members: single sign-on", () => {
  it("tags the members the sign-in rules granted, naming the connection", async () => {
    const users = USERS();
    users[1] = { ...users[1]!, sso_connection: "Okta" };
    stub(world({ users }));
    renderPage();
    const t = await table();
    await screen.findByText("bob@acme.test");
    const tag = within(rowOf(t, "bob@acme.test")).getByText("Single sign-on");
    expect(
      tag.closest('[data-slot="member-sso-granted"]'),
    ).toHaveAccessibleDescription(
      "Given by the Okta sign-in rules. Change the rules to change this access.",
    );
    expect(
      within(rowOf(t, "cy@acme.test")).queryByText("Single sign-on"),
    ).toBeNull();
  });
});
