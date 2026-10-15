import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { axe, renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import { Tenants } from "./tenants";
import type { TenantsSearch } from "./tenants-state";
import {
  callsOf,
  failure,
  newWorld,
  person,
  stubTenantsApi,
  tenant,
} from "./tenants-stub";

const owner: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["org_tenants:read", "org_tenants:write", "entitlements:read"],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};
const viewer: Me = { ...owner, permissions: ["org_tenants:read"] };
const nobody: Me = { ...owner, permissions: ["registries:read"] };

interface Spies {
  search?: (s: TenantsSearch) => void;
  navigate?: (path: string) => void;
}

function Harness({
  me,
  start,
  spies,
}: {
  me: Me;
  start: TenantsSearch;
  spies: Spies;
}) {
  const [search, setSearch] = useState<TenantsSearch>(start);
  return (
    <AuthProvider me={me}>
      <Tenants
        search={search}
        navigate={(path) => spies.navigate?.(path)}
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
  me: Me = owner,
  start: TenantsSearch = {},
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
  toast.clear();
});

const table = () => screen.findByRole("table", { name: "Tenants" });
const rowOf = (t: HTMLElement, name: string) =>
  within(t)
    .getByText(name, { selector: "a" })
    .closest("[role=row]") as HTMLElement;
const rowNames = async () => {
  const t = await table();
  return within(t)
    .getAllByRole("row")
    .slice(1)
    .map(
      (r) =>
        within(r).getByRole("rowheader").querySelector("a")?.textContent ?? "",
    );
};
type User = ReturnType<typeof renderPage>["user"];

const openMenu = async (user: User, name: string) => {
  const t = await table();
  await waitFor(() =>
    expect(within(t).getAllByRole("row").length).toBeGreaterThan(1),
  );
  await user.click(
    within(rowOf(t, name)).getByRole("button", { name: `Actions for ${name}` }),
  );
};
const pickItem = async (user: User, name: string, item: string) => {
  await openMenu(user, name);
  await user.click(await screen.findByRole("menuitem", { name: item }));
};

describe("Tenants: list", () => {
  it("lists every tenant by name with its slug, member count and creation, and marks the current one", async () => {
    stubTenantsApi(newWorld());
    renderPage();
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    expect(await rowNames()).toEqual(["data-eng", "platform-team", "security"]);
    const platform = rowOf(t, "platform-team");
    expect(platform).toHaveTextContent("Current");
    expect(platform).toHaveTextContent("platform-team-0a1b2c3d");
    // Cells after the name: slug, members, registries, created.
    const membersOf = (name: string) =>
      within(rowOf(t, name)).getAllByRole("cell")[1]?.textContent;
    await waitFor(() => expect(membersOf("platform-team")).toBe("1"));
    expect(membersOf("data-eng")).toBe("2");
    expect(membersOf("security")).toBe("1");
    expect(rowOf(t, "data-eng")).not.toHaveTextContent("Current");
    expect(platform.querySelector('[data-slot="timestamp"]')).not.toBeNull();
    expect(document.title).toBe("Tenants | kurra");
  });

  it("reads every page of a long list, 200 at a time", async () => {
    const world = newWorld({ pageSize: 2 });
    stubTenantsApi(world);
    renderPage();
    await waitFor(async () => expect(await rowNames()).toHaveLength(3));
    const reads = callsOf(world, "GET", /\/organizations\/o1\/tenants$/);
    expect(reads.map((c) => c.query)).toEqual([
      "?limit=200",
      "?limit=200&cursor=2",
    ]);
  });

  it("has one bounded, self-scrolling ledger", async () => {
    stubTenantsApi(newWorld());
    renderPage();
    await table();
    expect(
      document.querySelectorAll('[data-slot="table"][data-scroll=self]'),
    ).toHaveLength(1);
  });

  it("sorts by the members column from its header", async () => {
    stubTenantsApi(newWorld());
    const spy = vi.fn();
    const { user } = renderPage(owner, {}, { search: spy });
    const t = await table();
    await waitFor(() =>
      expect(
        within(rowOf(t, "data-eng")).getAllByRole("cell")[1],
      ).toHaveTextContent("2"),
    );
    await user.click(within(t).getByRole("button", { name: /^Members/ }));
    await waitFor(() =>
      expect(spy).toHaveBeenLastCalledWith(
        expect.objectContaining({ sort: "members", dir: "asc" }),
      ),
    );
    // One account each in platform-team and security, so they keep name order; data-eng has two.
    await waitFor(async () =>
      expect(await rowNames()).toEqual([
        "platform-team",
        "security",
        "data-eng",
      ]),
    );
  });

  it("has no axe violations", async () => {
    stubTenantsApi(newWorld());
    const { container } = renderPage();
    await table();
    await waitFor(() =>
      expect(screen.getByText("security")).toBeInTheDocument(),
    );
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Tenants: sorting", () => {
  it("can be sorted by every column", async () => {
    stubTenantsApi(newWorld());
    renderPage();
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    expectEveryColumnSortable(t);
  });

  it("sorts by how many registries a tenant has, then reverses", async () => {
    stubTenantsApi(newWorld({ registries: { t1: 2, t2: 7, t3: 4 } }));
    const { user } = renderPage();
    await waitFor(async () => expect(await rowNames()).toHaveLength(3));
    const header = within(await table()).getByRole("button", {
      name: "Registries",
    });
    await user.click(header);
    await waitFor(async () =>
      expect(await rowNames()).toEqual([
        "platform-team",
        "security",
        "data-eng",
      ]),
    );
    await user.click(header);
    await waitFor(async () =>
      expect(await rowNames()).toEqual([
        "data-eng",
        "security",
        "platform-team",
      ]),
    );
  });
});

describe("Tenants: search", () => {
  it("searches name and slug; the URL follows and clears", async () => {
    stubTenantsApi(newWorld());
    const spy = vi.fn();
    const { user } = renderPage(owner, {}, { search: spy });
    await table();
    await waitFor(async () => expect(await rowNames()).toHaveLength(3));
    const box = screen.getByRole("searchbox", { name: "Search tenants" });
    await user.type(box, "sec");
    await waitFor(() =>
      expect(spy).toHaveBeenLastCalledWith(
        expect.objectContaining({ q: "sec" }),
      ),
    );
    await waitFor(async () => expect(await rowNames()).toEqual(["security"]));
    await user.clear(box);
    await waitFor(async () => expect(await rowNames()).toHaveLength(3));
  });

  it("shows the no-match state with a way back", async () => {
    stubTenantsApi(newWorld());
    const { user } = renderPage(owner, { q: "zzz" });
    expect(await screen.findByText("No matching tenants")).toBeInTheDocument();
    await user.click(screen.getAllByRole("button", { name: /clear/i })[0]!);
    await waitFor(async () => expect(await rowNames()).toHaveLength(3));
  });

  it("opens from the URL with the search shown", async () => {
    stubTenantsApi(newWorld());
    renderPage(owner, { q: "data" });
    await waitFor(async () => expect(await rowNames()).toEqual(["data-eng"]));
  });
});

describe("Tenants: limit", () => {
  it("shows N of M tenants and keeps Add available below it", async () => {
    stubTenantsApi(newWorld({ organizationMax: 5 }));
    renderPage();
    expect(await screen.findByText("3 of 5 tenants")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Add tenant" }),
    ).not.toHaveAttribute("aria-disabled", "true");
  });

  it("makes Add unavailable with the reason at the limit", async () => {
    stubTenantsApi(newWorld({ organizationMax: 3 }));
    renderPage();
    expect(await screen.findByText("3 of 3 tenants")).toBeInTheDocument();
    const add = screen.getByRole("button", { name: "Add tenant" });
    expect(add).toHaveAttribute("aria-disabled", "true");
    expect(add).toHaveAccessibleDescription(
      /Your organization can have 3 tenants, and that limit is reached/,
    );
  });

  it("takes the licensed limit over the organization's own", async () => {
    stubTenantsApi(newWorld({ organizationMax: 3, licensedMax: 10 }));
    renderPage();
    expect(await screen.findByText("3 of 10 tenants")).toBeInTheDocument();
  });

  it("shows no limit when there is none", async () => {
    stubTenantsApi(newWorld());
    renderPage();
    await table();
    await waitFor(async () => expect(await rowNames()).toHaveLength(3));
    expect(screen.queryByText(/ of \d+ tenants/)).toBeNull();
  });
});

describe("Tenants: add", () => {
  it("adds by name, leaves the slug to the server, opens the new tenant and says it has no account yet", async () => {
    const world = newWorld();
    stubTenantsApi(world);
    const { user } = renderPage(owner, { new: "add" });
    const dialog = await screen.findByRole("dialog", { name: "Add tenant" });
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Name/ }),
      "QA Staging",
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add tenant" }),
    );
    await waitFor(() =>
      expect(callsOf(world, "POST", /\/o1\/tenants$/)).toHaveLength(1),
    );
    expect(callsOf(world, "POST", /\/o1\/tenants$/)[0]?.body).toEqual({
      name: "QA Staging",
    });
    const drawer = await screen.findByRole("dialog", { name: /QA Staging/ });
    expect(
      within(drawer).getByText(/don't have an account in this tenant yet/),
    ).toBeInTheDocument();
    expect(
      within(drawer).getByRole("button", { name: /^Switch to this tenant/ }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(
      await screen.findByText("Tenant QA Staging added"),
    ).toBeInTheDocument();
  });

  it("sends the slug when one is typed", async () => {
    const world = newWorld();
    stubTenantsApi(world);
    const { user } = renderPage(owner, { new: "add" });
    const dialog = await screen.findByRole("dialog", { name: "Add tenant" });
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Name/ }),
      "QA Staging",
    );
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Slug/ }),
      "qa-staging",
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add tenant" }),
    );
    await waitFor(() =>
      expect(callsOf(world, "POST", /\/o1\/tenants$/)).toHaveLength(1),
    );
    expect(callsOf(world, "POST", /\/o1\/tenants$/)[0]?.body).toEqual({
      name: "QA Staging",
      slug: "qa-staging",
    });
  });

  it("refuses a slug the server would refuse before sending", async () => {
    const world = newWorld();
    stubTenantsApi(world);
    const { user } = renderPage(owner, { new: "add" });
    const dialog = await screen.findByRole("dialog", { name: "Add tenant" });
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Name/ }),
      "QA",
    );
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Slug/ }),
      "QA Staging",
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add tenant" }),
    );
    expect(
      (await within(dialog).findAllByText(/Use lowercase letters, digits/))
        .length,
    ).toBeGreaterThan(0);
    expect(callsOf(world, "POST", /\/o1\/tenants$/)).toHaveLength(0);
  });

  it("requires a name and bounds its length before sending", async () => {
    const world = newWorld();
    stubTenantsApi(world);
    const { user } = renderPage(owner, { new: "add" });
    const dialog = await screen.findByRole("dialog", { name: "Add tenant" });
    await user.click(
      within(dialog).getByRole("button", { name: "Add tenant" }),
    );
    expect(
      await within(dialog).findAllByText("Enter a name."),
    ).not.toHaveLength(0);
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Name/ }),
      "x".repeat(81),
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add tenant" }),
    );
    expect(
      (await within(dialog).findAllByText("Use 80 characters or fewer."))
        .length,
    ).toBeGreaterThan(0);
    expect(callsOf(world, "POST", /\/o1\/tenants$/)).toHaveLength(0);
  });

  it("shows the server's tenant limit refusal in the dialog", async () => {
    const world = newWorld({
      fail: (c) =>
        c.method === "POST" && c.path.endsWith("/o1/tenants")
          ? failure(
              403,
              "quota_exceeded",
              "organization has reached its tenant limit (3)",
            )
          : undefined,
    });
    stubTenantsApi(world);
    const { user } = renderPage(owner, { new: "add" });
    const dialog = await screen.findByRole("dialog", { name: "Add tenant" });
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Name/ }),
      "QA",
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add tenant" }),
    );
    expect(
      await within(dialog).findByText(
        /has reached its tenant limit\. Delete a tenant/,
      ),
    ).toBeInTheDocument();
  });

  it("shows any other failure in the dialog and keeps what was typed", async () => {
    const world = newWorld({
      fail: (c) =>
        c.method === "POST" && c.path.endsWith("/o1/tenants")
          ? failure(500, "internal_error", "internal error")
          : undefined,
    });
    stubTenantsApi(world);
    const { user } = renderPage(owner, { new: "add" });
    const dialog = await screen.findByRole("dialog", { name: "Add tenant" });
    const name = within(dialog).getByRole("textbox", { name: /^Name/ });
    await user.type(name, "QA");
    await user.click(
      within(dialog).getByRole("button", { name: "Add tenant" }),
    );
    expect(
      await within(dialog).findByText(/Couldn't add the tenant\./),
    ).toBeInTheDocument();
    expect(name).toHaveValue("QA");
  });

  it("needs org_tenants:write: Add is unavailable with the permission named", async () => {
    stubTenantsApi(newWorld());
    renderPage(viewer);
    const add = await screen.findByRole("button", { name: "Add tenant" });
    expect(add).toHaveAttribute("aria-disabled", "true");
    expect(add).toHaveAccessibleDescription(/org_tenants:write/);
  });
});

describe("Tenants: rename", () => {
  it("renames from the row menu and keeps the slug", async () => {
    const world = newWorld();
    stubTenantsApi(world);
    const { user } = renderPage();
    await pickItem(user, "data-eng", "Rename tenant");
    const dialog = await screen.findByRole("dialog", {
      name: "Rename data-eng",
    });
    const name = within(dialog).getByRole("textbox", { name: /^Name/ });
    expect(name).toHaveValue("data-eng");
    await user.clear(name);
    await user.type(name, "analytics");
    await user.click(within(dialog).getByRole("button", { name: "Save name" }));
    await waitFor(() =>
      expect(callsOf(world, "PUT", /\/tenants\/t2$/)[0]?.body).toEqual({
        name: "analytics",
      }),
    );
    await waitFor(async () =>
      expect(await rowNames()).toEqual([
        "analytics",
        "platform-team",
        "security",
      ]),
    );
    expect(await screen.findByText("Renamed to analytics")).toBeInTheDocument();
  });

  it("refuses an unchanged or empty name before sending", async () => {
    const world = newWorld();
    stubTenantsApi(world);
    const { user } = renderPage(owner, { rename: "t2" });
    const dialog = await screen.findByRole("dialog", {
      name: "Rename data-eng",
    });
    // Nothing changed: the save is unavailable.
    expect(
      within(dialog).getByRole("button", { name: "Save name" }),
    ).toHaveAttribute("aria-disabled", "true");
    // Only a space added: the name is the same once trimmed.
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Name/ }),
      " ",
    );
    await user.click(within(dialog).getByRole("button", { name: "Save name" }));
    expect(
      (await within(dialog).findAllByText("You haven't changed the name."))
        .length,
    ).toBeGreaterThan(0);
    expect(callsOf(world, "PUT", /tenants/)).toHaveLength(0);
  });

  it("says when the tenant is already gone", async () => {
    const world = newWorld({
      fail: (c) =>
        c.method === "PUT"
          ? failure(404, "not_found", "tenant not found")
          : undefined,
    });
    stubTenantsApi(world);
    const { user } = renderPage(owner, { rename: "t2" });
    const dialog = await screen.findByRole("dialog", {
      name: "Rename data-eng",
    });
    const name = within(dialog).getByRole("textbox", { name: /^Name/ });
    await user.clear(name);
    await user.type(name, "x");
    await user.click(within(dialog).getByRole("button", { name: "Save name" }));
    expect(
      await within(dialog).findByText(/That tenant no longer exists/),
    ).toBeInTheDocument();
  });

  it("is unavailable without org_tenants:write", async () => {
    stubTenantsApi(newWorld());
    const { user } = renderPage(viewer);
    await openMenu(user, "data-eng");
    expect(
      await screen.findByRole("menuitem", { name: "Rename tenant" }),
    ).toHaveAttribute("aria-disabled", "true");
  });
});

describe("Tenants: delete", () => {
  it("asks for the name, states what happens, and deletes", async () => {
    const world = newWorld();
    stubTenantsApi(world);
    const { user } = renderPage();
    await pickItem(user, "data-eng", "Delete tenant");
    const dialog = await screen.findByRole("alertdialog", {
      name: "Delete data-eng?",
    });
    expect(dialog).toHaveTextContent(/stop working at once/);
    expect(dialog).toHaveTextContent(/2 people lose their accounts in it/);
    expect(dialog).toHaveTextContent(/until it is restored/);
    expect(dialog).toHaveTextContent(/Recorded in the audit log/);
    expect(
      within(dialog).getByRole("button", { name: "Delete tenant" }),
    ).toHaveAttribute("aria-disabled", "true");
    await user.type(within(dialog).getByRole("textbox"), "data-eng");
    await user.click(
      within(dialog).getByRole("button", { name: "Delete tenant" }),
    );
    await waitFor(() =>
      expect(callsOf(world, "DELETE", /\/tenants\/t2$/)).toHaveLength(1),
    );
    await waitFor(async () =>
      expect(await rowNames()).toEqual(["platform-team", "security"]),
    );
    expect(await screen.findByText("data-eng deleted")).toBeInTheDocument();
  });

  it("never offers the delete of the tenant you are working in, and says why", async () => {
    const world = newWorld();
    stubTenantsApi(world);
    const { user } = renderPage();
    await openMenu(user, "platform-team");
    const item = await screen.findByRole("menuitem", { name: "Delete tenant" });
    expect(item).toHaveAttribute("aria-disabled", "true");
    expect(item).toHaveAccessibleDescription(/Switch to another tenant first/);
    await user.click(item);
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(callsOf(world, "DELETE", /tenants/)).toHaveLength(0);
  });

  it("shows a server failure in the dialog and keeps the tenant", async () => {
    const world = newWorld({
      fail: (c) =>
        c.method === "DELETE"
          ? failure(500, "internal_error", "boom")
          : undefined,
    });
    stubTenantsApi(world);
    const { user } = renderPage();
    await pickItem(user, "security", "Delete tenant");
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByRole("textbox"), "security");
    await user.click(
      within(dialog).getByRole("button", { name: "Delete tenant" }),
    );
    expect(
      await within(dialog).findByText(/Couldn't delete security\./),
    ).toBeInTheDocument();
    expect(world.tenants.map((t) => t.name)).toContain("security");
  });

  it("treats a 404 as already deleted", async () => {
    const world = newWorld({
      fail: (c) =>
        c.method === "DELETE"
          ? failure(404, "not_found", "tenant not found")
          : undefined,
    });
    stubTenantsApi(world);
    const { user } = renderPage();
    await pickItem(user, "security", "Delete tenant");
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByRole("textbox"), "security");
    await user.click(
      within(dialog).getByRole("button", { name: "Delete tenant" }),
    );
    expect(
      await within(dialog).findByText(/That tenant was already deleted\./),
    ).toBeInTheDocument();
  });

  it("is unavailable without org_tenants:write", async () => {
    stubTenantsApi(newWorld());
    const { user } = renderPage(viewer);
    await openMenu(user, "security");
    expect(
      await screen.findByRole("menuitem", { name: "Delete tenant" }),
    ).toHaveAttribute("aria-disabled", "true");
  });
});

describe("Tenants: switch", () => {
  it("switches the session and then leaves with a full navigation", async () => {
    const world = newWorld();
    stubTenantsApi(world);
    const navigate = vi.fn();
    const { user } = renderPage(owner, {}, { navigate });
    await pickItem(user, "data-eng", "Switch to this tenant");
    await waitFor(() =>
      expect(callsOf(world, "POST", /\/tenants\/t2\/sessions$/)).toHaveLength(
        1,
      ),
    );
    await waitFor(() =>
      expect(navigate).toHaveBeenCalledWith("/dashboard/organization/tenants"),
    );
  });

  it("is unavailable for the current tenant and for one without an account", async () => {
    stubTenantsApi(newWorld());
    const { user } = renderPage();
    await openMenu(user, "platform-team");
    const here = await screen.findByRole("menuitem", {
      name: "Switch to this tenant",
    });
    expect(here).toHaveAttribute("aria-disabled", "true");
    expect(here).toHaveAccessibleDescription(/already working in this tenant/);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
    await waitFor(() =>
      expect(
        screen.queryAllByRole("button", { name: /^Actions for/ }),
      ).not.toHaveLength(0),
    );
    await openMenu(user, "security");
    const none = await screen.findByRole("menuitem", {
      name: "Switch to this tenant",
    });
    expect(none).toHaveAttribute("aria-disabled", "true");
    expect(none).toHaveAccessibleDescription(
      /don't have an account in this tenant/,
    );
  });

  it("reports a failed switch and stays", async () => {
    const world = newWorld({
      fail: (c) =>
        c.path.endsWith("/sessions")
          ? failure(
              403,
              "forbidden",
              "you don't have an account in this tenant",
            )
          : undefined,
    });
    stubTenantsApi(world);
    const navigate = vi.fn();
    const { user } = renderPage(owner, {}, { navigate });
    await pickItem(user, "data-eng", "Switch to this tenant");
    expect(
      await screen.findByText(/Couldn't switch tenants\./),
    ).toBeInTheDocument();
    expect(navigate).not.toHaveBeenCalled();
  });
});

describe("Tenants: give access", () => {
  it("gives an organization member a role, reader by default", async () => {
    const world = newWorld();
    stubTenantsApi(world);
    const { user } = renderPage(owner, { grant: "t2" });
    const dialog = await screen.findByRole("dialog", {
      name: "Give access to data-eng",
    });
    await user.click(
      await within(dialog).findByRole("radio", { name: "cy@acme.test" }),
    );
    expect(
      within(dialog).queryByRole("radio", { name: "bob@acme.test" }),
    ).toBeNull();
    await user.click(
      within(dialog).getByRole("button", { name: "Give access" }),
    );
    await waitFor(() =>
      expect(
        callsOf(world, "POST", /\/tenants\/t2\/members$/)[0]?.body,
      ).toEqual({
        email: "cy@acme.test",
        role: "reader",
      }),
    );
    expect(
      await screen.findByText(/cy@acme.test now has the .* role in data-eng/),
    ).toBeInTheDocument();
  });

  it("requires a person before sending", async () => {
    const world = newWorld();
    stubTenantsApi(world);
    const { user } = renderPage(owner, { grant: "t2" });
    const dialog = await screen.findByRole("dialog", {
      name: "Give access to data-eng",
    });
    await within(dialog).findByRole("radio", { name: "cy@acme.test" });
    await user.click(
      within(dialog).getByRole("button", { name: "Give access" }),
    );
    expect(
      (await within(dialog).findAllByText("Choose a person.")).length,
    ).toBeGreaterThan(0);
    expect(callsOf(world, "POST", /members$/)).toHaveLength(0);
  });

  it("shows a refused role on its field", async () => {
    const world = newWorld({
      fail: (c) =>
        c.path.endsWith("/members") && c.method === "POST"
          ? failure(422, "validation_error", "bad role", "role")
          : undefined,
    });
    stubTenantsApi(world);
    const { user } = renderPage(owner, { grant: "t2" });
    const dialog = await screen.findByRole("dialog", {
      name: "Give access to data-eng",
    });
    await user.click(
      await within(dialog).findByRole("radio", { name: "cy@acme.test" }),
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Give access" }),
    );
    expect(
      (
        await within(dialog).findAllByText(
          "That role isn't available for this tenant.",
        )
      ).length,
    ).toBeGreaterThan(0);
  });

  it("is unavailable when everyone already has an account there", async () => {
    stubTenantsApi(
      newWorld({
        people: [
          person("ada@acme.test", [
            ["t1", "platform-team"],
            ["t2", "data-eng"],
            ["t3", "security"],
          ]),
        ],
      }),
    );
    const { user } = renderPage();
    await openMenu(user, "data-eng");
    const item = await screen.findByRole("menuitem", { name: "Give access" });
    expect(item).toHaveAttribute("aria-disabled", "true");
    expect(item).toHaveAccessibleDescription(
      /already has an account in this tenant/,
    );
  });
});

describe("Tenants: inspector", () => {
  it("shows the facts, with the slug and id copyable", async () => {
    stubTenantsApi(newWorld({ organizationMax: 5 }));
    renderPage(owner, { tenant: "t2" });
    const drawer = await screen.findByRole("dialog", { name: /data-eng/ });
    await waitFor(() => expect(drawer).toHaveTextContent("3 of 5 tenants"));
    expect(drawer).toHaveTextContent("data-eng-0a1b2c3d");
    expect(drawer).toHaveTextContent("t2");
    expect(drawer).toHaveTextContent("You're working in a different tenant.");
    expect(
      within(drawer).getByRole("button", { name: "Copy slug" }),
    ).toBeInTheDocument();
    expect(
      within(drawer).getByRole("button", { name: "Copy ID" }),
    ).toBeInTheDocument();
    expect(
      within(drawer).getByRole("button", { name: "Delete tenant" }),
    ).not.toHaveAttribute("aria-disabled", "true");
  });

  it("opens from a row and its actions open the dialogs over it", async () => {
    stubTenantsApi(newWorld());
    const spy = vi.fn();
    const { user } = renderPage(owner, {}, { search: spy });
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    await user.click(within(t).getByRole("link", { name: "data-eng" }));
    await waitFor(() =>
      expect(spy).toHaveBeenLastCalledWith(
        expect.objectContaining({ tenant: "t2" }),
      ),
    );
    const drawer = await screen.findByRole("dialog", { name: /data-eng/ });
    await user.click(
      within(drawer).getByRole("button", { name: "Rename tenant" }),
    );
    expect(
      await screen.findByRole("dialog", { name: "Rename data-eng" }),
    ).toBeInTheDocument();
  });

  it("disables Delete and Switch for the current tenant with the reasons", async () => {
    stubTenantsApi(newWorld());
    renderPage(owner, { tenant: "t1" });
    const drawer = await screen.findByRole("dialog", { name: /platform-team/ });
    expect(
      within(drawer).getByRole("button", { name: "Delete tenant" }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(
      within(drawer).getByRole("button", { name: "Switch to this tenant" }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(drawer).toHaveTextContent("You're working in this tenant.");
  });

  it("warns when the tenant in the link is not in the organization", async () => {
    stubTenantsApi(newWorld());
    renderPage(owner, { tenant: "gone" });
    expect(await screen.findByText("Tenant not found")).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});

describe("Tenants: states", () => {
  it("shows no-access and requests nothing without org_tenants:read", async () => {
    const world = newWorld();
    const fn = stubTenantsApi(world);
    renderPage(nobody);
    expect(
      await screen.findByRole("heading", { name: "You can't view tenants" }),
    ).toBeInTheDocument();
    expect(
      fn.mock.calls.filter(([u]) =>
        String(u).includes("/organizations/o1/tenants?"),
      ),
    ).toHaveLength(0);
    expect(screen.queryByRole("button", { name: "Add tenant" })).toBeNull();
  });

  it("shows no-access for a 403 from the list", async () => {
    stubTenantsApi(
      newWorld({
        fail: (c) =>
          c.path.endsWith("/o1/tenants") && c.method === "GET"
            ? failure(403, "forbidden", "forbidden")
            : undefined,
      }),
    );
    renderPage();
    expect(
      await screen.findByRole("heading", { name: "You can't view tenants" }),
    ).toBeInTheDocument();
  });

  it("shows an error with Try again that reloads", async () => {
    let broken = true;
    const world = newWorld({
      fail: (c) =>
        broken && c.path.endsWith("/o1/tenants") && c.method === "GET"
          ? failure(500, "internal_error", "boom")
          : undefined,
    });
    stubTenantsApi(world);
    const { user } = renderPage();
    // One retry with a back-off for a server error, then the error state.
    expect(
      await screen.findByText("Couldn't load tenants", undefined, {
        timeout: 5000,
      }),
    ).toBeInTheDocument();
    broken = false;
    await user.click(screen.getByRole("button", { name: /try again|retry/i }));
    await waitFor(async () => expect(await rowNames()).toHaveLength(3));
  }, 15_000);

  it("shows the first-run state with its own Add when there is no tenant", async () => {
    stubTenantsApi(newWorld({ tenants: [], people: [], mine: [] }));
    const { user } = renderPage();
    expect(await screen.findByText("No tenants yet")).toBeInTheDocument();
    const adds = screen.getAllByRole("button", { name: "Add tenant" });
    expect(adds.length).toBeGreaterThan(0);
    await user.click(adds[adds.length - 1]!);
    expect(
      await screen.findByRole("dialog", { name: "Add tenant" }),
    ).toBeInTheDocument();
  });

  it("keeps the toolbar's Refresh working", async () => {
    const world = newWorld();
    stubTenantsApi(world);
    const { user } = renderPage();
    await waitFor(async () => expect(await rowNames()).toHaveLength(3));
    const before = callsOf(world, "GET", /\/o1\/tenants$/).length;
    await user.click(screen.getByRole("button", { name: "Refresh" }));
    await waitFor(() =>
      expect(callsOf(world, "GET", /\/o1\/tenants$/).length).toBeGreaterThan(
        before,
      ),
    );
  });
});

describe("Tenants: after the world changes", () => {
  it("shows a tenant added elsewhere after Refresh", async () => {
    const world = newWorld();
    stubTenantsApi(world);
    const { user } = renderPage();
    await waitFor(async () => expect(await rowNames()).toHaveLength(3));
    world.tenants = [...world.tenants, tenant("t7", "sandbox")];
    await user.click(screen.getByRole("button", { name: "Refresh" }));
    await waitFor(async () => expect(await rowNames()).toContain("sandbox"));
  });
});
