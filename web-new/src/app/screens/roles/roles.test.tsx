import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { axe, renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { PermissionInfo, RoleRecord } from "../../lib/types-roles";
import { Roles } from "./roles";
import type { RolesSearch } from "./roles-state";

const admin: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "roles:read",
    "roles:write",
    "users:read",
    "artifacts:read",
    "upstreams:read",
    "upstreams:write",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  login: "ada",
  name: "Ada",
};
const viewer: Me = { ...admin, permissions: ["roles:read"] };

const CATALOG: PermissionInfo[] = [
  { key: "artifacts:read", description: "Browse cached artifacts" },
  { key: "upstreams:read", description: "See upstream registries" },
  { key: "upstreams:write", description: "Change upstream registries" },
  { key: "tokens:write", description: "Create tokens for others" },
  { key: "org_settings:write", description: "Organization settings" },
];

const at = "2026-03-01T10:00:00Z";
const mk = (
  over: Partial<RoleRecord> & { id: string; name: string },
): RoleRecord => ({
  is_system: false,
  permissions: [],
  created_at: at,
  updated_at: at,
  ...over,
});
const ROLES: RoleRecord[] = [
  mk({
    id: "r-admin",
    name: "admin",
    is_system: true,
    permissions: [
      "artifacts:read",
      "upstreams:read",
      "upstreams:write",
      "tokens:write",
    ],
  }),
  mk({
    id: "r-member",
    name: "member",
    is_system: true,
    permissions: ["artifacts:read", "upstreams:read"],
  }),
  mk({
    id: "r-bot",
    name: "Deploy bot",
    description: "CI pushes",
    permissions: ["artifacts:read"],
  }),
  mk({ id: "r-spare", name: "Spare", permissions: [] }),
];

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

interface World {
  roles?: RoleRecord[];
  entitled?: boolean;
  rolesStatus?: number;
  /** role name -> members */
  members?: Record<string, number>;
  deleteStatus?: number;
  postStatus?: number;
  /** A newer server: role name -> counts the roles endpoints carry themselves. */
  serverCounts?: Record<string, { members: number; tokens: number }>;
  /** A full error body for POST (overrides postStatus). */
  postError?: {
    status: number;
    code: string;
    message: string;
    details?: { field: string; message: string }[];
  };
}

function stubApi(world: World = {}) {
  const roles = [...(world.roles ?? ROLES)];
  const withCounts = (r: RoleRecord): RoleRecord => {
    const c = world.serverCounts
      ? (world.serverCounts[r.name] ?? { members: 0, tokens: 0 })
      : undefined;
    return c ? { ...r, member_count: c.members, token_count: c.tokens } : r;
  };
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const p = url.pathname;
    const method = init?.method ?? "GET";
    if (p === "/api/v1/organizations/o1/entitlements")
      return json({ custom_roles: world.entitled ?? true });
    if (p === "/api/v1/permissions") return json({ data: CATALOG });
    if (p === "/api/v1/tenants/t1/users") {
      const rows = Object.entries(world.members ?? {}).flatMap(([role, n]) =>
        Array.from({ length: n }, () => ({ role })),
      );
      return json({ data: rows, meta: { has_more: false } });
    }
    if (p === "/api/v1/tenants/t1/roles") {
      if (method === "POST") {
        if (world.postError)
          return json(
            {
              error: {
                code: world.postError.code,
                message: world.postError.message,
                details: world.postError.details,
              },
            },
            world.postError.status,
          );
        if (world.postStatus)
          return json(
            {
              error: {
                code: "conflict",
                message: "a role with this name already exists for this tenant",
              },
            },
            world.postStatus,
          );
        const body = JSON.parse(String(init?.body));
        const created = mk({ id: "r-new", ...body });
        roles.push(created);
        return json(created, 201);
      }
      if (world.rolesStatus)
        return json(
          { error: { code: "internal", message: "boom" } },
          world.rolesStatus,
        );
      return json({ data: roles.map(withCounts) });
    }
    const m = p.match(/^\/api\/v1\/tenants\/t1\/roles\/(.+)$/);
    if (m) {
      const i = roles.findIndex((r) => r.id === m[1]);
      if (method === "PUT") {
        const body = JSON.parse(String(init?.body));
        roles[i] = { ...roles[i]!, ...body };
        return json(roles[i]);
      }
      if (method === "DELETE") {
        if (world.deleteStatus)
          return json(
            {
              error: {
                code: "conflict",
                message: "role is still assigned to a membership or token",
              },
            },
            world.deleteStatus,
          );
        roles.splice(i, 1);
        return new Response(null, { status: 204 });
      }
    }
    return json({}, 404);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

const calls = (fn: ReturnType<typeof stubApi>, method: string, path: string) =>
  fn.mock.calls
    .filter(
      ([url, init]) =>
        new URL(String(url), "http://x").pathname === path &&
        ((init as RequestInit | undefined)?.method ?? "GET") === method,
    )
    .map(([, init]) =>
      JSON.parse(String((init as RequestInit | undefined)?.body ?? "null")),
    );

/** The URL state lives in a wrapper, as the route's does. */
function Harness({
  me,
  start,
  spy,
}: {
  me: Me;
  start: RolesSearch;
  spy?: (s: RolesSearch) => void;
}) {
  const [search, setSearch] = useState<RolesSearch>(start);
  return (
    <AuthProvider me={me}>
      <Roles
        search={search}
        onSearchChange={(patch) =>
          setSearch((prev) => {
            const next = { ...prev, ...patch };
            spy?.(next);
            return next;
          })
        }
      />
    </AuthProvider>
  );
}

function renderRoles(
  me: Me = admin,
  start: RolesSearch = {},
  spy?: (s: RolesSearch) => void,
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <Harness me={me} start={start} spy={spy} />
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
afterEach(() => vi.unstubAllGlobals());

/** The form page: its h1 names it, the form is the page's one form. */
async function formPage(title: RegExp) {
  await screen.findByRole("heading", { level: 1, name: title });
  return document.querySelector('form[data-variant="page"]') as HTMLElement;
}

const option = (name: RegExp | string) => screen.findByRole("option", { name });

describe("Roles: list and detail", () => {
  it("lists system and custom roles with tags, counts and member totals; the first role is open", async () => {
    stubApi({ members: { admin: 2, "Deploy bot": 1 } });
    renderRoles();
    const list = await screen.findByRole("listbox", { name: "Roles" });
    expect(within(list).getAllByRole("option")).toHaveLength(4);
    expect(await option(/admin/)).toHaveAttribute("aria-selected", "true");
    expect(await option(/Deploy bot/)).toHaveTextContent("Custom");
    expect(await option(/Deploy bot/)).toHaveTextContent("1 permission");
    await waitFor(async () =>
      expect(await option(/admin/)).toHaveTextContent("2 members"),
    );
    const detail = document.querySelector(
      '[data-slot="role-detail"]',
    ) as HTMLElement;
    // admin's four keys, grouped by resource; org-scoped keys are never listed.
    expect(
      within(detail).getByRole("heading", { name: /^Upstreams/ }),
    ).toBeInTheDocument();
    expect(within(detail).getByText("tokens:write")).toBeInTheDocument();
    expect(within(detail).getByText(/fixed at every plan/)).toBeInTheDocument();
    expect(
      within(detail).getByRole("button", { name: "Duplicate" }),
    ).toBeInTheDocument();
    expect(within(detail).queryByRole("button", { name: "Edit" })).toBeNull();
  });

  it("selecting a role writes it to the URL state and shows its permissions and times", async () => {
    stubApi();
    const spy = vi.fn();
    const { user } = renderRoles(admin, {}, spy);
    await user.click(await option(/Deploy bot/));
    expect(spy).toHaveBeenLastCalledWith(
      expect.objectContaining({ role: "r-bot" }),
    );
    const detail = document.querySelector(
      '[data-slot="role-detail"]',
    ) as HTMLElement;
    expect(
      await within(detail).findByText("artifacts:read"),
    ).toBeInTheDocument();
    expect(within(detail).getByText("CI pushes")).toBeInTheDocument();
    expect(detail.querySelector('[data-slot="timestamp"]')).not.toBeNull();
    expect(
      within(detail).getByRole("button", { name: "Edit" }),
    ).toBeInTheDocument();
  });

  it("searches roles by name, then by a permission they grant (which also narrows the open role)", async () => {
    stubApi();
    const { user } = renderRoles();
    await option(/admin/);
    const search = screen.getByRole("searchbox", {
      name: "Search roles and permissions",
    });
    await user.type(search, "spare{Enter}");
    await waitFor(() => expect(screen.getAllByRole("option")).toHaveLength(1));
    await user.clear(search);
    await user.type(search, "tokens:write{Enter}");
    await waitFor(() => expect(screen.getAllByRole("option")).toHaveLength(1));
    const detail = document.querySelector(
      '[data-slot="role-detail"]',
    ) as HTMLElement;
    expect(within(detail).getByText("tokens:write")).toBeInTheDocument();
    expect(within(detail).queryByText("artifacts:read")).toBeNull();
    await user.clear(search);
    await user.type(search, "zzz{Enter}");
    expect(await screen.findByText("No roles match")).toBeInTheDocument();
  });

  it("says so when the role in the URL does not exist", async () => {
    stubApi();
    renderRoles(admin, { role: "gone" });
    expect(
      await screen.findByText("That role doesn't exist"),
    ).toBeInTheDocument();
  });

  it("shows a role with no permissions", async () => {
    stubApi();
    renderRoles(admin, { role: "r-spare" });
    expect(
      await screen.findByText("This role grants nothing."),
    ).toBeInTheDocument();
  });
});

describe("Roles: states", () => {
  it("locked without the custom_roles entitlement: no roles are requested", async () => {
    const fn = stubApi({ entitled: false });
    renderRoles();
    expect(
      await screen.findByText("Roles aren't in your plan"),
    ).toBeInTheDocument();
    expect(calls(fn, "GET", "/api/v1/tenants/t1/roles")).toHaveLength(0);
    expect(screen.queryByRole("button", { name: "Create role" })).toBeNull();
  });

  it("locked when the roles route is missing (a build without the routes)", async () => {
    stubApi({ rolesStatus: 404 });
    renderRoles();
    expect(
      await screen.findByText("Roles aren't in your plan"),
    ).toBeInTheDocument();
  });

  it("forbidden without roles:read", async () => {
    const fn = stubApi();
    renderRoles({ ...admin, permissions: ["artifacts:read"] });
    expect(await screen.findByText("You can't view roles")).toBeInTheDocument();
    expect(calls(fn, "GET", "/api/v1/tenants/t1/roles")).toHaveLength(0);
  });

  it("error with a retry", async () => {
    stubApi({ rolesStatus: 500 });
    renderRoles();
    expect(await screen.findByText(/Couldn't load roles/)).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Try again" }),
    ).toBeInTheDocument();
  });

  it("read-only without roles:write: create, duplicate and edit are unavailable with a reason", async () => {
    stubApi();
    const { user } = renderRoles(viewer, { role: "r-bot" });
    await screen.findByText("artifacts:read");
    const create = screen.getByRole("button", { name: "Create role" });
    expect(create).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByRole("button", { name: "Edit" })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
    await user.click(screen.getByRole("button", { name: "Duplicate" }));
    expect(
      screen.queryByRole("heading", { name: /Create custom role/ }),
    ).toBeNull();
    // Without users:read the member count says why it is missing.
    expect(
      screen.getByText(/needs `users:read`|needs users:read/),
    ).toBeInTheDocument();
  });
});

describe("Roles: create, duplicate, edit", () => {
  it("create validates the name, then saves the chosen permissions and selects the new role", async () => {
    const fn = stubApi();
    const { user } = renderRoles();
    await option(/admin/);
    await user.click(screen.getByRole("button", { name: "Create role" }));
    const dialog = await formPage(/Create custom role/);

    await user.click(
      within(dialog).getByRole("button", { name: "Create role" }),
    );
    expect(
      await within(dialog).findAllByText("Enter a name for the role."),
    ).not.toHaveLength(0);

    await user.clear(within(dialog).getByLabelText(/^Name/));
    await user.type(within(dialog).getByLabelText(/^Name/), "ADMIN");
    await user.click(
      within(dialog).getByRole("button", { name: "Create role" }),
    );
    expect(
      (await within(dialog).findAllByText(/already uses this name/)).length,
    ).toBeGreaterThan(0);

    await user.clear(within(dialog).getByLabelText(/^Name/));
    await user.type(within(dialog).getByLabelText(/^Name/), "Release");
    await user.click(
      within(dialog).getByRole("button", {
        name: "Select every Upstreams & credentials permission shown",
      }),
    );
    expect(within(dialog).getByText(/2 of 4 selected/)).toBeInTheDocument();
    await user.click(
      within(dialog).getByRole("button", { name: "Create role" }),
    );

    await waitFor(() =>
      expect(calls(fn, "POST", "/api/v1/tenants/t1/roles")).toHaveLength(1),
    );
    expect(calls(fn, "POST", "/api/v1/tenants/t1/roles")[0]).toEqual({
      name: "Release",
      permissions: ["upstreams:read", "upstreams:write"],
    });
    expect(
      await screen.findByText("Created role Release", {}, { timeout: 4000 }),
    ).toBeInTheDocument();
    await screen.findByRole("heading", { level: 1, name: "Roles" });
    expect(await option(/Release/)).toHaveAttribute("aria-selected", "true");
  });

  it("offers only the assignable catalog and notes a permission the person does not hold", async () => {
    stubApi();
    const { user } = renderRoles();
    await option(/admin/);
    await user.click(screen.getByRole("button", { name: "Create role" }));
    const dialog = await formPage(/Create custom role/);
    expect(within(dialog).queryByText("org_settings:write")).toBeNull();
    await user.click(
      within(dialog).getByRole("checkbox", { name: /tokens:write/ }),
    );
    expect(
      within(dialog).getByText(/You do not hold tokens:write yourself/),
    ).toBeInTheDocument();
  });

  it("warns when write is picked without read", async () => {
    stubApi();
    const { user } = renderRoles();
    await option(/admin/);
    await user.click(screen.getByRole("button", { name: "Create role" }));
    const dialog = await formPage(/Create custom role/);
    await user.click(
      within(dialog).getByRole("checkbox", { name: /upstreams:write/ }),
    );
    expect(
      within(dialog).getByText(/upstreams:write without the matching read/),
    ).toBeInTheDocument();
  });

  it("filters the picker without losing what is selected", async () => {
    const fn = stubApi();
    const { user } = renderRoles();
    await option(/admin/);
    await user.click(screen.getByRole("button", { name: "Create role" }));
    const dialog = await formPage(/Create custom role/);
    await user.click(
      within(dialog).getByRole("checkbox", { name: /artifacts:read/ }),
    );
    await user.type(
      within(dialog).getByRole("searchbox", { name: "Filter the catalog" }),
      "tokens{Enter}",
    );
    // Enter in the filter does not submit the form.
    expect(calls(fn, "POST", "/api/v1/tenants/t1/roles")).toHaveLength(0);
    await user.type(within(dialog).getByLabelText(/^Name/), "Kept");
    await user.click(
      within(dialog).getByRole("button", { name: "Create role" }),
    );
    await waitFor(() =>
      expect(calls(fn, "POST", "/api/v1/tenants/t1/roles")).toHaveLength(1),
    );
    expect(
      calls(fn, "POST", "/api/v1/tenants/t1/roles")[0].permissions,
    ).toEqual(["artifacts:read"]);
  });

  it("duplicate starts from a system role and says what differs from it", async () => {
    const fn = stubApi();
    const { user } = renderRoles(admin, { role: "r-member" });
    await user.click(await screen.findByRole("button", { name: "Duplicate" }));
    const dialog = await formPage(/Create custom role/);
    expect(
      within(dialog).getByText(/Compared with member/),
    ).toBeInTheDocument();
    expect(within(dialog).getByText(/No difference/)).toBeInTheDocument();
    await user.click(
      within(dialog).getByRole("checkbox", { name: /upstreams:read/ }),
    );
    expect(within(dialog).getByText(/1 removed/)).toBeInTheDocument();
    await user.type(within(dialog).getByLabelText(/^Name/), "Member plus");
    await user.click(
      within(dialog).getByRole("button", { name: "Create role" }),
    );
    await waitFor(() =>
      expect(calls(fn, "POST", "/api/v1/tenants/t1/roles")).toHaveLength(1),
    );
    expect(calls(fn, "POST", "/api/v1/tenants/t1/roles")[0]).toEqual({
      name: "Member plus",
      permissions: ["artifacts:read"],
    });
  });

  it("edit has nothing to save until something changes, then PUTs the full replacement", async () => {
    const fn = stubApi();
    const { user } = renderRoles(admin, { role: "r-bot" });
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    const dialog = await formPage(/Edit Deploy bot/);
    expect(
      within(dialog).getByRole("button", { name: "Save changes" }),
    ).toHaveAttribute("aria-disabled", "true");
    await user.click(
      within(dialog).getByRole("checkbox", { name: /upstreams:read/ }),
    );
    expect(within(dialog).getByText(/1 added/)).toBeInTheDocument();
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(calls(fn, "PUT", "/api/v1/tenants/t1/roles/r-bot")).toHaveLength(
        1,
      ),
    );
    expect(calls(fn, "PUT", "/api/v1/tenants/t1/roles/r-bot")[0]).toEqual({
      name: "Deploy bot",
      description: "CI pushes",
      permissions: ["artifacts:read", "upstreams:read"],
    });
    expect(
      await screen.findByText("Saved role Deploy bot", {}, { timeout: 4000 }),
    ).toBeInTheDocument();
  });

  it("asks before discarding unsaved changes, and Cancel on a clean form just closes", async () => {
    stubApi();
    const { user } = renderRoles();
    await option(/admin/);
    await user.click(screen.getByRole("button", { name: "Create role" }));
    const form = await formPage(/Create custom role/);
    await user.click(within(form).getByRole("button", { name: "Cancel" }));
    await screen.findByRole("heading", { level: 1, name: "Roles" });

    await user.click(screen.getByRole("button", { name: "Create role" }));
    const again = await formPage(/Create custom role/);
    await user.type(within(again).getByLabelText(/^Name/), "Half done");
    expect(within(again).getByText("Unsaved changes")).toBeInTheDocument();
    await user.click(within(again).getByRole("button", { name: "Cancel" }));
    const keep = await screen.findByRole("button", { name: /Keep editing/ });
    await user.click(keep);
    expect(
      screen.getByRole("heading", { level: 1, name: /Create custom role/ }),
    ).toBeInTheDocument();
    await user.click(within(again).getByRole("button", { name: "Cancel" }));
    await user.click(await screen.findByRole("button", { name: /Discard/ }));
    await screen.findByRole("heading", { level: 1, name: "Roles" });
  });

  it("ignores form=edit for a system role and without roles:write", async () => {
    stubApi();
    renderRoles(admin, { role: "r-admin", form: "edit" });
    await screen.findByRole("heading", { level: 1, name: "Roles" });
  });

  it("shows the server's message when saving fails and keeps the form", async () => {
    stubApi({ postStatus: 409 });
    const { user } = renderRoles();
    await option(/admin/);
    await user.click(screen.getByRole("button", { name: "Create role" }));
    const dialog = await formPage(/Create custom role/);
    await user.type(within(dialog).getByLabelText(/^Name/), "Taken elsewhere");
    await user.click(
      within(dialog).getByRole("button", { name: "Create role" }),
    );
    expect(
      (await within(dialog).findAllByText(/already uses this name/)).length,
    ).toBeGreaterThan(0);
    expect(
      screen.getByRole("heading", { level: 1, name: /Create custom role/ }),
    ).toBeInTheDocument();
  });
});

describe("Roles: delete", () => {
  it("confirms, deletes and clears the selection", async () => {
    const fn = stubApi();
    const { user } = renderRoles(admin, { role: "r-spare" });
    await screen.findByText("This role grants nothing.");
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(
      await screen.findByRole("menuitem", { name: "Delete role" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    expect(
      within(dialog).getByText(/refused while a member or token holds it/),
    ).toBeInTheDocument();
    await user.click(
      within(dialog).getByRole("button", { name: "Delete role" }),
    );
    await waitFor(() =>
      expect(
        calls(fn, "DELETE", "/api/v1/tenants/t1/roles/r-spare"),
      ).toHaveLength(1),
    );
    expect(
      await screen.findByText("Deleted role Spare", {}, { timeout: 4000 }),
    ).toBeInTheDocument();
  });

  it("is unavailable while members hold the role", async () => {
    stubApi({ members: { "Deploy bot": 3 } });
    const { user } = renderRoles(admin, { role: "r-bot" });
    await waitFor(() =>
      expect(screen.getByText("3 members")).toBeInTheDocument(),
    );
    await user.click(screen.getByRole("button", { name: "More actions" }));
    expect(
      await screen.findByRole("menuitem", { name: "Delete role" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("explains a refusal from the server (a token still holds it)", async () => {
    stubApi({ deleteStatus: 409 });
    const { user } = renderRoles(admin, { role: "r-spare" });
    await screen.findByText("This role grants nothing.");
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(
      await screen.findByRole("menuitem", { name: "Delete role" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    await user.click(
      within(dialog).getByRole("button", { name: "Delete role" }),
    );
    expect(
      await within(dialog).findByText(/Someone still holds this role/),
    ).toBeInTheDocument();
  });
});

describe("Roles: server counts (newer server)", () => {
  it("shows member and token counts from the roles response and reads no user list", async () => {
    const fn = stubApi({
      serverCounts: {
        "Deploy bot": { members: 2, tokens: 5 },
        admin: { members: 1, tokens: 0 },
      },
    });
    renderRoles(admin, { role: "r-bot" });
    expect(await screen.findByText("5 tokens")).toBeInTheDocument();
    expect(
      screen.getByText("2 members", { selector: "dd, dd *" }),
    ).toBeInTheDocument();
    expect(
      screen.queryByText(/Tokens that use this role are not counted/),
    ).toBeNull();
    expect(calls(fn, "GET", "/api/v1/tenants/t1/users")).toHaveLength(0);
  });

  it("makes Delete unavailable with the reason when only tokens hold the role", async () => {
    stubApi({ serverCounts: { "Deploy bot": { members: 0, tokens: 2 } } });
    const { user } = renderRoles(admin, { role: "r-bot" });
    await screen.findByText("2 tokens");
    await user.click(screen.getByRole("button", { name: "More actions" }));
    const item = await screen.findByRole("menuitem", { name: "Delete role" });
    expect(item).toHaveAttribute("aria-disabled", "true");
    await user.hover(item);
    expect(
      await screen.findByText(/2 tokens hold this role/),
    ).toBeInTheDocument();
  });

  it("an older server still gets the client-side member count and the token caveat", async () => {
    stubApi({ members: { "Deploy bot": 2 } });
    renderRoles(admin, { role: "r-bot" });
    await waitFor(() =>
      expect(screen.getByText("2 members")).toBeInTheDocument(),
    );
    expect(
      screen.getByText(/Tokens that use this role are not counted/),
    ).toBeInTheDocument();
  });
});

describe("Roles: server errors on save", () => {
  async function fillAndSave(
    user: ReturnType<typeof renderRoles>["user"],
    name: string,
  ) {
    await option(/admin/);
    await user.click(screen.getByRole("button", { name: "Create role" }));
    const form = await formPage(/Create custom role/);
    await user.type(within(form).getByLabelText(/^Name/), name);
    await user.click(
      within(form).getByRole("checkbox", { name: /tokens:write/ }),
    );
    await user.click(within(form).getByRole("button", { name: "Create role" }));
    return form;
  }

  it("maps 403 permission_escalation to an alert on the picker listing the keys, cleared by the next change", async () => {
    stubApi({
      postError: {
        status: 403,
        code: "permission_escalation",
        message: "you cannot grant permissions you do not hold yourself",
        details: [{ field: "permissions", message: "tokens:write" }],
      },
    });
    const { user } = renderRoles();
    const form = await fillAndSave(user, "Release");
    const alert = await within(form).findByText(
      /The server refused tokens:write/,
    );
    expect(alert).toBeInTheDocument();
    expect(
      form.querySelector('[data-slot="permission-picker"]'),
    ).not.toBeNull();
    await user.click(
      within(form).getByRole("checkbox", { name: /tokens:write/ }),
    );
    expect(within(form).queryByText(/The server refused/)).toBeNull();
  });

  it("maps a 409 on the name to the name field", async () => {
    stubApi({
      postError: {
        status: 409,
        code: "conflict",
        message: "a role with this name already exists",
        details: [{ field: "name", message: "already used" }],
      },
    });
    const { user } = renderRoles();
    const form = await fillAndSave(user, "Release");
    expect(
      (await within(form).findAllByText(/already uses this name/)).length,
    ).toBeGreaterThan(0);
    expect(within(form).getByLabelText(/^Name/)).toHaveAttribute(
      "aria-invalid",
      "true",
    );
  });

  it("maps a 422 on the name to the name field", async () => {
    stubApi({
      postError: {
        status: 422,
        code: "validation_error",
        message: "name must be at most 64 characters",
        details: [{ field: "name", message: "must be at most 64 characters" }],
      },
    });
    const { user } = renderRoles();
    const form = await fillAndSave(user, "Release");
    expect(
      (await within(form).findAllByText("Name must be at most 64 characters."))
        .length,
    ).toBeGreaterThan(0);
  });
});

describe("Roles: permission picker layout", () => {
  it("draws each group as a fieldset with the old group title as its legend, key in mono and a description under it", async () => {
    stubApi();
    const { user } = renderRoles();
    await option(/admin/);
    await user.click(screen.getByRole("button", { name: "Create role" }));
    const form = await formPage(/Create custom role/);
    const group = within(form).getByRole("group", {
      name: /^Upstreams & credentials/,
    });
    expect(group.tagName).toBe("FIELDSET");
    expect(group.querySelector("legend")).toHaveTextContent("0 of 2");
    const first = within(group).getByRole("checkbox", {
      name: /upstreams:read/,
    });
    expect(first).toBeInTheDocument();
    expect(group.querySelector("code")).toHaveClass("font-semibold");
    // Groups come in the old console's order.
    const titles = [
      ...form.querySelectorAll('[data-slot="permission-picker"] legend'),
    ].map((l) => l.firstChild?.textContent);
    expect(titles).toEqual([
      "Identity & access",
      "Upstreams & credentials",
      "Artifacts & publishing",
    ]);
  });

  it("select all becomes Clear once every shown row is picked, and the count follows", async () => {
    stubApi();
    const { user } = renderRoles();
    await option(/admin/);
    await user.click(screen.getByRole("button", { name: "Create role" }));
    const form = await formPage(/Create custom role/);
    const group = within(form).getByRole("group", {
      name: /^Upstreams & credentials/,
    });
    await user.click(
      within(group).getByRole("button", { name: /Select every/ }),
    );
    expect(group.querySelector("legend")).toHaveTextContent("2 of 2");
    await user.click(
      within(group).getByRole("button", { name: /Clear every/ }),
    );
    expect(group.querySelector("legend")).toHaveTextContent("0 of 2");
  });

  it("has no axe violations on the form page", async () => {
    stubApi();
    const { user, container } = renderRoles();
    await option(/admin/);
    await user.click(screen.getByRole("button", { name: "Create role" }));
    await formPage(/Create custom role/);
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Roles: accessibility", () => {
  it("has no axe violations on the workspace", async () => {
    stubApi({ members: { admin: 1 } });
    const { container } = renderRoles();
    await option(/admin/);
    expect(await axe(container)).toHaveNoViolations();
  });
});
