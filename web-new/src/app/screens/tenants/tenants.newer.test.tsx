// Organization > Tenants against a newer server (counts, meta.total, derived slug, grant_creator, restore, the 409 on the
// current tenant). The older server's behaviour is covered by tenants.test.tsx, which uses the default stub.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { axe, renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import { Tenants } from "./tenants";
import type { TenantsSearch } from "./tenants-state";
import {
  callsOf,
  failure,
  newWorld,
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

function Harness({ me, start }: { me: Me; start: TenantsSearch }) {
  const [search, setSearch] = useState<TenantsSearch>(start);
  return (
    <AuthProvider me={me}>
      <Tenants
        search={search}
        onSearchChange={(patch) => setSearch((prev) => ({ ...prev, ...patch }))}
      />
    </AuthProvider>
  );
}

function renderPage(me: Me = owner, start: TenantsSearch = {}) {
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
type User = ReturnType<typeof renderPage>["user"];

const pickItem = async (user: User, name: string, item: string) => {
  const t = await table();
  await waitFor(() =>
    expect(within(t).getAllByRole("row").length).toBeGreaterThan(1),
  );
  await user.click(
    within(rowOf(t, name)).getByRole("button", { name: `Actions for ${name}` }),
  );
  await user.click(await screen.findByRole("menuitem", { name: item }));
};

const removedTenant = () =>
  tenant("t9", "legacy", { created_at: "2026-01-01T10:00:00Z" });

describe("Tenants on a newer server", () => {
  it("shows the server's member and registry counts without the people list", async () => {
    const world = newWorld({
      newer: true,
      registries: { t1: 4, t2: 1 },
      // The people list failing must not matter: the counts come with the tenants.
      fail: (c) =>
        c.path.endsWith("/members") && c.method === "GET"
          ? failure(500, "internal_error", "boom")
          : undefined,
    });
    stubTenantsApi(world);
    renderPage();
    const t = await table();
    await waitFor(() =>
      expect(
        within(rowOf(t, "data-eng")).getAllByRole("cell")[1],
      ).toHaveTextContent("2"),
    );
    // Cells after the name: slug, members, registries, created.
    expect(
      within(rowOf(t, "platform-team")).getAllByRole("cell")[2],
    ).toHaveTextContent("4");
    expect(
      within(rowOf(t, "security")).getAllByRole("cell")[2],
    ).toHaveTextContent("0");
    expect(
      within(t).getByRole("columnheader", { name: "Registries" }),
    ).toBeInTheDocument();
    expect(screen.queryByText(/member counts/i)).toBeNull();
  });

  it("adds by name only, leaving the slug to the server", async () => {
    const world = newWorld({ newer: true });
    stubTenantsApi(world);
    const { user } = renderPage(owner, { new: "add" });
    const dialog = await screen.findByRole("dialog", { name: "Add tenant" });
    // The first list response tells the page which server it is talking to: the extra field appears once it has.
    await within(dialog).findByRole("combobox", { name: /Add me as/ });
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
  });

  it("adds the person with a role they chose, in the same request", async () => {
    const world = newWorld({ newer: true });
    stubTenantsApi(world);
    const { user } = renderPage(owner, { new: "add" });
    const dialog = await screen.findByRole("dialog", { name: "Add tenant" });
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Name/ }),
      "QA Staging",
    );
    await user.click(
      await within(dialog).findByRole("combobox", { name: /Add me as/ }),
    );
    await user.click(await screen.findByRole("option", { name: "Reader" }));
    await user.click(
      within(dialog).getByRole("button", { name: "Add tenant" }),
    );
    await waitFor(() =>
      expect(callsOf(world, "POST", /\/o1\/tenants$/)).toHaveLength(1),
    );
    expect(callsOf(world, "POST", /\/o1\/tenants$/)[0]?.body).toEqual({
      name: "QA Staging",
      grant_creator: "reader",
    });
  });

  it("offers only the roles whose permissions the person holds", async () => {
    const world = newWorld({
      newer: true,
      roles: [
        { name: "admin", permissions: ["tokens:write", "users:write"] },
        { name: "reader", permissions: ["tokens:self"] },
        { name: "auditor", permissions: ["tokens:read"] },
      ],
    });
    stubTenantsApi(world);
    const me: Me = {
      ...owner,
      role: "custom",
      permissions: [...owner.permissions, "roles:read", "tokens:self"],
    };
    const { user } = renderPage(me, { new: "add" });
    const dialog = await screen.findByRole("dialog", { name: "Add tenant" });
    await user.click(
      await within(dialog).findByRole("combobox", { name: /Add me as/ }),
    );
    expect(
      await screen.findByRole("option", { name: "Reader" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: "Admin" })).toBeNull();
    expect(screen.queryByRole("option", { name: "Auditor" })).toBeNull();
  });

  it("does not offer the field on an older server", async () => {
    const world = newWorld();
    stubTenantsApi(world);
    renderPage(owner, { new: "add" });
    const dialog = await screen.findByRole("dialog", { name: "Add tenant" });
    // The dialog is modal, so the page behind it is hidden: wait on the list request and let its answer land.
    await waitFor(() =>
      expect(callsOf(world, "GET", /\/o1\/tenants$/).length).toBeGreaterThan(0),
    );
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(
      within(dialog).queryByRole("combobox", { name: /Add me as/ }),
    ).toBeNull();
  });

  it("turns the server's slug conflict into a sentence in the dialog", async () => {
    const world = newWorld({
      newer: true,
      fail: (c) =>
        c.method === "POST" && c.path.endsWith("/o1/tenants")
          ? failure(409, "conflict", "slug is already in use", "slug")
          : undefined,
    });
    stubTenantsApi(world);
    const { user } = renderPage(owner, { new: "add" });
    const dialog = await screen.findByRole("dialog", { name: "Add tenant" });
    await within(dialog).findByRole("combobox", { name: /Add me as/ });
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Name/ }),
      "X",
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add tenant" }),
    );
    expect(
      await within(dialog).findByText(/Another tenant already uses that slug/),
    ).toBeInTheDocument();
  });

  it("maps the server's 409 for the current tenant to the page's own words", async () => {
    // The page's own guard keeps the action unavailable; a stale view can still reach the server.
    const world = newWorld({ newer: true, currentId: "t2" });
    stubTenantsApi(world);
    const { user } = renderPage();
    await pickItem(user, "data-eng", "Delete tenant");
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent("It can be restored later");
    await user.type(within(dialog).getByRole("textbox"), "data-eng");
    await user.click(
      within(dialog).getByRole("button", { name: "Delete tenant" }),
    );
    expect(
      await within(dialog).findByText(/You're working in this tenant\./),
    ).toBeInTheDocument();
  });

  it("lists removed tenants on request, ghosted and tagged, and restores one", async () => {
    const world = newWorld({ newer: true, removed: [removedTenant()] });
    stubTenantsApi(world);
    const { user } = renderPage(owner, { removed: "show" });
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(5));
    expect(rowOf(t, "legacy")).toHaveTextContent("Removed");
    expect(
      callsOf(world, "GET", /\/o1\/tenants$/).some((c) =>
        c.query.includes("include_deleted=true"),
      ),
    ).toBe(true);
    expect(screen.getByText("Showing removed tenants")).toBeInTheDocument();

    await pickItem(user, "legacy", "Restore tenant");
    const dialog = await screen.findByRole("dialog", {
      name: "Restore legacy",
    });
    expect(dialog).toHaveTextContent("nobody has access");
    await user.click(
      within(dialog).getByRole("button", { name: "Restore tenant" }),
    );
    await waitFor(() =>
      expect(callsOf(world, "POST", /\/t9\/restore$/)).toHaveLength(1),
    );
    expect(callsOf(world, "POST", /\/t9\/restore$/)[0]?.body).toBeUndefined();
    expect(await screen.findByText("legacy restored")).toBeInTheDocument();
  });

  it("says why a restore failed when the slug has been reused", async () => {
    const world = newWorld({
      newer: true,
      removed: [removedTenant()],
      slugTaken: true,
    });
    stubTenantsApi(world);
    const { user } = renderPage(owner, { removed: "show" });
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(5));
    await pickItem(user, "legacy", "Restore tenant");
    const dialog = await screen.findByRole("dialog", {
      name: "Restore legacy",
    });
    await user.click(
      within(dialog).getByRole("button", { name: "Restore tenant" }),
    );
    expect(
      await within(dialog).findByText(
        /Another tenant now uses this tenant's slug/,
      ),
    ).toBeInTheDocument();
  });

  it("does not offer removed tenants on an older server", async () => {
    stubTenantsApi(newWorld());
    renderPage(owner, { removed: "show" });
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    expect(screen.queryByText("Showing removed tenants")).toBeNull();
    expect(screen.queryByRole("button", { name: /^Removed/ })).toBeNull();
  });

  it("does not count removed tenants toward the limit", async () => {
    const world = newWorld({
      newer: true,
      organizationMax: 3,
      removed: [removedTenant()],
    });
    stubTenantsApi(world);
    renderPage(owner, { removed: "show" });
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(5));
    expect(await screen.findByText("3 of 3 tenants")).toBeInTheDocument();
  });

  it("has no axe violations with removed tenants shown", async () => {
    stubTenantsApi(newWorld({ newer: true, removed: [removedTenant()] }));
    const { container } = renderPage(owner, { removed: "show" });
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(5));
    expect(await axe(container)).toHaveNoViolations();
  });
});
