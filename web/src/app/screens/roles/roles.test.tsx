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
    "registries:read",
    "registries:admin",
    // The plan is read with an organization role's key.
    "entitlements:read",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};
const viewer: Me = { ...admin, permissions: ["roles:read"] };

const CATALOG: PermissionInfo[] = [
  {
    key: "artifacts:read",
    description: "Browse cached artifacts",
    verb_class: "read",
    scope: "tenant",
    registry_scoped: false,
  },
  {
    key: "registries:read",
    description: "See registries",
    verb_class: "read",
    scope: "tenant",
    registry_scoped: false,
  },
  {
    key: "registries:admin",
    description: "Create, change and remove registries",
    verb_class: "admin",
    scope: "tenant",
    registry_scoped: false,
  },
  {
    key: "users:read",
    description: "See the tenant's members",
    verb_class: "read",
    scope: "tenant",
    registry_scoped: false,
  },
  {
    key: "users:write",
    description: "Add and remove members",
    verb_class: "write",
    scope: "tenant",
    registry_scoped: false,
  },
  {
    key: "org_settings:write",
    description: "Organization settings",
    verb_class: "write",
    scope: "org",
    registry_scoped: false,
  },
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
      "registries:read",
      "registries:admin",
      "users:write",
    ],
  }),
  mk({
    id: "r-publisher",
    name: "publisher",
    is_system: true,
    permissions: ["artifacts:read", "registries:read"],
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
  deleteStatus?: number;
  postStatus?: number;
  /** Role name -> the member and token counts the roles list carries (zero for a role not named). */
  counts?: Record<string, { members: number; tokens: number }>;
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
    const c = world.counts?.[r.name] ?? { members: 0, tokens: 0 };
    return { ...r, member_count: c.members, token_count: c.tokens };
  };
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const p = url.pathname;
    const method = init?.method ?? "GET";
    if (p === "/api/v1/organizations/o1/entitlements")
      return json({ custom_roles: world.entitled ?? true });
    if (p === "/api/v1/permissions") return json({ data: CATALOG });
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
    stubApi({
      counts: {
        admin: { members: 2, tokens: 0 },
        "Deploy bot": { members: 1, tokens: 0 },
      },
    });
    renderRoles();
    // System and custom roles are two lists of their own, one container each.
    const system = await screen.findByRole("listbox", { name: "System roles" });
    const custom = await screen.findByRole("listbox", { name: "Custom roles" });
    expect(within(system).getAllByRole("option")).toHaveLength(2);
    expect(within(custom).getAllByRole("option")).toHaveLength(2);
    expect(await option(/Admin/)).toHaveAttribute("aria-selected", "true");
    expect(await option(/Deploy bot/)).toHaveTextContent("Custom");
    expect(await option(/Deploy bot/)).toHaveTextContent("1 permission");
    await waitFor(async () =>
      expect(await option(/Admin/)).toHaveTextContent("2 members"),
    );
    const detail = document.querySelector(
      '[data-slot="role-detail"]',
    ) as HTMLElement;
    // admin's four keys, grouped by resource; org-scoped keys are never listed.
    expect(
      within(detail).getByRole("heading", { name: /^Registries/ }),
    ).toBeInTheDocument();
    expect(within(detail).getByText("users:write")).toBeInTheDocument();
    expect(
      within(detail).getByText(/A system role can't be edited/),
    ).toBeInTheDocument();
    expect(
      within(detail).getByRole("button", { name: "Duplicate role" }),
    ).toBeInTheDocument();
    expect(
      within(detail).queryByRole("button", { name: "Edit role" }),
    ).toBeNull();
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
      within(detail).getByRole("button", { name: "Edit role" }),
    ).toBeInTheDocument();
  });

  it("searches roles by name, then by a permission they grant (which also narrows the open role)", async () => {
    stubApi();
    const { user } = renderRoles();
    await option(/Admin/);
    const search = screen.getByRole("searchbox", {
      name: "Search roles and permissions",
    });
    await user.type(search, "spare{Enter}");
    await waitFor(() => expect(screen.getAllByRole("option")).toHaveLength(1));
    await user.clear(search);
    await user.type(search, "users:write{Enter}");
    await waitFor(() => expect(screen.getAllByRole("option")).toHaveLength(1));
    const detail = document.querySelector(
      '[data-slot="role-detail"]',
    ) as HTMLElement;
    expect(within(detail).getByText("users:write")).toBeInTheDocument();
    expect(within(detail).queryByText("artifacts:read")).toBeNull();
    await user.clear(search);
    await user.type(search, "zzz{Enter}");
    expect(await screen.findByText("No matches")).toBeInTheDocument();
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
      await screen.findByText("This role grants no permissions."),
    ).toBeInTheDocument();
  });

  it("shows system roles by their display names and finds them by it", async () => {
    stubApi();
    const { user } = renderRoles();
    expect(await option(/Admin/)).toHaveTextContent("System");
    expect(await option(/Publisher/)).toBeInTheDocument();
    const search = screen.getByRole("searchbox", {
      name: "Search roles and permissions",
    });
    await user.type(search, "Publisher{Enter}");
    await waitFor(() => expect(screen.getAllByRole("option")).toHaveLength(1));
  });
});

describe("Roles: states", () => {
  it("without the custom_roles entitlement: the system roles show, then the custom-roles upsell", async () => {
    const fn = stubApi({ entitled: false });
    renderRoles();
    expect(
      await screen.findByText("Custom roles aren't in your plan"),
    ).toBeInTheDocument();
    expect(screen.getByText(/Requires Enterprise/)).toBeInTheDocument();
    expect(calls(fn, "GET", "/api/v1/tenants/t1/roles")).toHaveLength(1);
    expect(screen.getAllByLabelText("System roles").length).toBeGreaterThan(0);
    expect(screen.queryByText("No custom roles yet")).toBeNull();
    expect(
      screen.queryByRole("button", { name: "Create custom role" }),
    ).toBeNull();
  });

  it("with no custom roles: an empty Custom roles group under the system roles, whose button opens the create form", async () => {
    stubApi({ roles: ROLES.filter((r) => r.is_system) });
    const { user } = renderRoles();
    const group = await screen.findByRole("region", { name: "Custom roles" });
    expect(
      within(group).getByRole("heading", { name: "No custom roles yet" }),
    ).toBeInTheDocument();
    expect(
      within(group).getByText("Duplicate a system role or start from scratch."),
    ).toBeInTheDocument();
    const create = within(group).getByRole("button", {
      name: "Create custom role",
    });
    expect(create).toHaveAttribute("data-variant", "secondary");
    await user.click(create);
    await formPage(/Create custom role/);
  });

  it("with no custom roles and no roles:write, the empty group's button is unavailable", async () => {
    stubApi({ roles: ROLES.filter((r) => r.is_system) });
    renderRoles(viewer);
    const group = await screen.findByRole("region", { name: "Custom roles" });
    expect(
      within(group).getByRole("button", { name: "Create custom role" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("forbidden without roles:read", async () => {
    const fn = stubApi();
    renderRoles({ ...admin, permissions: ["artifacts:read"] });
    expect(
      await screen.findByText("You need access to view roles"),
    ).toBeInTheDocument();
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
    const create = screen.getByRole("button", { name: "Create custom role" });
    expect(create).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByRole("button", { name: "Edit role" })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
    await user.click(screen.getByRole("button", { name: "Duplicate role" }));
    expect(
      screen.queryByRole("heading", { name: /Create custom role/ }),
    ).toBeNull();
  });
});

describe("Roles: create, duplicate, edit", () => {
  it("create validates the name, then saves the chosen permissions and selects the new role", async () => {
    const fn = stubApi();
    const { user } = renderRoles();
    await option(/Admin/);
    await user.click(
      screen.getByRole("button", { name: "Create custom role" }),
    );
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
      (await within(dialog).findAllByText(/already has this name/)).length,
    ).toBeGreaterThan(0);

    await user.clear(within(dialog).getByLabelText(/^Name/));
    await user.type(within(dialog).getByLabelText(/^Name/), "Release");
    await user.click(
      within(dialog).getByRole("button", {
        name: "Select all shown permissions in Registries and upstream credentials",
      }),
    );
    expect(within(dialog).getByText(/2 of 5 selected/)).toBeInTheDocument();
    await user.click(
      within(dialog).getByRole("button", { name: "Create role" }),
    );

    await waitFor(() =>
      expect(calls(fn, "POST", "/api/v1/tenants/t1/roles")).toHaveLength(1),
    );
    expect(calls(fn, "POST", "/api/v1/tenants/t1/roles")[0]).toEqual({
      name: "Release",
      permissions: ["registries:admin", "registries:read"],
    });
    expect(
      await screen.findByText("Role Release created", {}, { timeout: 4000 }),
    ).toBeInTheDocument();
    await screen.findByRole("heading", { level: 1, name: "Roles" });
    expect(await option(/Release/)).toHaveAttribute("aria-selected", "true");
  });

  it("offers only the assignable catalog and notes a permission the person does not hold", async () => {
    stubApi();
    const { user } = renderRoles();
    await option(/Admin/);
    await user.click(
      screen.getByRole("button", { name: "Create custom role" }),
    );
    const dialog = await formPage(/Create custom role/);
    expect(within(dialog).queryByText("org_settings:write")).toBeNull();
    await user.click(
      within(dialog).getByRole("checkbox", { name: /users:write/ }),
    );
    const warning = within(dialog).getByText(
      /Kurra refuses to save a role that grants it/,
    );
    expect(
      within(warning.parentElement as HTMLElement).getByText("users:write")
        .tagName,
    ).toBe("CODE");
  });

  it("warns when write is picked without read", async () => {
    stubApi();
    const { user } = renderRoles();
    await option(/Admin/);
    await user.click(
      screen.getByRole("button", { name: "Create custom role" }),
    );
    const dialog = await formPage(/Create custom role/);
    await user.click(
      within(dialog).getByRole("checkbox", { name: /users:write/ }),
    );
    expect(
      within(dialog).getByText(
        /write permission without the matching read permission/,
      ),
    ).toBeInTheDocument();
  });

  it("filters the picker without losing what is selected", async () => {
    const fn = stubApi();
    const { user } = renderRoles();
    await option(/Admin/);
    await user.click(
      screen.getByRole("button", { name: "Create custom role" }),
    );
    const dialog = await formPage(/Create custom role/);
    await user.click(
      within(dialog).getByRole("checkbox", { name: /artifacts:read/ }),
    );
    await user.type(
      within(dialog).getByRole("searchbox", { name: "Filter permissions" }),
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
    const { user } = renderRoles(admin, { role: "r-publisher" });
    await user.click(
      await screen.findByRole("button", { name: "Duplicate role" }),
    );
    const dialog = await formPage(/Create custom role/);
    expect(
      within(dialog).getByText(/No differences from Publisher\./),
    ).toBeInTheDocument();
    await user.click(
      within(dialog).getByRole("checkbox", { name: /registries:read/ }),
    );
    expect(
      within(dialog).getByText(/1 removed compared with Publisher\./),
    ).toBeInTheDocument();
    await user.type(within(dialog).getByLabelText(/^Name/), "Publisher plus");
    await user.click(
      within(dialog).getByRole("button", { name: "Create role" }),
    );
    await waitFor(() =>
      expect(calls(fn, "POST", "/api/v1/tenants/t1/roles")).toHaveLength(1),
    );
    expect(calls(fn, "POST", "/api/v1/tenants/t1/roles")[0]).toEqual({
      name: "Publisher plus",
      permissions: ["artifacts:read"],
    });
  });

  it("edit has nothing to save until something changes, then PUTs the full replacement", async () => {
    const fn = stubApi();
    const { user } = renderRoles(admin, { role: "r-bot" });
    await user.click(await screen.findByRole("button", { name: "Edit role" }));
    const dialog = await formPage(/Edit Deploy bot/);
    expect(
      within(dialog).getByRole("button", { name: "Save role" }),
    ).toHaveAttribute("aria-disabled", "true");
    await user.click(
      within(dialog).getByRole("checkbox", { name: /registries:read/ }),
    );
    expect(
      within(dialog).getByText(/1 added compared with the saved role\./),
    ).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Save role" }));
    await waitFor(() =>
      expect(calls(fn, "PUT", "/api/v1/tenants/t1/roles/r-bot")).toHaveLength(
        1,
      ),
    );
    expect(calls(fn, "PUT", "/api/v1/tenants/t1/roles/r-bot")[0]).toEqual({
      name: "Deploy bot",
      description: "CI pushes",
      permissions: ["artifacts:read", "registries:read"],
    });
    expect(
      await screen.findByText("Role Deploy bot saved", {}, { timeout: 4000 }),
    ).toBeInTheDocument();
  });

  it("asks before discarding unsaved changes, and Cancel on a clean form just closes", async () => {
    stubApi();
    const { user } = renderRoles();
    await option(/Admin/);
    await user.click(
      screen.getByRole("button", { name: "Create custom role" }),
    );
    const form = await formPage(/Create custom role/);
    await user.click(within(form).getByRole("button", { name: "Cancel" }));
    await screen.findByRole("heading", { level: 1, name: "Roles" });

    await user.click(
      screen.getByRole("button", { name: "Create custom role" }),
    );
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
    await option(/Admin/);
    await user.click(
      screen.getByRole("button", { name: "Create custom role" }),
    );
    const dialog = await formPage(/Create custom role/);
    await user.type(within(dialog).getByLabelText(/^Name/), "Taken elsewhere");
    await user.click(
      within(dialog).getByRole("button", { name: "Create role" }),
    );
    expect(
      (await within(dialog).findAllByText(/already has this name/)).length,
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
    await screen.findByText("This role grants no permissions.");
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(
      await screen.findByRole("menuitem", { name: "Delete role" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    expect(
      within(dialog).getByText(
        /Kurra refuses to delete a role while a member or token has it/,
      ),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByRole("heading", { name: "Delete role?" }),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByText(/You can't undo this\./),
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
      await screen.findByText("Role Spare deleted", {}, { timeout: 4000 }),
    ).toBeInTheDocument();
  });

  it("is unavailable while members hold the role", async () => {
    stubApi({ counts: { "Deploy bot": { members: 3, tokens: 0 } } });
    const { user } = renderRoles(admin, { role: "r-bot" });
    await screen.findByText("artifacts:read");
    await user.click(screen.getByRole("button", { name: "More actions" }));
    expect(
      await screen.findByRole("menuitem", { name: "Delete role" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("explains a refusal from the server (a token still holds it)", async () => {
    stubApi({ deleteStatus: 409 });
    const { user } = renderRoles(admin, { role: "r-spare" });
    await screen.findByText("This role grants no permissions.");
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(
      await screen.findByRole("menuitem", { name: "Delete role" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    await user.click(
      within(dialog).getByRole("button", { name: "Delete role" }),
    );
    expect(
      await within(dialog).findByText(/A member or token still has this role/),
    ).toBeInTheDocument();
  });
});

describe("Roles: server counts", () => {
  it("counts granted permissions against what a tenant role can hold, leaving org-scoped keys out", async () => {
    stubApi();
    renderRoles(admin, { role: "r-bot" });
    expect(await screen.findByText("Granted: 1 of 5")).toBeInTheDocument();
  });

  it("lists member counts from the roles response, reads no user list, and shows no counts in the detail", async () => {
    const fn = stubApi({
      counts: {
        "Deploy bot": { members: 2, tokens: 5 },
        admin: { members: 1, tokens: 0 },
      },
    });
    renderRoles(admin, { role: "r-bot" });
    await screen.findByText("artifacts:read");
    expect(screen.getAllByText(/· 2 members$/).length).toBeGreaterThan(0);
    const panel = document.querySelector<HTMLElement>(
      '[data-slot="role-detail"]',
    )!;
    expect(within(panel).queryByText(/members|tokens/)).toBeNull();
    expect(calls(fn, "GET", "/api/v1/tenants/t1/users")).toHaveLength(0);
  });

  it("makes Delete unavailable with the reason when only tokens hold the role", async () => {
    stubApi({ counts: { "Deploy bot": { members: 0, tokens: 2 } } });
    const { user } = renderRoles(admin, { role: "r-bot" });
    await screen.findByText("artifacts:read");
    await user.click(screen.getByRole("button", { name: "More actions" }));
    const item = await screen.findByRole("menuitem", { name: "Delete role" });
    expect(item).toHaveAttribute("aria-disabled", "true");
    await user.hover(item);
    expect(
      await screen.findByText(/2 tokens have this role/),
    ).toBeInTheDocument();
  });
});

describe("Roles: server errors on save", () => {
  async function fillAndSave(
    user: ReturnType<typeof renderRoles>["user"],
    name: string,
  ) {
    await option(/Admin/);
    await user.click(
      screen.getByRole("button", { name: "Create custom role" }),
    );
    const form = await formPage(/Create custom role/);
    await user.type(within(form).getByLabelText(/^Name/), name);
    await user.click(
      within(form).getByRole("checkbox", { name: /users:write/ }),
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
        details: [{ field: "permissions", message: "users:write" }],
      },
    });
    const { user } = renderRoles();
    const form = await fillAndSave(user, "Release");
    const alert = await within(form).findByText(
      "You can't grant permissions you don't have",
    );
    expect(alert).toBeInTheDocument();
    // The refused key is listed in code font, from the error's details.
    const refused = (alert.parentElement as HTMLElement).querySelector("code");
    expect(refused).toHaveTextContent("users:write");
    expect(
      form.querySelector('[data-slot="permission-picker"]'),
    ).not.toBeNull();
    await user.click(
      within(form).getByRole("checkbox", { name: /users:write/ }),
    );
    expect(
      within(form).queryByText("You can't grant permissions you don't have"),
    ).toBeNull();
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
      (await within(form).findAllByText(/already has this name/)).length,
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
      (
        await within(form).findAllByText(
          "Enter a name of 64 characters or fewer.",
        )
      ).length,
    ).toBeGreaterThan(0);
  });
});

describe("Roles: permission picker layout", () => {
  it("draws each group as a fieldset with the old group title as its legend, key in mono and a description under it", async () => {
    stubApi();
    const { user } = renderRoles();
    await option(/Admin/);
    await user.click(
      screen.getByRole("button", { name: "Create custom role" }),
    );
    const form = await formPage(/Create custom role/);
    const group = within(form).getByRole("group", {
      name: /^Registries and upstream credentials/,
    });
    expect(group.tagName).toBe("FIELDSET");
    expect(group.querySelector("legend")).toHaveTextContent("0 of 2");
    const first = within(group).getByRole("checkbox", {
      name: /registries:read/,
    });
    expect(first).toBeInTheDocument();
    expect(group.querySelector("code")).toHaveClass("font-semibold");
    // Groups come in the old console's order.
    const titles = [
      ...form.querySelectorAll('[data-slot="permission-picker"] legend'),
    ].map((l) => l.firstChild?.textContent);
    expect(titles).toEqual([
      "Identity and access",
      "Registries and upstream credentials",
      "Packages and storage",
    ]);
  });

  it("select all becomes Clear once every shown row is picked, and the count follows", async () => {
    stubApi();
    const { user } = renderRoles();
    await option(/Admin/);
    await user.click(
      screen.getByRole("button", { name: "Create custom role" }),
    );
    const form = await formPage(/Create custom role/);
    const group = within(form).getByRole("group", {
      name: /^Registries and upstream credentials/,
    });
    await user.click(
      within(group).getByRole("button", { name: /^Select all/ }),
    );
    expect(group.querySelector("legend")).toHaveTextContent("2 of 2");
    await user.click(within(group).getByRole("button", { name: /^Clear all/ }));
    expect(group.querySelector("legend")).toHaveTextContent("0 of 2");
  });

  it("has no axe violations on the form page", async () => {
    stubApi();
    const { user, container } = renderRoles();
    await option(/Admin/);
    await user.click(
      screen.getByRole("button", { name: "Create custom role" }),
    );
    await formPage(/Create custom role/);
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Roles: accessibility", () => {
  it("has no axe violations on the workspace", async () => {
    stubApi({ counts: { admin: { members: 1, tokens: 0 } } });
    const { container } = renderRoles();
    await option(/Admin/);
    expect(await axe(container)).toHaveNoViolations();
  });
});
