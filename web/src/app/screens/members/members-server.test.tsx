// Members and what the server does: it filters, sorts and pages the list (`meta.total`), guards the last admin and escalation,
// takes the role on create, lists and ends sessions, filters tokens and counts seats. members.test.tsx covers the page's own
// behavior against the same rules.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { axe, renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type {
  MemberInvite,
  MemberSession,
  MemberToken,
  TenantUser,
} from "../../lib/types-members";
import { Members } from "./members";
import type { MembersSearch } from "./members-state";

const AT = "2026-03-01T10:00:00Z";
const RECENT = new Date(Date.now() - 2 * 86_400_000).toISOString();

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

const admin: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "users:read",
    "users:write",
    "sessions:revoke",
    "tokens:read",
    "roles:read",
    "entitlements:read",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};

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
  status: "pending",
  token_count: 0,
  ...extra,
});

const USERS = (): TenantUser[] => [
  user("u1", "ada@acme.test", "admin", {
    status: "active",
    last_active_at: RECENT,
    last_login_at: RECENT,
    auth_providers: ["github"],
    display_name: "Ada Lovelace",
    login: "ada-gh",
    session_count: 2,
    token_count: 1,
  }),
  user("u2", "bob@acme.test", "publisher", {
    status: "active",
    last_active_at: RECENT,
    auth_providers: ["sso"],
    session_count: 1,
    token_count: 3,
  }),
  user("u3", "cy@acme.test", "reader"),
];

interface World {
  users: TenantUser[];
  total?: number;
  invites: MemberInvite[];
  tokens: MemberToken[];
  sessions: MemberSession[];
  sessionsStatus?: number;
  entitlements: Record<string, unknown>;
  userPostError?: () => Response;
  rolePutError?: () => Response;
  removeError?: () => Response;
  /** Serve the list in pages of this size. */
  pageSize?: number;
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
      invited_by_email: "ada@acme.test",
      expires_at: new Date(Date.now() + 10 * 86_400_000).toISOString(),
      expired: false,
      created_at: AT,
    },
    {
      id: "i2",
      tenant_id: "t1",
      github_login: "stale-login",
      role: "reader",
      expires_at: "2026-01-01T00:00:00Z",
      expired: true,
      created_at: AT,
    },
  ],
  tokens: [
    {
      id: "k1",
      name: "ci-deploy",
      role: "publisher",
      created_at: AT,
      created_by: "u2",
      last_used_at: RECENT,
    },
  ],
  sessions: [
    {
      id: "s1",
      created_at: AT,
      last_seen_at: RECENT,
      user_agent: "Mozilla/5.0",
      user_agent_summary: "Chrome on macOS",
      ip: "10.0.0.1",
      is_current: false,
    },
  ],
  entitlements: { custom_roles: false, max_members: 0, member_count: 3 },
  ...over,
});

type Fetch = ReturnType<typeof stub>;
function stub(w: World) {
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const method = init?.method ?? "GET";
    const p = url.pathname;
    const body = () => JSON.parse(String(init?.body ?? "{}"));
    if (p === "/api/v1/organizations/o1/entitlements")
      return json(w.entitlements);
    // The tenant's view: the same body, so a test can prove seats from it are never shown.
    if (p === "/api/v1/tenants/t1/entitlements") return json(w.entitlements);
    if (p === "/api/v1/tenants/t1/roles") return json({ data: [] });
    if (p === "/api/v1/tenants/t1/users") {
      if (method === "POST") {
        if (w.userPostError) return w.userPostError();
        const b = body();
        const created = user("u-new", b.email, b.role ?? "reader");
        w.users = [...w.users, created];
        return json(created, 201);
      }
      const size = w.pageSize ?? 100;
      const start = Number(url.searchParams.get("cursor") ?? 0);
      const slice = w.users.slice(start, start + size);
      const more = start + size < w.users.length;
      return json({
        data: slice,
        meta: {
          total: w.total ?? w.users.length,
          has_more: more,
          ...(more ? { next_cursor: String(start + size) } : {}),
        },
      });
    }
    const roleMatch = /^\/api\/v1\/tenants\/t1\/users\/([^/]+)\/role$/.exec(p);
    if (roleMatch && method === "PUT") {
      if (w.rolePutError) return w.rolePutError();
      const u = w.users.find((x) => x.id === roleMatch[1]);
      if (!u) return failure(404, "not_found", "user not found");
      u.role = body().role;
      return json({ user_id: u.id, role: u.role });
    }
    const sessList = /^\/api\/v1\/tenants\/t1\/users\/([^/]+)\/sessions$/.exec(
      p,
    );
    if (sessList && method === "GET") {
      if (w.sessionsStatus)
        return failure(w.sessionsStatus, "not_found", "not found");
      return json({ data: w.sessions });
    }
    if (sessList && method === "DELETE")
      return new Response(null, { status: 204 });
    const sessOne =
      /^\/api\/v1\/tenants\/t1\/users\/([^/]+)\/sessions\/([^/]+)$/.exec(p);
    if (sessOne && method === "DELETE") {
      w.sessions = w.sessions.filter((s) => s.id !== sessOne[2]);
      return new Response(null, { status: 204 });
    }
    const userMatch = /^\/api\/v1\/tenants\/t1\/users\/([^/]+)$/.exec(p);
    if (userMatch && method === "DELETE") {
      if (w.removeError) return w.removeError();
      w.users = w.users.filter((x) => x.id !== userMatch[1]);
      return new Response(null, { status: 204 });
    }
    if (p === "/api/v1/tenants/t1/invites")
      return method === "GET" ? json(w.invites) : json({}, 201);
    if (p === "/api/v1/tenants/t1/tokens") {
      const by = url.searchParams.get("created_by");
      return json({
        data: by ? w.tokens.filter((t) => t.created_by === by) : w.tokens,
        meta: { has_more: false },
      });
    }
    return failure(404, "not_found", `unmocked ${method} ${p}`);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

const urlsOf = (fn: Fetch, method: string, path: string) =>
  fn.mock.calls
    .filter(
      ([u, i]) =>
        new URL(String(u), "http://x").pathname === path &&
        ((i as RequestInit | undefined)?.method ?? "GET") === method,
    )
    .map(([u]) => new URL(String(u), "http://x"));
const bodiesOf = (fn: Fetch, method: string, path: string) =>
  fn.mock.calls
    .filter(
      ([u, i]) =>
        new URL(String(u), "http://x").pathname === path &&
        ((i as RequestInit | undefined)?.method ?? "GET") === method,
    )
    .map(([, i]) =>
      JSON.parse(String((i as RequestInit | undefined)?.body ?? "null")),
    );
const writes = (fn: Fetch) =>
  fn.mock.calls
    .map(
      ([x, i]) =>
        `${(i as RequestInit | undefined)?.method ?? "GET"} ${new URL(String(x), "http://x").pathname}`,
    )
    .filter((s) => !s.startsWith("GET"));

function Harness({ start, me }: { start: MembersSearch; me: Me }) {
  const [search, setSearch] = useState<MembersSearch>(start);
  return (
    <AuthProvider me={me}>
      <Members
        search={search}
        rolesPath="/dashboard/access/rbac/roles"
        tokensPath="/dashboard/access/tokens"
        onSearchChange={(patch) => setSearch((prev) => ({ ...prev, ...patch }))}
      />
    </AuthProvider>
  );
}

function renderPage(start: MembersSearch = {}, me: Me = admin) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <Harness start={start} me={me} />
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
  toast.clear();
});

const table = () => screen.findByRole("table", { name: "Members" });
type U = ReturnType<typeof renderPage>["user"];
const openAdd = async (u: U) => {
  await screen.findByText("bob@acme.test");
  await u.click(screen.getByRole("button", { name: "Add member" }));
  return screen.findByRole("dialog", { name: "Add member" });
};
const openMenu = async (u: U, email: string, item: string) => {
  const t = await table();
  await waitFor(() =>
    expect(within(t).getAllByRole("row").length).toBeGreaterThan(1),
  );
  await u.click(
    within(t).getByRole("button", { name: `Actions for ${email}` }),
  );
  await u.click(await screen.findByRole("menuitem", { name: item }));
};

describe("Members (server rules): list", () => {
  it("sends the search, filters, sort and page size to the server and shows what it returns", async () => {
    const w = world({
      // The server returns bob although he does not match what a client would test: no client filtering happens.
      users: [user("u2", "bob@acme.test", "publisher", { status: "active" })],
    });
    const fn = stub(w);
    renderPage({
      q: "zzz",
      role: "publisher,auditor",
      activity: "recent,never",
      sort: "active",
      dir: "desc",
    });
    expect(await screen.findByText("bob@acme.test")).toBeInTheDocument();
    const [url] = urlsOf(fn, "GET", "/api/v1/tenants/t1/users");
    const p = url!.searchParams;
    expect(p.get("limit")).toBe("100");
    expect(p.get("q")).toBe("zzz");
    expect(p.getAll("role")).toEqual(["publisher", "auditor"]);
    expect(p.getAll("activity")).toEqual(["active_30d", "never"]);
    expect(p.get("sort")).toBe("last_active_at");
    expect(p.get("dir")).toBe("desc");
  });

  it("asks for email order by default and refetches when the sort changes", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    await screen.findByText("bob@acme.test");
    const first = urlsOf(fn, "GET", "/api/v1/tenants/t1/users")[0]!;
    expect(first.searchParams.get("sort")).toBe("email");
    expect(first.searchParams.get("dir")).toBe("asc");
    await u.click(within(await table()).getByRole("button", { name: /Added/ }));
    await waitFor(() => {
      const all = urlsOf(fn, "GET", "/api/v1/tenants/t1/users");
      expect(all.at(-1)!.searchParams.get("sort")).toBe("created_at");
    });
  });

  it("shows Showing N of M and loads the next page with its cursor", async () => {
    const many = Array.from({ length: 5 }, (_, i) =>
      user(`m${i}`, `p${i}@acme.test`, "publisher"),
    );
    const fn = stub(world({ users: many, total: 5, pageSize: 2 }));
    const { user: u } = renderPage();
    expect(
      await screen.findByText("Showing 2 of 5 members"),
    ).toBeInTheDocument();
    await u.click(screen.getByRole("button", { name: "Load more members" }));
    expect(
      await screen.findByText("Showing 4 of 5 members"),
    ).toBeInTheDocument();
    const urls = urlsOf(fn, "GET", "/api/v1/tenants/t1/users");
    expect(urls.at(-1)!.searchParams.get("cursor")).toBe("2");
    await u.click(screen.getByRole("button", { name: "Load more members" }));
    await screen.findByText("p4@acme.test");
    expect(
      screen.queryByRole("button", { name: "Load more members" }),
    ).toBeNull();
  });

  it("shows status, sign-in providers and the display name", async () => {
    stub(world());
    renderPage();
    const t = await table();
    const ada = (
      await within(t).findByText("ada@acme.test", { selector: "a" })
    ).closest("[role=row]") as HTMLElement;
    expect(ada).toHaveTextContent("Ada Lovelace");
    expect(ada).toHaveTextContent("Active");
    expect(ada).toHaveTextContent("GitHub");
    const bob = within(t)
      .getByText("bob@acme.test", { selector: "a" })
      .closest("[role=row]") as HTMLElement;
    expect(bob).toHaveTextContent("Single sign-on");
    const cy = within(t)
      .getByText("cy@acme.test", { selector: "a" })
      .closest("[role=row]") as HTMLElement;
    expect(cy).toHaveTextContent("Not signed in yet");
  });

  it("asks for the server's email search, not role names", async () => {
    stub(world());
    renderPage();
    expect(
      await screen.findByPlaceholderText("Search by email"),
    ).toBeInTheDocument();
  });
});

describe("Members (server rules): drawer", () => {
  it("lists sessions and ends one, then refreshes", async () => {
    const w = world();
    const fn = stub(w);
    const { user: u } = renderPage({ member: "u1" });
    const drawer = await screen.findByRole("dialog", { name: /ada@acme.test/ });
    expect(
      await within(drawer).findByText("Chrome on macOS"),
    ).toBeInTheDocument();
    expect(within(drawer).getByText(/10\.0\.0\.1/)).toBeInTheDocument();
    expect(within(drawer).getByText("GitHub")).toBeInTheDocument();
    expect(within(drawer).getByText("ada-gh")).toBeInTheDocument();
    await u.click(
      within(drawer).getByRole("button", {
        name: /Revoke session: Chrome on macOS/,
      }),
    );
    await waitFor(() =>
      expect(writes(fn)).toContain(
        "DELETE /api/v1/tenants/t1/users/u1/sessions/s1",
      ),
    );
    expect(await screen.findByText("Session revoked")).toBeInTheDocument();
    expect(
      await within(drawer).findByText("No active sessions"),
    ).toBeInTheDocument();
    // Revoking every session stays available.
    expect(
      within(drawer).getByRole("button", { name: "Revoke sessions" }),
    ).toBeInTheDocument();
  });

  it("says when the deployment keeps no sessions to list", async () => {
    stub(world({ sessionsStatus: 404 }));
    renderPage({ member: "u1" });
    const drawer = await screen.findByRole("dialog", { name: /ada@acme.test/ });
    expect(
      await within(drawer).findByText(/doesn't keep browser sessions/),
    ).toBeInTheDocument();
  });

  it("reads the member's tokens with one filtered request and shows the count", async () => {
    const fn = stub(world());
    renderPage({ member: "u2" });
    const drawer = await screen.findByRole("dialog", { name: /bob@acme.test/ });
    expect(
      await within(drawer).findByText("ci-deploy (Publisher)"),
    ).toBeInTheDocument();
    expect(within(drawer).getByText("3 active tokens")).toBeInTheDocument();
    const tokenCalls = urlsOf(fn, "GET", "/api/v1/tenants/t1/tokens");
    expect(tokenCalls).toHaveLength(1);
    expect(tokenCalls[0]!.searchParams.get("created_by")).toBe("u2");
  });

  it("shows when they last signed in", async () => {
    stub(world());
    renderPage({ member: "u3" });
    const drawer = await screen.findByRole("dialog", { name: /cy@acme.test/ });
    expect(await within(drawer).findByText("Last sign-in")).toBeInTheDocument();
    expect(within(drawer).getByText("Not signed in yet")).toBeInTheDocument();
  });
});

describe("Members (server rules): add", () => {
  it("adds by email with the role in one call", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    const dialog = await openAdd(u);
    await u.click(within(dialog).getByRole("radio", { name: "Add by email" }));
    await u.type(within(dialog).getByLabelText(/^Email/), "new@acme.test");
    await u.click(within(dialog).getByRole("button", { name: "Add member" }));
    await waitFor(() =>
      expect(bodiesOf(fn, "POST", "/api/v1/tenants/t1/users")).toEqual([
        { email: "new@acme.test", role: "reader" },
      ]),
    );
    expect(
      await screen.findByText("Added new@acme.test as a member"),
    ).toBeInTheDocument();
    expect(writes(fn).filter((s) => s.startsWith("PUT"))).toEqual([]);
  });

  it("puts the server's 409 on the email field", async () => {
    stub(
      world({
        userPostError: () =>
          failure(409, "conflict", "this email is already a member", [
            { field: "email", message: "is already a member of this tenant" },
          ]),
      }),
    );
    const { user: u } = renderPage();
    const dialog = await openAdd(u);
    await u.click(within(dialog).getByRole("radio", { name: "Add by email" }));
    await u.type(within(dialog).getByLabelText(/^Email/), "new@acme.test");
    await u.click(within(dialog).getByRole("button", { name: "Add member" }));
    expect(
      (
        await within(dialog).findAllByText(
          "This email address already belongs to a member of this tenant.",
        )
      ).length,
    ).toBeGreaterThan(0);
    expect(dialog).toBeInTheDocument();
  });

  it("explains a role beyond the caller's own permissions on the role field", async () => {
    stub(
      world({
        userPostError: () =>
          failure(403, "permission_escalation", "you cannot grant", [
            { field: "permissions", message: "users:write" },
            { field: "permissions", message: "tokens:write" },
          ]),
      }),
    );
    const { user: u } = renderPage();
    const dialog = await openAdd(u);
    await u.click(within(dialog).getByRole("radio", { name: "Add by email" }));
    await u.type(within(dialog).getByLabelText(/^Email/), "new@acme.test");
    await u.click(within(dialog).getByRole("button", { name: "Add member" }));
    // Each refused permission key is listed on its own, in code font.
    expect(await within(dialog).findByText("users:write")).toBeInTheDocument();
    expect(within(dialog).getByText("tokens:write")).toBeInTheDocument();
    expect(
      within(dialog).getAllByText(/permissions you don't have/).length,
    ).toBeGreaterThan(0);
  });

  it("handles quota_exceeded in the dialog", async () => {
    stub(
      world({
        userPostError: () => failure(403, "quota_exceeded", "limit reached"),
      }),
    );
    const { user: u } = renderPage();
    const dialog = await openAdd(u);
    await u.click(within(dialog).getByRole("radio", { name: "Add by email" }));
    await u.type(within(dialog).getByLabelText(/^Email/), "new@acme.test");
    await u.click(within(dialog).getByRole("button", { name: "Add member" }));
    expect(
      (await within(dialog).findAllByText(/member limit is reached/)).length,
    ).toBeGreaterThan(0);
  });
});

describe("Members (server rules): change role and remove", () => {
  it("states what happens to sessions and tokens, with no sign-out advice", async () => {
    stub(world());
    renderPage({ edit: "u2" });
    const dialog = await screen.findByRole("dialog", {
      name: "Change role for bob@acme.test",
    });
    expect(dialog).toHaveTextContent(/applies to their open sessions/);
    expect(dialog).toHaveTextContent(
      /Tokens attributed to them in this tenant/,
    );
    expect(dialog).not.toHaveTextContent(
      /Revoke their sessions to end them now/,
    );
  });

  it("shows the last-admin refusal as the role field's message", async () => {
    stub(
      world({
        // Two admins on screen, so the client check passes and the server's 409 is what refuses.
        users: [
          user("u1", "ada@acme.test", "admin"),
          user("u2", "bob@acme.test", "admin"),
        ],
        rolePutError: () =>
          failure(409, "conflict", "cannot demote the last admin", [
            {
              field: "user_id",
              message: "is the only holder of the admin role",
            },
          ]),
      }),
    );
    const { user: u } = renderPage({ edit: "u2" });
    const dialog = await screen.findByRole("dialog", {
      name: "Change role for bob@acme.test",
    });
    await u.click(within(dialog).getByRole("combobox", { name: /^Role/ }));
    await u.click(await screen.findByRole("option", { name: "Reader" }));
    await u.click(within(dialog).getByRole("button", { name: "Change role" }));
    expect(
      (
        await within(dialog).findAllByText(
          /at least one member with the Admin role/,
        )
      ).length,
    ).toBeGreaterThan(0);
  });

  it("explains modifying a more powerful member as an escalation", async () => {
    stub(
      world({
        rolePutError: () =>
          failure(
            403,
            "permission_escalation",
            "you cannot change or remove a member whose role has permissions you do not hold yourself",
            [{ field: "permissions", message: "users:write" }],
          ),
      }),
    );
    const { user: u } = renderPage({ edit: "u2" });
    const dialog = await screen.findByRole("dialog", {
      name: "Change role for bob@acme.test",
    });
    await u.click(within(dialog).getByRole("combobox", { name: /^Role/ }));
    await u.click(await screen.findByRole("option", { name: "Reader" }));
    await u.click(within(dialog).getByRole("button", { name: "Change role" }));
    expect(
      (
        await within(dialog).findAllByText(
          /You can't change or remove a member whose role has a permission you don't have/,
        )
      ).length,
    ).toBeGreaterThan(0);
    expect(within(dialog).getByText("users:write")).toBeInTheDocument();
  });

  it("removes with one call and no sign-out checkbox, saying what is revoked", async () => {
    const fn = stub(world());
    const { user: u } = renderPage();
    await openMenu(u, "bob@acme.test", "Remove member");
    const dialog = await screen.findByRole("alertdialog");
    expect(
      within(dialog).queryByRole("checkbox", {
        name: "Revoke their sessions first",
      }),
    ).toBeNull();
    expect(dialog).toHaveTextContent(
      /revokes their browser sessions and the tokens attributed to them in this tenant/,
    );
    await u.type(within(dialog).getByRole("textbox"), "bob@acme.test");
    await u.click(
      within(dialog).getByRole("button", { name: "Remove member" }),
    );
    expect(
      await screen.findByText("Removed bob@acme.test"),
    ).toBeInTheDocument();
    expect(writes(fn)).toEqual(["DELETE /api/v1/tenants/t1/users/u2"]);
  });

  it("shows the server's refusals when removing", async () => {
    stub(
      world({
        removeError: () =>
          failure(409, "conflict", "cannot remove the last admin", [
            {
              field: "user_id",
              message: "is the only holder of the admin role",
            },
          ]),
      }),
    );
    const { user: u } = renderPage();
    await openMenu(u, "bob@acme.test", "Remove member");
    const dialog = await screen.findByRole("alertdialog");
    await u.type(within(dialog).getByRole("textbox"), "bob@acme.test");
    await u.click(
      within(dialog).getByRole("button", { name: "Remove member" }),
    );
    expect(
      (
        await within(dialog).findAllByText(
          /at least one member with the Admin role/,
        )
      ).length,
    ).toBeGreaterThan(0);
  });
});

describe("Members (server rules): seats and invites", () => {
  it("shows N of M members in the header", async () => {
    stub(world({ entitlements: { max_members: 10, member_count: 7 } }));
    renderPage();
    expect(await screen.findByText("7 of 10 members")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Add member" }),
    ).not.toHaveAttribute("aria-disabled", "true");
  });

  it("makes Add unavailable at the limit", async () => {
    stub(world({ entitlements: { max_members: 3, member_count: 3 } }));
    renderPage();
    expect(await screen.findByText("3 of 3 members")).toBeInTheDocument();
    await screen.findByText("bob@acme.test");
    expect(screen.getByRole("button", { name: "Add member" })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
  });

  it("a tenant admin without an organization role: the plan from the tenant's view, and no seat chip", async () => {
    const fn = stub(
      world({
        entitlements: { custom_roles: false, max_members: 10, member_count: 7 },
      }),
    );
    renderPage(
      {},
      {
        ...admin,
        permissions: [
          ...admin.permissions.filter((p) => p !== "entitlements:read"),
          "tenants:read",
        ],
      },
    );
    await screen.findByText("bob@acme.test");
    const urls = () =>
      fn.mock.calls.map(([u]) => new URL(String(u), "http://x").pathname);
    await waitFor(() =>
      expect(urls()).toContain("/api/v1/tenants/t1/entitlements"),
    );
    expect(urls()).not.toContain("/api/v1/organizations/o1/entitlements");
    // Seats belong to the organization route: none are shown from the tenant's view.
    expect(screen.queryByText(/of \d+ members/)).toBeNull();
    // The plan is known and lacks custom roles, so the custom roles aren't asked for.
    expect(urls()).not.toContain("/api/v1/tenants/t1/roles");
  });

  it("shows no seat count without a limit", async () => {
    stub(world({ entitlements: { max_members: 0, member_count: 3 } }));
    renderPage();
    await screen.findByText("bob@acme.test");
    expect(screen.queryByText(/of \d+ members/)).toBeNull();
  });

  it("shows who invited and an Expired tag", async () => {
    stub(world());
    renderPage();
    const invites = await screen.findByRole("table", {
      name: "Pending invites",
    });
    const octocat = (await within(invites).findByText("octocat")).closest(
      "[role=row]",
    ) as HTMLElement;
    expect(octocat).toHaveTextContent("ada@acme.test");
    expect(octocat).not.toHaveTextContent("Expired");
    const stale = within(invites)
      .getByText("stale-login")
      .closest("[role=row]") as HTMLElement;
    expect(stale).toHaveTextContent("Expired");
  });
});

describe("Members (server rules): accessibility", () => {
  it("has no axe violations with the new columns and the drawer", async () => {
    stub(world({ entitlements: { max_members: 10, member_count: 7 } }));
    const { container } = renderPage({ member: "u1" });
    await screen.findByRole("dialog", { name: /ada@acme.test/ });
    await screen.findByText("Chrome on macOS");
    expect(await axe(container)).toHaveNoViolations();
  });
});
