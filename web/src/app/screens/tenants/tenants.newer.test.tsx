// Organization > Tenants: the server's counts, derived slug, grant_creator, removed tenants and restore, and the 409 on
// the current tenant. The rest of the page is covered by tenants.test.tsx.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { axe, renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import { Tenants } from "./tenants";
import type { TenantsSearch } from "./tenants-state";
import {
  callsOf,
  derived,
  failure,
  finishPurges,
  newWorld,
  stubTenantsApi,
  tenant,
} from "./tenants-stub";

const owner: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["org_tenants:read", "org_tenants:write", "entitlements:read"],
  tenant: { id: "t1", name: "platform-team", slug: "p" },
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

describe("Tenants: counts, creator grant and removed tenants", () => {
  it("shows the server's member and registry counts without the people list", async () => {
    const world = newWorld({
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
    const world = newWorld();
    stubTenantsApi(world);
    const { user } = renderPage(owner, { new: "add" });
    const dialog = await screen.findByRole("dialog", { name: "Add tenant" });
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
    const world = newWorld();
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
      roles: [
        { name: "admin", permissions: ["tokens:write", "users:write"] },
        { name: "reader", permissions: ["tokens:self"] },
        { name: "auditor", permissions: ["usage:read"] },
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

  it("falls back to a sentence when the slug conflict carries no detail", async () => {
    const world = newWorld({
      fail: (c) =>
        c.method === "POST" && c.path.endsWith("/o1/tenants")
          ? failure(409, "conflict", "conflict")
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
    const world = newWorld({ currentId: "t2" });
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
    const world = newWorld({ removed: [removedTenant()] });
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

  it("says why a restore failed when a purge of the tenant has started", async () => {
    // A stale view: the row was listed as plain Removed before the purge began.
    const world = newWorld({
      removed: [removedTenant()],
      fail: (c) =>
        c.method === "POST" && c.path.endsWith("/t9/restore")
          ? failure(409, "conflict", "tenant is being purged")
          : undefined,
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
      await within(dialog).findByText(/A purge of this tenant has started/),
    ).toBeInTheDocument();
  });

  it("shows a removed tenant with a Removed status chip in the list and the inspector", async () => {
    stubTenantsApi(newWorld({ removed: [removedTenant()] }));
    renderPage(owner, { removed: "show", tenant: "t9" });
    const t = await table();
    await waitFor(() =>
      expect(within(t).getAllByRole("row", { hidden: true })).toHaveLength(5),
    );
    const chip = rowOf(t, "legacy").querySelector(
      "[data-slot=tenant-status]",
    ) as HTMLElement;
    expect(chip).toHaveTextContent("Removed");
    expect(chip).toHaveAttribute("data-status", "removed");
    expect(within(rowOf(t, "platform-team")).queryByText("Removed")).toBeNull();
    const drawer = await screen.findByRole("dialog", { name: /legacy/ });
    expect(drawer.querySelector("[data-slot=tenant-status]")).toHaveTextContent(
      "Removed",
    );
    expect(
      within(drawer).getByRole("button", { name: "Restore tenant" }),
    ).toBeInTheDocument();
    expect(
      within(drawer).getByRole("button", { name: "Purge tenant" }),
    ).toBeInTheDocument();
  });

  it("shows a Purging chip and offers no restore once a purge has started", async () => {
    const world = newWorld({
      removed: [removedTenant()],
      purging: ["t9"],
    });
    stubTenantsApi(world);
    const first = renderPage(owner, { removed: "show" });
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(5));
    expect(
      rowOf(t, "legacy").querySelector("[data-slot=tenant-status]"),
    ).toHaveTextContent("Purging");
    await first.user.click(
      within(rowOf(t, "legacy")).getByRole("button", {
        name: "Actions for legacy",
      }),
    );
    expect(
      await screen.findByRole("menuitem", { name: "Purge tenant" }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("menuitem", { name: "Restore tenant" }),
    ).toBeNull();
    first.unmount();

    renderPage(owner, { removed: "show", tenant: "t9" });
    const drawer = await screen.findByRole("dialog", { name: /legacy/ });
    expect(drawer.querySelector("[data-slot=tenant-status]")).toHaveTextContent(
      "Purging",
    );
    expect(
      within(drawer).getByText(/being purged in the background/),
    ).toBeInTheDocument();
    expect(
      within(drawer).queryByRole("button", { name: "Restore tenant" }),
    ).toBeNull();
    expect(
      within(drawer).getByRole("button", { name: "Purge tenant" }),
    ).toBeInTheDocument();
  });

  it("purges a removed tenant after the name is typed, and drops it from the list", async () => {
    const world = newWorld({ removed: [removedTenant()] });
    stubTenantsApi(world);
    const { user } = renderPage(owner, { removed: "show", tenant: "t9" });
    const t = await table();
    const drawer = await screen.findByRole("dialog", { name: /legacy/ });
    await user.click(
      within(drawer).getByRole("button", { name: "Purge tenant" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent("It can never be restored");
    expect(dialog).toHaveTextContent("Its audit events are kept");
    expect(dialog).toHaveTextContent("Its slug becomes free");
    expect(dialog).toHaveTextContent("happens in the background");
    expect(dialog).toHaveTextContent("own bucket itself is not touched");
    expect(
      within(dialog).getByRole("button", { name: "Cancel" }),
    ).toBeInTheDocument();
    await user.type(within(dialog).getByRole("textbox"), "legacy");
    await user.click(
      within(dialog).getByRole("button", { name: "Purge tenant" }),
    );
    await waitFor(() =>
      expect(callsOf(world, "POST", /\/t9\/purge$/)).toHaveLength(1),
    );
    expect(
      await screen.findByText(/Purge of legacy started/),
    ).toBeInTheDocument();
    expect(screen.queryByRole("alertdialog")).toBeNull();
    // The tenant stays listed, now as purging, and can no longer be restored.
    await waitFor(() =>
      expect(
        rowOf(t, "legacy").querySelector("[data-slot=tenant-status]"),
      ).toHaveTextContent("Purging"),
    );
    expect(
      within(await screen.findByRole("dialog", { name: /legacy/ })).queryByRole(
        "button",
        { name: "Restore tenant" },
      ),
    ).toBeNull();
  });

  // The next two cases let the page run on auto-advancing fake time, so its polling and the overlays' timers land between
  // act scopes by design. React's act warning is off for them, the switch React documents for tests not driven through act.
  const actEnvironment = globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean };
  const silenceActWarnings = () => {
    const was = actEnvironment.IS_REACT_ACT_ENVIRONMENT;
    actEnvironment.IS_REACT_ACT_ENVIRONMENT = false;
    return () => {
      actEnvironment.IS_REACT_ACT_ENVIRONMENT = was;
    };
  };

  it("polls the removed list while a purge runs, then announces it and closes the inspector", async () => {
    const restoreActWarnings = silenceActWarnings();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const world = newWorld({
        removed: [removedTenant()],
        purging: ["t9"],
      });
      stubTenantsApi(world);
      renderPage(owner, { removed: "show", tenant: "t9" });
      const t = await table();
      await screen.findByRole("dialog", { name: /legacy/ });
      const reads = () =>
        callsOf(world, "GET", /\/o1\/tenants$/).filter((c) =>
          c.query.includes("include_deleted=true"),
        ).length;
      const before = reads();
      await act(() => vi.advanceTimersByTimeAsync(5100));
      await waitFor(() => expect(reads()).toBeGreaterThan(before));
      expect(
        within(t).getByText("legacy", { selector: "a" }),
      ).toBeInTheDocument();

      finishPurges(world);
      await act(() => vi.advanceTimersByTimeAsync(5100));
      expect(await screen.findByText("legacy purged")).toBeInTheDocument();
      await waitFor(() => expect(within(t).queryByText("legacy")).toBeNull());
      expect(screen.queryByRole("dialog", { name: /legacy/ })).toBeNull();

      // Nothing is purging now, so the polling stops.
      const settled = reads();
      await act(() => vi.advanceTimersByTimeAsync(15000));
      expect(reads()).toBe(settled);
    } finally {
      vi.useRealTimers();
      restoreActWarnings();
    }
  });

  it("does not poll when no listed tenant is purging", async () => {
    const restoreActWarnings = silenceActWarnings();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const world = newWorld({ removed: [removedTenant()] });
      stubTenantsApi(world);
      renderPage(owner, { removed: "show" });
      const t = await table();
      await waitFor(() =>
        expect(within(t).getAllByRole("row")).toHaveLength(5),
      );
      const settled = callsOf(world, "GET", /\/o1\/tenants$/).length;
      await act(() => vi.advanceTimersByTimeAsync(15000));
      expect(callsOf(world, "GET", /\/o1\/tenants$/)).toHaveLength(settled);
    } finally {
      vi.useRealTimers();
      restoreActWarnings();
    }
  });

  it("does not purge until the typed name matches", async () => {
    const world = newWorld({ removed: [removedTenant()] });
    stubTenantsApi(world);
    const { user } = renderPage(owner, { removed: "show", purge: "t9" });
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByRole("textbox"), "leg");
    expect(
      within(dialog).getByRole("button", { name: "Purge tenant" }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(callsOf(world, "POST", /\/purge$/)).toHaveLength(0);
  });

  it.each([
    [409, "conflict", /isn't deleted, so it can't be purged/],
    [501, "not_implemented", /can't delete a tenant's content/],
    [500, "internal_error", /Try again in a moment/],
  ])(
    "explains a %i answer to a purge in the dialog",
    async (status, code, text) => {
      const world = newWorld({
        removed: [removedTenant()],
        fail: (c) =>
          c.method === "POST" && c.path.endsWith("/purge")
            ? failure(status, code, "refused")
            : undefined,
      });
      stubTenantsApi(world);
      const { user } = renderPage(owner, { removed: "show", purge: "t9" });
      const dialog = await screen.findByRole("alertdialog");
      await user.type(within(dialog).getByRole("textbox"), "legacy");
      await user.click(
        within(dialog).getByRole("button", { name: "Purge tenant" }),
      );
      expect(await within(dialog).findByText(text)).toBeInTheDocument();
    },
  );

  it("closes the purge dialog when the tenant is already gone", async () => {
    const world = newWorld({
      removed: [removedTenant()],
      fail: (c) =>
        c.method === "POST" && c.path.endsWith("/purge")
          ? failure(404, "not_found", "tenant not found")
          : undefined,
    });
    stubTenantsApi(world);
    const { user } = renderPage(owner, { removed: "show", purge: "t9" });
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByRole("textbox"), "legacy");
    await user.click(
      within(dialog).getByRole("button", { name: "Purge tenant" }),
    );
    expect(
      await screen.findByText("That tenant was already purged."),
    ).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  });

  it("makes the purge unavailable, with the permission named, without org_tenants:write", async () => {
    const world = newWorld({ removed: [removedTenant()] });
    stubTenantsApi(world);
    const reader: Me = {
      ...owner,
      permissions: ["org_tenants:read", "entitlements:read"],
    };
    const { user } = renderPage(reader, { removed: "show" });
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(5));
    await user.click(
      within(rowOf(t, "legacy")).getByRole("button", {
        name: "Actions for legacy",
      }),
    );
    const item = await screen.findByRole("menuitem", { name: "Purge tenant" });
    expect(item).toHaveAttribute("aria-disabled", "true");
    expect(item).toHaveAccessibleDescription(/org_tenants:write/);
    await user.click(item);
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(callsOf(world, "POST", /\/purge$/)).toHaveLength(0);
  });

  it("names the deleted tenant that holds the slug when an add is refused", async () => {
    const held = tenant("t9", "legacy", { slug: derived("Legacy") });
    const world = newWorld({ removed: [held] });
    stubTenantsApi(world);
    const { user } = renderPage(owner, { new: "add" });
    const dialog = await screen.findByRole("dialog", { name: "Add tenant" });
    await within(dialog).findByRole("combobox", { name: /Add me as/ });
    await user.type(
      within(dialog).getByRole("textbox", { name: /^Name/ }),
      "Legacy",
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add tenant" }),
    );
    expect(
      await within(dialog).findByText(
        /held by the deleted tenant t9 \(legacy\); restore that tenant, or purge it/,
      ),
    ).toBeInTheDocument();
  });

  it("says nothing about freeing the slug when deleting, only that the tenant keeps it", async () => {
    stubTenantsApi(newWorld({ currentId: "t2" }));
    const { user } = renderPage();
    await pickItem(user, "data-eng", "Delete tenant");
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent("It keeps its slug while it is deleted");
    expect(dialog).toHaveTextContent("Only purging the deleted tenant frees");
    expect(dialog).toHaveTextContent("stops counting toward");
    expect(dialog).not.toHaveTextContent("slug are freed");
  });

  it("does not count removed tenants toward the limit", async () => {
    const world = newWorld({
      licensedMax: 3,
      removed: [removedTenant()],
    });
    stubTenantsApi(world);
    renderPage(owner, { removed: "show" });
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(5));
    expect(await screen.findByText("3 of 3 tenants")).toBeInTheDocument();
  });

  it("has no axe violations with removed tenants shown", async () => {
    stubTenantsApi(newWorld({ removed: [removedTenant()] }));
    const { container } = renderPage(owner, { removed: "show" });
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(5));
    expect(await axe(container)).toHaveNoViolations();
  });
});
