import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { axe, renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import {
  calls,
  failure,
  reg,
  stubRegistriesApi,
  urls,
  type RegistryWorld,
} from "../registry-common/registries-stub";
import { Hosted } from "./hosted";
import type { HostedSearch } from "./hosted-state";

const admin: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "registries:read",
    "registries:admin",
    "registries:hard_delete",
    "bucket:read",
    // Organization keys: the plan, and the tenant's page where its bucket is set.
    "entitlements:read",
    "org_tenants:read",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};
const viewer: Me = { ...admin, permissions: ["registries:read"] };
const nobody: Me = { ...admin, permissions: ["artifacts:read"] };

const hosted = (over: Partial<Parameters<typeof reg>[0]> & { id: string }) =>
  reg({ kind: "hosted", strict_mode: true, ...over });

const registries = () => [
  hosted({
    id: "h-npm",
    ecosystem: "npm",
    display_name: "Internal npm",
    slug: "internal",
  }),
  hosted({
    id: "h-apt",
    ecosystem: "apt",
    display_name: "Corp apt",
    slug: "corp",
    strict_mode: false,
    retention_days: 90,
  }),
  hosted({
    id: "h-docker",
    ecosystem: "docker",
    display_name: "Images",
    slug: "images",
  }),
  hosted({
    id: "h-old",
    ecosystem: "pypi",
    display_name: "Old wheels",
    slug: "old-wheels",
    state: "removed",
    deleted_at: new Date(Date.now() - 3 * 86_400_000).toISOString(),
  }),
  hosted({
    id: "h-gone",
    ecosystem: "cargo",
    display_name: "Gone crates",
    slug: "gone",
    state: "purged",
  }),
  // A mirror: never listed here.
  reg({
    id: "m1",
    display_name: "Public npm",
    slug: "npmjs",
    upstream_url: "https://registry.npmjs.org",
  }),
];

const names = () => [
  {
    tenant_id: "t1",
    ecosystem: "npm",
    name: "@acme/ui",
    first_published_at: "2026-02-01T09:00:00Z",
    first_registry_id: "h-npm",
  },
  {
    tenant_id: "t1",
    ecosystem: "maven",
    name: "com.acme:billing",
    first_published_at: "2026-02-03T09:00:00Z",
    first_registry_id: "h-gone",
  },
  {
    tenant_id: "t1",
    ecosystem: "pypi",
    name: "acme-tools",
    first_published_at: "2026-02-05T09:00:00Z",
    first_registry_id: "unknown-registry",
  },
];

function world(over: Partial<RegistryWorld> = {}): RegistryWorld {
  return { registries: registries(), everHosted: names(), ...over };
}

interface Spies {
  search?: (s: HostedSearch) => void;
}

function Harness({
  me,
  start,
  spies,
}: {
  me: Me;
  start: HostedSearch;
  spies: Spies;
}) {
  const [search, setSearch] = useState<HostedSearch>(start);
  return (
    <AuthProvider me={me}>
      <Hosted
        search={search}
        storageHref="/dashboard/registry/storage"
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
  start: HostedSearch = {},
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
      observe() { }
      unobserve() { }
      disconnect() { }
    },
  );
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      observe() { }
      unobserve() { }
      disconnect() { }
      takeRecords() {
        return [];
      }
    },
  );
});
afterEach(() => {
  vi.unstubAllGlobals();
  // The default toast store outlives a test: an earlier test's toasts would fill the visible slots.
  toast.clear();
});

const table = (name = "Hosted registries") =>
  screen.findByRole("table", { name });
const rowOf = (t: HTMLElement, name: string) =>
  within(t)
    .getByText(name, { selector: "a" })
    .closest("[role=row]") as HTMLElement;
const rowNames = async (name = "Hosted registries") => {
  const t = await table(name);
  return within(t)
    .getAllByRole("row")
    .slice(1)
    .map((r) => within(r).getByRole("rowheader").textContent ?? "");
};
type User = ReturnType<typeof renderPage>["user"];

describe("Hosted: list", () => {
  it("lists only hosted registries with the URL to publish and install at, strict mode and retention", async () => {
    stubRegistriesApi(world());
    renderPage();
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    expect(await rowNames()).toEqual(["Corp apt", "Images", "Internal npm"]);
    const npm = rowOf(t, "Internal npm");
    // The public base URL from discovery, not the console's own origin.
    await waitFor(() =>
      expect(npm).toHaveTextContent("kurra.example.com/npm/internal"),
    );
    expect(npm).toHaveTextContent("On");
    expect(npm).toHaveTextContent("30 days");
    const apt = rowOf(t, "Corp apt");
    expect(apt).toHaveTextContent("Off");
    expect(apt).toHaveTextContent("90 days");
    // Hostname-addressed: its own host.
    expect(rowOf(t, "Images")).toHaveTextContent("images.registry.test");
    // A copy control per address.
    expect(
      within(npm).getByRole("button", { name: /Copy address of Internal npm/ }),
    ).toBeInTheDocument();
    expect(within(t).queryByText("Public npm")).toBeNull();
    expect(within(t).queryByText("Old wheels")).toBeNull();
    expect(document.title).toBe("Hosted | Kurra");
  });

  it("asks the unified endpoint for hosted registries only", async () => {
    const fn = stubRegistriesApi(world());
    renderPage();
    await table();
    await screen.findByText("Corp apt");
    expect(urls(fn).filter((u) => u.includes("/registries"))).toEqual([
      "/api/v1/tenants/t1/registries?kind=hosted&state=active&limit=200",
    ]);
  });

  it("says where the content is kept: the tenant's bucket", async () => {
    stubRegistriesApi(world({ bucket: "acme-kurra" }));
    renderPage();
    expect(
      await screen.findByText(/in the storage bucket acme-kurra/),
    ).toBeInTheDocument();
  });

  it("warns, with a link to Object storage for someone who can change it, when the tenant has no storage", async () => {
    stubRegistriesApi(world({ bucket: null }));
    renderPage({
      ...admin,
      permissions: [...admin.permissions, "bucket:read", "bucket:write"],
    });
    expect(
      await screen.findByText("No object storage is configured"),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/Nothing can be fetched or published/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Set up object storage" }),
    ).toHaveAttribute("href", "/dashboard/registry/storage");
  });

  it("gives someone without bucket:write a notice to ask an admin, and no link", async () => {
    stubRegistriesApi(world({ bucket: null }));
    renderPage({
      ...admin,
      permissions: [...admin.permissions, "bucket:read"],
    });
    expect(
      await screen.findByText("No object storage is configured"),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/Ask a tenant admin to set it up/),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("link", { name: "Set up object storage" }),
    ).toBeNull();
  });

  it("has one bounded, self-scrolling ledger on the registries tab", async () => {
    stubRegistriesApi(world());
    renderPage();
    await table();
    expect(
      document.querySelectorAll('[data-slot="table"][data-scroll=self]'),
    ).toHaveLength(1);
  });

  it("has no axe violations", async () => {
    stubRegistriesApi(world());
    const { container } = renderPage();
    await table();
    await waitFor(() =>
      expect(screen.getByText("Corp apt")).toBeInTheDocument(),
    );
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Hosted: sorting", () => {
  it("can be sorted by every column, on both tabs", async () => {
    stubRegistriesApi(world());
    const first = renderPage();
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    expectEveryColumnSortable(t);
    first.unmount();

    renderPage(admin, { tab: "names" });
    const ledger = await table("Previously published names");
    await waitFor(() =>
      expect(within(ledger).getAllByRole("row")).toHaveLength(4),
    );
    expectEveryColumnSortable(ledger);
  });

  it("sorts registries by retention from its header, then reverses", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage();
    await waitFor(async () => expect((await rowNames()).length).toBe(3));
    const header = within(await table()).getByRole("button", {
      name: "Retention",
    });
    await user.click(header);
    // Images and Internal npm tie on 30 days and stay in name order.
    await waitFor(async () =>
      expect(await rowNames()).toEqual(["Images", "Internal npm", "Corp apt"]),
    );
    await user.click(header);
    await waitFor(async () =>
      expect(await rowNames()).toEqual(["Corp apt", "Images", "Internal npm"]),
    );
  });

  it("sorts the previously published names by when they were first published", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage(admin, { tab: "names" });
    const name = "Previously published names";
    await waitFor(async () => expect((await rowNames(name)).length).toBe(3));
    const header = within(await table(name)).getByRole("button", {
      name: "First published",
    });
    await user.click(header);
    await waitFor(async () =>
      expect(await rowNames(name)).toEqual([
        "@acme/ui",
        "com.acme:billing",
        "acme-tools",
      ]),
    );
    await user.click(header);
    await waitFor(async () =>
      expect(await rowNames(name)).toEqual([
        "acme-tools",
        "com.acme:billing",
        "@acme/ui",
      ]),
    );
  });
});

describe("Hosted: search and filters", () => {
  it("searches name, slug and address; the URL state follows and clears", async () => {
    stubRegistriesApi(world());
    const spy = vi.fn();
    const { user } = renderPage(admin, {}, { search: spy });
    await table();
    await screen.findByText("Corp apt");
    await user.type(
      screen.getByRole("searchbox", { name: "Search hosted registries" }),
      "corp",
    );
    await waitFor(() =>
      expect(spy).toHaveBeenLastCalledWith(
        expect.objectContaining({ q: "corp" }),
      ),
    );
    await waitFor(async () => expect(await rowNames()).toEqual(["Corp apt"]));
    await user.click(screen.getByRole("button", { name: /Search: corp/ }));
    await waitFor(async () => expect((await rowNames()).length).toBe(3));
  });

  it("filters by ecosystem from the URL, and shows removed ones with their time left", async () => {
    stubRegistriesApi(world());
    const first = renderPage(admin, { eco: "docker" });
    await waitFor(async () => expect(await rowNames()).toEqual(["Images"]));
    first.unmount();

    stubRegistriesApi(world());
    renderPage(admin, { state: "removed" });
    const t = await table();
    await waitFor(async () => expect(await rowNames()).toEqual(["Old wheels"]));
    expect(
      within(rowOf(t, "Old wheels")).getAllByText(/27 days left to restore/)
        .length,
    ).toBeGreaterThan(0);
  });

  it("says nothing matches when the search finds nothing", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { q: "zzz" });
    expect(
      await screen.findByText("No hosted registries match these filters"),
    ).toBeInTheDocument();
  });
});

describe("Hosted: states", () => {
  it("explains what hosted registries are on the first-use empty state, with a Create action", async () => {
    stubRegistriesApi(world({ registries: [] }));
    renderPage();
    expect(
      await screen.findByText("No hosted registries yet"),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/a registry Kurra owns, not a cache of an upstream/),
    ).toBeInTheDocument();
    expect(
      screen.getAllByRole("button", { name: "Create hosted registry" }).length,
    ).toBeGreaterThan(0);
  });

  it("says no permission without registries:read and fetches nothing", async () => {
    const fn = stubRegistriesApi(world());
    renderPage(nobody);
    expect(
      await screen.findByText("You can't view hosted registries"),
    ).toBeInTheDocument();
    expect(urls(fn).some((u) => u.includes("/registries"))).toBe(false);
  });

  it("says no permission when the server answers 403", async () => {
    stubRegistriesApi(world({ listStatus: { active: 403 } }));
    renderPage();
    expect(
      await screen.findByText("You can't view hosted registries"),
    ).toBeInTheDocument();
  });

  it("shows an error with retry when the list fails, and keeps what loaded when one state does", async () => {
    stubRegistriesApi(world({ listStatus: { active: 500 } }));
    const first = renderPage();
    expect(
      await screen.findByText(/Couldn't load hosted registries\./, undefined, {
        timeout: 5000,
      }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Try again" }),
    ).toBeInTheDocument();
    first.unmount();

    stubRegistriesApi(world({ listStatus: { removed: 500 } }));
    renderPage(admin, { state: "active,removed" });
    expect(
      await screen.findByText(
        "Couldn't load hosted registries in these statuses: Removed.",
        undefined,
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();
    expect(await screen.findByText("Corp apt")).toBeInTheDocument();
  });

  it("makes Create, Edit and Remove unavailable without registries:admin, and the names tab with it", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage(viewer);
    await screen.findByText("Corp apt");
    expect(
      screen.getByRole("button", { name: "Create hosted registry" }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(
      screen.getByRole("tab", { name: "Previously published names" }),
    ).toHaveAttribute("aria-disabled", "true");
    await user.click(
      screen.getByRole("button", { name: "Actions for Corp apt" }),
    );
    expect(
      await screen.findByRole("menuitem", { name: "Remove hosted registry" }),
    ).toHaveAttribute("aria-disabled", "true");
  });
});

/** A form page (six or more controls, CEF-01): its heading names it, and the form holds the fields and the save bar. */
const formPage = async (name: string) => {
  await screen.findByRole("heading", { level: 1, name });
  return document.querySelector<HTMLElement>('form[data-variant="page"]')!;
};

describe("Hosted: create", () => {
  const openCreate = async (user: User) => {
    await screen.findByText("Corp apt");
    await user.click(
      screen.getByRole("button", { name: "Create hosted registry" }),
    );
    return formPage("Create hosted registry");
  };
  const submit = (user: User, dialog: HTMLElement) =>
    user.click(within(dialog).getByRole("button", { name: "Create registry" }));

  it("creates a hosted npm registry, with the slug rule said before submit, and opens its drawer", async () => {
    const fn = stubRegistriesApi(world());
    const spy = vi.fn();
    const { user } = renderPage(admin, {}, { search: spy });
    const dialog = await openCreate(user);
    expect(
      within(dialog).getByText(
        /You can't change the slug, and Kurra never reuses it/,
      ),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByRole("switch", { name: /Strict mode/ }),
    ).toBeChecked();
    // A hosted registry has no upstream and no credential.
    expect(within(dialog).queryByLabelText(/^Upstream URL/)).toBeNull();
    expect(within(dialog).queryByLabelText(/^Credential/)).toBeNull();
    await user.type(within(dialog).getByLabelText(/^Name/), "Web packages");
    await user.type(within(dialog).getByLabelText(/^Slug/), "web");
    await submit(user, dialog);
    await waitFor(() =>
      expect(calls(fn, "POST", "/api/v1/tenants/t1/registries")).toEqual([
        {
          ecosystem: "npm",
          kind: "hosted",
          slug: "web",
          display_name: "Web packages",
          retention_days: 30,
        },
      ]),
    );
    await waitFor(() =>
      expect(spy).toHaveBeenLastCalledWith(
        expect.objectContaining({ registry: "new-1", new: undefined }),
      ),
    );
    expect(
      await screen.findByText("Created hosted registry Web packages"),
    ).toBeInTheDocument();
    expect(
      await screen.findByRole("dialog", { name: "Web packages" }),
    ).toBeInTheDocument();
  });

  it("creates for any ecosystem and sends the retention chosen", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage();
    const dialog = await openCreate(user);
    await user.click(
      within(dialog).getByRole("combobox", { name: /^Ecosystem/ }),
    );
    await user.click(await screen.findByRole("option", { name: "apt" }));
    await user.type(within(dialog).getByLabelText(/^Slug/), "debs");
    const days = within(dialog).getByLabelText(/^Retention/);
    await user.clear(days);
    await user.type(days, "90");
    await submit(user, dialog);
    await waitFor(() =>
      expect(
        calls(fn, "POST", "/api/v1/tenants/t1/registries")[0],
      ).toMatchObject({
        ecosystem: "apt",
        kind: "hosted",
        slug: "debs",
        retention_days: 90,
      }),
    );
  });

  it("creates a non-strict registry in one request when strict mode is turned off", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage();
    const dialog = await openCreate(user);
    await user.type(within(dialog).getByLabelText(/^Slug/), "loose");
    await user.click(
      within(dialog).getByRole("switch", { name: /Strict mode/ }),
    );
    await submit(user, dialog);
    await waitFor(() =>
      expect(
        calls(fn, "POST", "/api/v1/tenants/t1/registries")[0],
      ).toMatchObject({ kind: "hosted", slug: "loose", strict_mode: false }),
    );
    expect(calls(fn, "PATCH", "/api/v1/tenants/t1/registries/new-1")).toEqual(
      [],
    );
  });

  it("explains hostname addressing for an OCI Helm registry and sends settings.oci", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "helm-oci" });
    const dialog = await formPage("Create hosted registry");
    expect(within(dialog).getByText(/own hostname/)).toBeInTheDocument();
    await user.type(
      within(dialog).getByLabelText(/^Platform hostname/),
      "charts",
    );
    expect(
      await within(dialog).findByText(
        /https:\/\/charts\.registry\.example\.com/,
      ),
    ).toBeInTheDocument();
    await submit(user, dialog);
    await waitFor(() =>
      expect(
        calls(fn, "POST", "/api/v1/tenants/t1/registries")[0],
      ).toMatchObject({
        ecosystem: "helm",
        settings: { oci: true },
      }),
    );
  });

  it("validates the slug and the retention before anything is sent", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage();
    const dialog = await openCreate(user);
    await user.type(within(dialog).getByLabelText(/^Slug/), "Bad Slug");
    const days = within(dialog).getByLabelText(/^Retention/);
    await user.clear(days);
    await user.type(days, "5000");
    await submit(user, dialog);
    expect(
      await within(dialog).findByText(/lowercase letters, digits and hyphens/),
    ).toBeInTheDocument();
    expect(calls(fn, "POST", "/api/v1/tenants/t1/registries")).toEqual([]);
  });

  it("puts a taken slug on its field", async () => {
    stubRegistriesApi(
      world({
        postError: () =>
          failure(
            409,
            "conflict",
            "a registry with this slug already exists or was removed; slugs are never reused",
            [{ field: "slug", message: "already in use" }],
          ),
      }),
    );
    const { user } = renderPage();
    const dialog = await openCreate(user);
    await user.type(within(dialog).getByLabelText(/^Slug/), "internal");
    await submit(user, dialog);
    expect(
      await within(dialog).findByText(/That slug is taken/),
    ).toBeInTheDocument();
  });
});

describe("Hosted: detail drawer", () => {
  it("shows where to publish and install, the guard rules and where the content is stored", async () => {
    stubRegistriesApi(world({ bucket: "acme-kurra" }));
    const { user } = renderPage();
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    await user.click(within(t).getByText("Internal npm"));
    const drawer = await screen.findByRole("dialog", { name: "Internal npm" });
    await waitFor(() =>
      expect(drawer).toHaveTextContent(
        "https://kurra.example.com/npm/internal/",
      ),
    );
    expect(drawer).toHaveTextContent(
      "Only names that are reserved in this registry can be published",
    );
    expect(drawer).toHaveTextContent("Restorable for 30 days after removal");
    expect(drawer).toHaveTextContent("acme-kurra/h-npm/");
    expect(drawer).toHaveTextContent("Permanent, never reused");
    expect(drawer.querySelector('[data-slot="timestamp"]')).not.toBeNull();
    // Tabs: configure, publish, install.
    expect(
      within(drawer).getByRole("tab", { name: "Configure" }),
    ).toBeInTheDocument();
    await user.click(within(drawer).getByRole("tab", { name: "Publish" }));
    expect(drawer.textContent).toMatch(/npm publish/);
    expect(drawer).toHaveTextContent(
      "Reserve the package name in Reserved names before you publish it",
    );
  });

  it("says an ecosystem without a client publish protocol uploads through the Kurra API", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage(admin, { registry: "h-apt" });
    const drawer = await screen.findByRole("dialog", { name: "Corp apt" });
    expect(drawer).toHaveTextContent("no client publish protocol");
    await user.click(within(drawer).getByRole("tab", { name: "Publish" }));
    expect(drawer.textContent).toContain("registries/h-apt/apt-packages");
    expect(drawer).toHaveTextContent("Any name can be published");
  });

  it("explains a removed registry, offers Restore, and a purged one only says it is gone", async () => {
    stubRegistriesApi(world());
    const first = renderPage(admin, { registry: "h-old", state: "removed" });
    const drawer = await screen.findByRole("dialog", { name: "Old wheels" });
    expect(drawer).toHaveTextContent("Kurra no longer serves this registry");
    expect(
      within(drawer).getAllByRole("button", { name: "Restore registry" })
        .length,
    ).toBeGreaterThan(0);
    first.unmount();

    stubRegistriesApi(world());
    renderPage(admin, { registry: "h-gone", state: "purged" });
    const purged = await screen.findByRole("dialog", { name: "Gone crates" });
    expect(purged).toHaveTextContent("was purged");
    expect(
      within(purged).queryByRole("button", { name: "Restore registry" }),
    ).toBeNull();
  });

  it("tells a stale link its registry no longer exists", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { registry: "nope" });
    expect(
      await screen.findByText("Couldn't find that hosted registry"),
    ).toBeInTheDocument();
  });
});

/** The button at the heading of the Reserved names section opens the dialog that reserves a name. */
const openReserve = async (
  user: ReturnType<typeof renderPage>["user"],
  region: HTMLElement,
) => {
  await user.click(
    await within(region).findByRole("button", { name: "Reserve name" }),
  );
  return screen.findByRole("dialog", { name: "Reserve a name" });
};

describe("Hosted: reserved names", () => {
  it("calls out that strict mode with no reservation publishes nothing, adds a reservation and removes it", async () => {
    const fn = stubRegistriesApi(world({ reservations: [] }));
    const { user } = renderPage(admin, { edit: "h-npm" });
    // They are a section of the Edit page, below its form.
    const drawer = await screen.findByRole("region", {
      name: "Reserved names",
    });
    expect(
      await within(drawer).findByText(
        /Strict mode is on, so nothing can be published/,
      ),
    ).toBeInTheDocument();
    // Reserving is a dialog, opened from the button at the section's heading.
    const dialog = await openReserve(user, drawer);
    expect(
      within(dialog).getByText(/npm scope such as @acme/),
    ).toBeInTheDocument();
    await user.type(within(dialog).getByLabelText(/^Name or prefix/), "@acme");
    await user.click(
      within(dialog).getByRole("button", { name: "Reserve name" }),
    );
    await waitFor(() =>
      expect(
        calls(fn, "POST", "/api/v1/tenants/t1/registries/h-npm/reservations"),
      ).toEqual([{ pattern: "@acme" }]),
    );
    expect(await screen.findByText("Reserved @acme")).toBeInTheDocument();
    const list = await within(drawer).findByRole("list", {
      name: "Reserved names",
    });
    expect(list).toHaveTextContent("@acme");
    await user.click(
      within(list).getByRole("button", { name: "Delete reserved name @acme" }),
    );
    await waitFor(() =>
      expect(
        within(drawer).queryByRole("list", { name: "Reserved names" }),
      ).toBeNull(),
    );
    expect(
      await screen.findByText("Deleted reserved name @acme"),
    ).toBeInTheDocument();
  });

  it("sends the override for an exact name that a mirror already serves", async () => {
    const fn = stubRegistriesApi(world({ reservations: [] }));
    const { user } = renderPage(admin, { edit: "h-npm" });
    const drawer = await screen.findByRole("region", {
      name: "Reserved names",
    });
    const dialog = await openReserve(user, drawer);
    await user.type(
      within(dialog).getByLabelText(/^Name or prefix/),
      "left-pad",
    );
    await user.click(
      within(dialog).getByRole("checkbox", {
        name: /Reserve even if a mirror already serves/,
      }),
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Reserve name" }),
    );
    await waitFor(() =>
      expect(
        calls(fn, "POST", "/api/v1/tenants/t1/registries/h-npm/reservations"),
      ).toEqual([{ pattern: "left-pad", shadow_public_override: true }]),
    );
  });

  it("shows an overlap refusal on the pattern field", async () => {
    stubRegistriesApi(
      world({
        reservations: [],
        reserveError: () =>
          failure(409, "conflict", "pattern overlaps reservation r9", [
            { field: "pattern", message: "overlaps reservation r9" },
          ]),
      }),
    );
    const { user } = renderPage(admin, { edit: "h-npm" });
    const drawer = await screen.findByRole("region", {
      name: "Reserved names",
    });
    const dialog = await openReserve(user, drawer);
    await user.type(
      within(dialog).getByLabelText(/^Name or prefix/),
      "@acme/foo",
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Reserve name" }),
    );
    expect(
      (
        await within(dialog).findAllByText(
          /overlaps a reserved name in your organization/,
        )
      ).length,
    ).toBeGreaterThan(0);
    expect(
      within(dialog).getAllByText(/Details: pattern overlaps reservation r9/)
        .length,
    ).toBeGreaterThan(0);
  });

  it("is not in the drawer, which only shows the registry, and is not fetched for it", async () => {
    const fn = stubRegistriesApi(world());
    renderPage(admin, { registry: "h-npm" });
    const plain = await screen.findByRole("dialog", { name: "Internal npm" });
    await waitFor(() =>
      expect(plain).toHaveTextContent("https://kurra.example.com/npm/internal/"),
    );
    expect(within(plain).queryByText("Reserved names")).toBeNull();
    expect(within(plain).queryByText("Signing keys")).toBeNull();
    expect(
      within(plain).queryByRole("button", { name: "Manage signing keys" }),
    ).toBeNull();
    expect(urls(fn).some((u) => u.includes("/reservations"))).toBe(false);
    expect(urls(fn).some((u) => u.includes("/signing-keys"))).toBe(false);
  });

  it("says the sections under the form take effect at once and are not saved with it", async () => {
    stubRegistriesApi(world({ reservations: [], signingKeys: [] }));
    renderPage(admin, { edit: "h-npm" });
    expect(
      await screen.findByText(/Save changes above doesn't apply to them/),
    ).toBeInTheDocument();
  });

  it("gives every section the same shape: a heading and the button that adds to it", async () => {
    stubRegistriesApi(world({ reservations: [], signingKeys: [] }));
    renderPage(
      { ...admin, permissions: [...admin.permissions, "upstream_access:write"] },
      { edit: "h-npm" },
    );
    const add = {
      "Reserved names": "Reserve name",
      "Signing keys": "Register key",
      "Client IP ranges": "Add range",
    };
    for (const [name, button] of Object.entries(add)) {
      const region = await screen.findByRole("region", { name });
      expect(
        within(region).getByRole("heading", { level: 2, name }),
      ).toBeInTheDocument();
      expect(
        within(region).getByRole("button", { name: button }),
      ).toBeInTheDocument();
    }
  });

  it("is reached from the drawer's Edit button", async () => {
    stubRegistriesApi(world({ reservations: [], signingKeys: [] }));
    const { user } = renderPage(admin, { registry: "h-npm" });
    const drawer = await screen.findByRole("dialog", { name: "Internal npm" });
    await user.click(
      within(drawer).getByRole("button", { name: "Edit hosted registry" }),
    );
    expect(
      await screen.findByRole("region", { name: "Reserved names" }),
    ).toBeInTheDocument();
    expect(
      await screen.findByRole("region", { name: "Signing keys" }),
    ).toBeInTheDocument();
  });
});

describe("Hosted: edit", () => {
  it("turns strict mode off and changes the retention, sending only those fields", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { edit: "h-npm" });
    const dialog = await formPage("Edit Internal npm");
    await user.click(
      within(dialog).getByRole("switch", { name: /Strict mode/ }),
    );
    const days = within(dialog).getByLabelText(/^Retention/);
    await user.clear(days);
    await user.type(days, "7");
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(calls(fn, "PATCH", "/api/v1/tenants/t1/registries/h-npm")).toEqual(
        [{ strict_mode: false, retention_days: 7 }],
      ),
    );
    expect(await screen.findByText("Saved Internal npm")).toBeInTheDocument();
  });

  it("edits the ecosystem's own settings, keeping the keys it does not edit", async () => {
    const fn = stubRegistriesApi(
      world({
        registries: [
          hosted({
            id: "h-apt",
            ecosystem: "apt",
            display_name: "Corp apt",
            slug: "corp",
            settings: { signing: "none", origin: "Acme" },
          }),
        ],
      }),
    );
    const { user } = renderPage(admin, { edit: "h-apt" });
    const dialog = await formPage("Edit Corp apt");
    await user.click(
      within(dialog).getByRole("combobox", { name: /^Repository signing/ }),
    );
    await user.click(
      await screen.findByRole("option", { name: "Signed by your tenant" }),
    );
    await user.type(within(dialog).getByLabelText(/^Release validity/), "30");
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(calls(fn, "PATCH", "/api/v1/tenants/t1/registries/h-apt")).toEqual(
        [
          {
            settings: {
              signing: "tenant",
              origin: "Acme",
              valid_until_days: 30,
            },
          },
        ],
      ),
    );
  });

  it("edits a fixed-set setting from a dropdown, keeping a value it doesn't list", async () => {
    const fn = stubRegistriesApi(
      world({
        registries: [
          hosted({
            id: "h-apt",
            ecosystem: "apt",
            display_name: "Corp apt",
            slug: "corp",
            settings: { signing: "none", architectures: ["amd64", "loong64"] },
          }),
        ],
      }),
    );
    const { user } = renderPage(admin, { edit: "h-apt" });
    await screen.findByRole("heading", { level: 1, name: "Edit Corp apt" });
    const form = document.querySelector<HTMLElement>(
      'form[data-variant="page"]',
    )!;
    await user.click(
      within(form).getByRole("combobox", { name: /^Architectures/ }),
    );
    // The value the server holds is offered alongside the known set.
    expect(
      await screen.findByRole("option", { name: "loong64" }),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("option", { name: "arm64" }));
    await user.keyboard("{Escape}");
    await user.click(
      within(form).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(calls(fn, "PATCH", "/api/v1/tenants/t1/registries/h-apt")).toEqual(
        [
          {
            settings: {
              signing: "none",
              architectures: ["amd64", "arm64", "loong64"],
            },
          },
        ],
      ),
    );
  });

  it("offers no identity fields, no upstream and starts with Save unavailable", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { edit: "h-npm" });
    const dialog = await formPage("Edit Internal npm");
    expect(within(dialog).queryByLabelText(/^Slug/)).toBeNull();
    expect(within(dialog).queryByLabelText(/^Upstream URL/)).toBeNull();
    expect(
      within(dialog).getByRole("button", { name: "Save changes" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("shows a server refusal in the summary", async () => {
    stubRegistriesApi(
      world({
        patchError: () => failure(403, "forbidden", "insufficient permission"),
      }),
    );
    const { user } = renderPage(admin, { edit: "h-npm" });
    const dialog = await formPage("Edit Internal npm");
    await user.click(
      within(dialog).getByRole("switch", { name: /Strict mode/ }),
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    expect(await within(dialog).findByRole("alert")).toBeInTheDocument();
  });
});

describe("Hosted: allowed publishers", () => {
  const ACME = "https://github.com/acme/*";
  const OTHER = "https://github.com/other/*";
  const PATH = "/api/v1/tenants/t1/registries/h-npm";
  const withList = (settings: Record<string, unknown>) =>
    world({
      registries: [
        hosted({
          id: "h-npm",
          ecosystem: "npm",
          display_name: "Internal npm",
          slug: "internal",
          settings,
        }),
      ],
    });
  const list = (page: HTMLElement) =>
    within(page).getByRole("textbox", { name: /Allowed publishers/ });
  const save = (user: User, page: HTMLElement) =>
    user.click(within(page).getByRole("button", { name: "Save changes" }));

  it("saves the first publisher without asking: an empty list accepts everyone, so it narrows", async () => {
    const fn = stubRegistriesApi(withList({}));
    const { user } = renderPage(admin, { edit: "h-npm" });
    const page = await formPage("Edit Internal npm");
    await user.type(list(page), `${ACME}{Enter}`);
    await save(user, page);
    await waitFor(() =>
      expect(calls(fn, "PATCH", PATH)).toEqual([
        { settings: { attestation_publishers: [ACME] } },
      ]),
    );
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });

  it("asks before a publisher is added to a list that has some, and sends nothing on cancel", async () => {
    const fn = stubRegistriesApi(withList({ attestation_publishers: [ACME] }));
    const { user } = renderPage(admin, { edit: "h-npm" });
    const page = await formPage("Edit Internal npm");
    await user.type(list(page), `${OTHER}{Enter}`);
    await save(user, page);

    const dialog = await screen.findByRole("alertdialog");
    expect(
      within(dialog).getByText("Accept more publishers?"),
    ).toBeInTheDocument();
    expect(calls(fn, "PATCH", PATH)).toHaveLength(0);
    await user.click(within(dialog).getByRole("button", { name: /Cancel/ }));
    expect(
      await screen.findByText("Not saved. Your changes are still here."),
    ).toBeInTheDocument();
    expect(calls(fn, "PATCH", PATH)).toHaveLength(0);

    await save(user, page);
    const again = await screen.findByRole("alertdialog");
    await user.click(
      within(again).getByRole("button", { name: "Save allowed publishers" }),
    );
    await waitFor(() =>
      expect(calls(fn, "PATCH", PATH)).toEqual([
        { settings: { attestation_publishers: [ACME, OTHER] } },
      ]),
    );
  });

  it("asks before the list is cleared, and then removes the key", async () => {
    const fn = stubRegistriesApi(
      withList({
        attestation_publishers: [ACME],
        attestations: "require-valid",
      }),
    );
    const { user } = renderPage(admin, { edit: "h-npm" });
    const page = await formPage("Edit Internal npm");
    await user.click(
      within(page).getByRole("button", { name: `Remove ${ACME}` }),
    );
    await save(user, page);
    const dialog = await screen.findByRole("alertdialog");
    await user.click(
      within(dialog).getByRole("button", { name: "Save allowed publishers" }),
    );
    await waitFor(() =>
      expect(calls(fn, "PATCH", PATH)).toEqual([
        { settings: { attestations: "require-valid" } },
      ]),
    );
  });

  it("does not ask when the list narrows", async () => {
    const fn = stubRegistriesApi(
      withList({ attestation_publishers: [ACME, OTHER] }),
    );
    const { user } = renderPage(admin, { edit: "h-npm" });
    const page = await formPage("Edit Internal npm");
    await user.click(
      within(page).getByRole("button", { name: `Remove ${OTHER}` }),
    );
    await save(user, page);
    await waitFor(() =>
      expect(calls(fn, "PATCH", PATH)).toEqual([
        { settings: { attestation_publishers: [ACME] } },
      ]),
    );
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });

  it("does not ask when another setting changes and the list is untouched", async () => {
    const fn = stubRegistriesApi(withList({ attestation_publishers: [ACME] }));
    const { user } = renderPage(admin, { edit: "h-npm" });
    const page = await formPage("Edit Internal npm");
    await user.click(
      within(page).getByRole("combobox", { name: /^Provenance/ }),
    );
    await user.click(await screen.findByRole("option", { name: "Ignore" }));
    await save(user, page);
    await waitFor(() =>
      expect(calls(fn, "PATCH", PATH)).toEqual([
        {
          settings: { attestation_publishers: [ACME], attestations: "ignore" },
        },
      ]),
    );
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });

  it("is not offered for an ecosystem without it", async () => {
    stubRegistriesApi(
      world({
        registries: [
          hosted({
            id: "h-cargo",
            ecosystem: "cargo",
            display_name: "Crates",
            slug: "crates",
          }),
        ],
      }),
    );
    renderPage(admin, { edit: "h-cargo" });
    const page = await formPage("Edit Crates");
    expect(
      within(page).queryByRole("textbox", { name: /Allowed publishers/ }),
    ).toBeNull();
  });
});

describe("Hosted: delivery mode", () => {
  const control = (scope: HTMLElement) =>
    within(scope).getByRole("combobox", { name: /^Delivery mode/ });

  it("is on the Create page, and sends the mode chosen", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "npm" });
    const dialog = await formPage("Create hosted registry");
    await waitFor(() =>
      expect(control(dialog)).toHaveTextContent(
        "Inherit from tenant (default)",
      ),
    );
    await user.type(within(dialog).getByLabelText(/^Slug/), "web");
    await user.click(control(dialog));
    await user.click(
      await screen.findByRole("option", { name: "Redirect to storage" }),
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Create registry" }),
    );
    await waitFor(() =>
      expect(
        calls(fn, "POST", "/api/v1/tenants/t1/registries")[0],
      ).toMatchObject({
        ecosystem: "npm",
        kind: "hosted",
        slug: "web",
        settings: { delivery_mode: "redirect" },
      }),
    );
  });

  it("sends no settings for inherit", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "npm" });
    const dialog = await formPage("Create hosted registry");
    await user.type(within(dialog).getByLabelText(/^Slug/), "web");
    await user.click(
      within(dialog).getByRole("button", { name: "Create registry" }),
    );
    await waitFor(() =>
      expect(calls(fn, "POST", "/api/v1/tenants/t1/registries")).toHaveLength(
        1,
      ),
    );
    expect(
      calls(fn, "POST", "/api/v1/tenants/t1/registries")[0],
    ).not.toHaveProperty("settings");
  });

  it("is unavailable for a classic Helm repository, with the server's reason", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { new: "helm" });
    const dialog = await formPage("Create hosted registry");
    await waitFor(() => expect(control(dialog)).toBeDisabled());
    expect(dialog).toHaveTextContent(
      "This registry always streams through Kurra. clients of this registry can't follow a redirect to storage.",
    );
  });

  it("is on the Edit page of a registry with more settings, and removes the key for inherit", async () => {
    const fn = stubRegistriesApi(
      world({
        registries: [
          hosted({
            id: "h-docker",
            ecosystem: "docker",
            display_name: "Images",
            slug: "images",
            settings: { delivery_mode: "redirect", gc_grace_hours: 48 },
          }),
        ],
      }),
    );
    const { user } = renderPage(admin, { edit: "h-docker" });
    const page = await formPage("Edit Images");
    expect(control(page)).toHaveTextContent("Redirect to storage");
    await user.click(control(page));
    await user.click(
      await screen.findByRole("option", { name: /^Inherit from tenant/ }),
    );
    await user.click(
      within(page).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(
        calls(fn, "PATCH", "/api/v1/tenants/t1/registries/h-docker"),
      ).toEqual([{ settings: { gc_grace_hours: 48 } }]),
    );
  });

  it("closes Redirect on the Edit page when the storage can't presign", async () => {
    stubRegistriesApi(world({ bucketInfo: { can_presign: false } }));
    const { user } = renderPage(admin, { edit: "h-docker" });
    const page = await formPage("Edit Images");
    await waitFor(() =>
      expect(
        within(page).getByRole("link", { name: "Open object storage" }),
      ).toHaveAttribute("href", "/dashboard/registry/storage"),
    );
    await user.click(control(page));
    expect(
      await screen.findByRole("option", { name: "Redirect to storage" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("shows the mode, its source and the reason in the drawer", async () => {
    stubRegistriesApi(
      world({
        registries: [
          hosted({
            id: "h-npm",
            display_name: "Internal npm",
            slug: "internal",
            settings: { delivery_mode: "redirect" },
            delivery: {
              mode: "redirect",
              source: "registry",
              effective: "proxy",
              reason: "This tenant has no storage configured.",
            },
          }),
        ],
      }),
    );
    renderPage(admin, { registry: "h-npm" });
    const drawer = await screen.findByRole("dialog", { name: "Internal npm" });
    expect(drawer).toHaveTextContent(
      "Redirect to storage (set on this registry)",
    );
    expect(drawer).toHaveTextContent(
      "Downloads stream through Kurra now. This tenant has no storage configured.",
    );
  });
});

describe("Hosted: remove, restore and purge", () => {
  const openMenu = async (user: User, name: string, item: string) => {
    const t = await table();
    await waitFor(() =>
      expect(within(t).getAllByRole("row").length).toBeGreaterThan(1),
    );
    await user.click(
      within(rowOf(t, name)).getByRole("button", {
        name: `Actions for ${name}`,
      }),
    );
    await user.click(await screen.findByRole("menuitem", { name: item }));
  };

  it("removes softly with the restore window and the slug stated, after a typed confirmation", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage();
    await openMenu(user, "Corp apt", "Remove hosted registry");
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent("removes the hosted registry");
    expect(dialog).toHaveTextContent("restore it for 90 days");
    expect(dialog).toHaveTextContent("slug corp stays taken");
    await user.type(within(dialog).getByRole("textbox"), "Corp apt");
    await user.click(
      within(dialog).getByRole("button", { name: "Remove hosted registry" }),
    );
    await waitFor(() =>
      expect(
        fn.mock.calls.some(
          ([u, i]) =>
            String(u).endsWith("/registries/h-apt") &&
            (i as RequestInit).method === "DELETE",
        ),
      ).toBe(true),
    );
    expect(
      await screen.findByText(
        "Removed Corp apt. You can restore it for 90 days.",
      ),
    ).toBeInTheDocument();
  });

  it("restores from the removed list", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { state: "removed" });
    await openMenu(user, "Old wheels", "Restore hosted registry");
    await waitFor(() =>
      expect(
        fn.mock.calls.some(
          ([u, i]) =>
            String(u).endsWith("/registries/h-old/restore") &&
            (i as RequestInit).method === "POST",
        ),
      ).toBe(true),
    );
    expect(await screen.findByText("Restored Old wheels")).toBeInTheDocument();
  });

  it("purges after a typed confirmation that says the names stay on the previously published names", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { state: "removed" });
    await openMenu(user, "Old wheels", "Purge content");
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent(
      "Its names stay on the previously published names",
    );
    expect(dialog).toHaveTextContent("You can't undo this");
    await user.type(within(dialog).getByRole("textbox"), "Old wheels");
    await user.click(
      within(dialog).getByRole("button", { name: "Purge content" }),
    );
    await waitFor(() =>
      expect(
        fn.mock.calls.some(
          ([u, i]) =>
            String(u).endsWith("/registries/h-old/purge") &&
            (i as RequestInit).method === "POST",
        ),
      ).toBe(true),
    );
    expect(await screen.findByText("Purged Old wheels")).toBeInTheDocument();
  });

  it("keeps the dialog open and shows the server's failure on remove", async () => {
    stubRegistriesApi(world({ removeStatus: 500 }));
    const { user } = renderPage();
    await openMenu(user, "Images", "Remove hosted registry");
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByRole("textbox"), "Images");
    await user.click(
      within(dialog).getByRole("button", { name: "Remove hosted registry" }),
    );
    expect(
      await within(dialog).findByText(/Couldn't remove Images/),
    ).toBeInTheDocument();
  });
});

describe("Hosted: ever-hosted names", () => {
  const ledger = () => table("Previously published names");

  it("lists every name ever published with where it was first published, on its own tab", async () => {
    const fn = stubRegistriesApi(world());
    renderPage(admin, { tab: "names" });
    const t = await ledger();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    // Ordered by the ecosystem's name (Maven, npm, PyPI), then the name.
    expect(await rowNames("Previously published names")).toEqual([
      "com.acme:billing",
      "@acme/ui",
      "acme-tools",
    ]);
    expect(t).toHaveTextContent("Internal npm");
    expect(t).toHaveTextContent("Removed or purged registry");
    expect(t.querySelector('[data-slot="timestamp"]')).not.toBeNull();
    expect(urls(fn).some((u) => u.includes("/ever-hosted"))).toBe(true);
    // One self-scrolling ledger on this tab, not two stacked.
    expect(
      document.querySelectorAll('[data-slot="table"][data-scroll=self]'),
    ).toHaveLength(1);
  });

  it("opens the tab from the tab bar and keeps it in the URL", async () => {
    stubRegistriesApi(world());
    const spy = vi.fn();
    const { user } = renderPage(admin, {}, { search: spy });
    await screen.findByText("Corp apt");
    await user.click(
      screen.getByRole("tab", { name: "Previously published names" }),
    );
    await waitFor(() =>
      expect(spy).toHaveBeenLastCalledWith(
        expect.objectContaining({ tab: "names" }),
      ),
    );
    expect(await ledger()).toBeInTheDocument();
  });

  it("searches names and filters by ecosystem", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { tab: "names", q: "acme", eco: "npm,pypi" });
    await waitFor(async () =>
      expect(await rowNames("Previously published names")).toEqual([
        "@acme/ui",
        "acme-tools",
      ]),
    );
    expect(screen.getAllByText("Search: acme").length).toBeGreaterThan(0);
  });

  it("shows the empty, forbidden and error states", async () => {
    stubRegistriesApi(world({ everHosted: [] }));
    const first = renderPage(admin, { tab: "names" });
    expect(
      await screen.findByText("No names published yet"),
    ).toBeInTheDocument();
    first.unmount();

    stubRegistriesApi(world());
    const second = renderPage(viewer, { tab: "names" });
    expect(
      await screen.findByText("You can't view previously published names"),
    ).toBeInTheDocument();
    second.unmount();

    stubRegistriesApi(world({ everHostedStatus: 500 }));
    renderPage(admin, { tab: "names" });
    expect(
      await screen.findByText(
        /Couldn't load previously published names\./,
        undefined,
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();
  });

  const openRelease = async (user: User, name: string) => {
    const t = await ledger();
    await waitFor(() =>
      expect(within(t).getAllByRole("row").length).toBeGreaterThan(1),
    );
    const row = within(t).getByText(name).closest("[role=row]") as HTMLElement;
    await user.click(
      within(row).getByRole("button", { name: `Actions for ${name}` }),
    );
    await user.click(
      await screen.findByRole("menuitem", { name: "Release name" }),
    );
    return screen.findByRole("alertdialog");
  };

  it("releases a name after a typed confirmation, saying the risk and the audit record", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { tab: "names" });
    const dialog = await openRelease(user, "@acme/ui");
    expect(dialog).toHaveTextContent(
      "mirrors in this tenant can serve a package with that name again",
    );
    expect(dialog).toHaveTextContent("dependency confusion");
    expect(dialog).toHaveTextContent("records the release in the audit log");
    const confirm = within(dialog).getByRole("button", {
      name: "Release name",
    });
    expect(confirm).toHaveAttribute("aria-disabled", "true");
    await user.type(within(dialog).getByRole("textbox"), "@acme/ui");
    await user.click(
      within(dialog).getByRole("button", { name: "Release name" }),
    );
    await waitFor(() =>
      expect(
        fn.mock.calls.some(
          ([u, i]) =>
            String(u).includes(
              "/ever-hosted?ecosystem=npm&name=%40acme%2Fui",
            ) &&
            !String(u).includes("confirm") &&
            (i as RequestInit).method === "DELETE",
        ),
      ).toBe(true),
    );
    expect(await screen.findByText("Released @acme/ui")).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  });

  it("asks again with confirm=true when versions may still be hosted", async () => {
    const fn = stubRegistriesApi(world({ releaseNeedsConfirm: true }));
    const { user } = renderPage(admin, { tab: "names" });
    const dialog = await openRelease(user, "com.acme:billing");
    await user.type(within(dialog).getByRole("textbox"), "com.acme:billing");
    await user.click(
      within(dialog).getByRole("button", { name: "Release name" }),
    );
    // The first attempt is refused: the dialog stays and warns, and the same typed name now sends confirm.
    expect(
      await within(dialog).findByText("Versions may still be hosted"),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByRole("button", { name: "Release anyway" }),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Released com.acme/)).toBeNull();
    await user.click(
      within(dialog).getByRole("button", { name: "Release anyway" }),
    );
    await waitFor(() =>
      expect(
        fn.mock.calls.some(
          ([u, i]) =>
            String(u).includes(
              "ecosystem=maven&name=com.acme%3Abilling&confirm=true",
            ) && (i as RequestInit).method === "DELETE",
        ),
      ).toBe(true),
    );
    expect(
      await screen.findByText("Released com.acme:billing"),
    ).toBeInTheDocument();
  });
});

describe("Hosted: registry limit", () => {
  // Three active hosted registries in the fixture.
  const limited = (max: number) =>
    world({ entitlements: { max_hosted_registries: max } });
  const REASON =
    /This tenant can have 3 hosted registries, and that limit is reached/;

  it("shows how many of the limit are in use", async () => {
    stubRegistriesApi(limited(5));
    renderPage();
    const chip = await screen.findByText("3 of 5 hosted registries");
    expect(chip).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Create hosted registry" }),
    ).not.toHaveAttribute("aria-disabled", "true");
  });

  it("shows no count when the plan has no limit", async () => {
    stubRegistriesApi(limited(0));
    renderPage();
    await screen.findByText("Corp apt");
    expect(screen.queryByText(/^\d+ of \d+ hosted registr/)).toBeNull();
  });

  it("makes Create unavailable with the reason at the limit, and the permission reason wins without registries:admin", async () => {
    stubRegistriesApi(limited(3));
    const first = renderPage();
    expect(
      await screen.findByText("3 of 3 hosted registries"),
    ).toBeInTheDocument();
    const create = screen.getByRole("button", {
      name: "Create hosted registry",
    });
    expect(create).toHaveAttribute("aria-disabled", "true");
    expect(create).toHaveAccessibleDescription(REASON);
    first.unmount();

    stubRegistriesApi(limited(3));
    renderPage({
      ...viewer,
      permissions: [...viewer.permissions, "entitlements:read"],
    });
    await screen.findByText("3 of 3 hosted registries");
    expect(
      screen.getByRole("button", { name: "Create hosted registry" }),
    ).toHaveAccessibleDescription(/registries:admin/);
  });

  it("makes Restore unavailable at the limit, in the row menu and the drawer, and works under it", async () => {
    stubRegistriesApi(limited(3));
    const first = renderPage(admin, { state: "removed" });
    await screen.findByText("3 of 3 hosted registries");
    const t = await table();
    await waitFor(() =>
      expect(within(t).getAllByRole("row").length).toBeGreaterThan(1),
    );
    await first.user.click(
      within(rowOf(t, "Old wheels")).getByRole("button", {
        name: "Actions for Old wheels",
      }),
    );
    const item = await screen.findByRole("menuitem", {
      name: "Restore hosted registry",
    });
    expect(item).toHaveAttribute("aria-disabled", "true");
    expect(item).toHaveAccessibleDescription(REASON);
    first.unmount();

    stubRegistriesApi(limited(3));
    renderPage(admin, { registry: "h-old", state: "removed" });
    const drawer = await screen.findByRole("dialog", { name: "Old wheels" });
    await screen.findByText("3 of 3 hosted registries");
    await waitFor(() =>
      expect(
        within(drawer).getByRole("button", { name: "Restore registry" }),
      ).toHaveAttribute("aria-disabled", "true"),
    );
    expect(
      within(drawer).getByRole("button", { name: "Restore registry" }),
    ).toHaveAccessibleDescription(REASON);
    // The banner has no Restore action of its own at the limit; it says why instead.
    expect(drawer).toHaveTextContent(REASON);
  });

  it("restores under the limit", async () => {
    const fn = stubRegistriesApi(limited(5));
    const { user } = renderPage(admin, { registry: "h-old", state: "removed" });
    const drawer = await screen.findByRole("dialog", { name: "Old wheels" });
    await screen.findByText("3 of 5 hosted registries");
    const buttons = within(drawer).getAllByRole("button", {
      name: "Restore registry",
    });
    await user.click(buttons[buttons.length - 1]!);
    await waitFor(() =>
      expect(
        fn.mock.calls.some(([u]) =>
          String(u).endsWith("/registries/h-old/restore"),
        ),
      ).toBe(true),
    );
  });
});

describe("Hosted: signing keys", () => {
  const key = (id: string, label: string) => ({
    id,
    tenant_id: "t1",
    registry_id: "h-npm",
    key_type: "openpgp",
    label,
    public_key: "",
    fingerprint: `${id}`.padEnd(40, "A").toUpperCase(),
    key_id: `${id}`.padEnd(16, "B").toUpperCase(),
    algorithm: "RSA",
    bits: 4096,
    created_at_key: "2026-03-01T10:00:00Z",
    expires_at_key: null,
    added_by: "u1",
    added_at: "2026-03-01T10:00:00Z",
    revoked_at: null,
  });

  it("lists the keys on the Edit page, below the form, and registers one there", async () => {
    const fn = stubRegistriesApi(
      world({ signingKeys: [key("k1", "release"), key("k2", "backup")] }),
    );
    const { user } = renderPage(admin, { edit: "h-npm" });
    expect(
      await screen.findByRole("heading", { level: 1, name: /^Edit Internal npm/ }),
    ).toBeInTheDocument();
    const section = await screen.findByRole("region", {
      name: "Signing keys",
    });
    const table = await within(section).findByRole("table", {
      name: "Registered signing keys",
    });
    await waitFor(() =>
      expect(within(table).getAllByRole("row")).toHaveLength(3),
    );
    expect(table).toHaveTextContent("release");
    expect(table).toHaveTextContent("backup");
    await user.click(
      within(section).getByRole("button", { name: "Register key" }),
    );
    const dialog = await screen.findByRole("dialog", {
      name: "Register a key",
    });
    await user.type(
      within(dialog).getByLabelText(/^Public key/),
      "-----BEGIN PGP PUBLIC KEY BLOCK-----\nx\n-----END PGP PUBLIC KEY BLOCK-----",
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Register key" }),
    );
    await waitFor(() =>
      expect(
        calls(fn, "POST", "/api/v1/tenants/t1/registries/h-npm/signing-keys"),
      ).toHaveLength(1),
    );
  });

  it("marks the key a link names", async () => {
    stubRegistriesApi(
      world({ signingKeys: [key("k1", "release"), key("k2", "backup")] }),
    );
    renderPage(admin, { edit: "h-npm", key: "k2" });
    const table = await screen.findByRole("table", {
      name: "Registered signing keys",
    });
    await waitFor(() =>
      expect(within(table).getAllByRole("row")).toHaveLength(3),
    );
    const rows = within(table).getAllByRole("row").slice(1);
    const linked = rows.filter((r) => within(r).queryByText("Linked"));
    expect(linked).toHaveLength(1);
    expect(linked[0]).toHaveTextContent("backup");
  });

  it("is not in the drawer, which says nothing about the keys", async () => {
    stubRegistriesApi(world({ signingKeys: [key("k1", "release")] }));
    renderPage(admin, { registry: "h-npm" });
    const drawer = await screen.findByRole("dialog", { name: "Internal npm" });
    await waitFor(() =>
      expect(drawer).toHaveTextContent("https://kurra.example.com/npm/internal/"),
    );
    expect(within(drawer).queryByText(/active key/)).toBeNull();
    expect(within(drawer).queryByText("release")).toBeNull();
  });
});

describe("Hosted: client IP ranges", () => {
  const access: Me = {
    ...admin,
    permissions: [...admin.permissions, "upstream_access:write"],
  };
  const range = { cidr: "10.0.0.0/8", upstream_id: "h-npm" };
  const allowPath = "/api/v1/tenants/t1/registries/h-npm/access/allowlist";

  it("lists the ranges in the drawer, under the same Connect a client heading as a mirror, and changes none there", async () => {
    stubRegistriesApi(world({ allowlist: [range] }));
    renderPage(access, { registry: "h-npm" });
    const drawer = await screen.findByRole("dialog", { name: "Internal npm" });
    expect(
      within(drawer).getByRole("heading", { name: "Connect a client" }),
    ).toBeInTheDocument();
    const list = await within(drawer).findByRole("list", {
      name: "Client IP ranges",
    });
    expect(list).toHaveTextContent("10.0.0.0/8");
    expect(within(drawer).queryByLabelText(/^CIDR range/)).toBeNull();
    expect(
      within(drawer).queryByRole("button", { name: "Remove 10.0.0.0/8" }),
    ).toBeNull();
  });

  it("adds and removes a range on the Edit page", async () => {
    const fn = stubRegistriesApi(world({ allowlist: [range] }));
    const { user } = renderPage(access, { edit: "h-npm" });
    const section = await screen.findByRole("region", {
      name: "Client IP ranges",
    });
    await within(section).findByRole("list", { name: "Client IP ranges" });
    // Adding is a dialog, opened from the button at the section's heading.
    await user.click(within(section).getByRole("button", { name: "Add range" }));
    const dialog = await screen.findByRole("dialog", {
      name: "Add a client IP range",
    });
    await user.type(
      within(dialog).getByLabelText(/^CIDR range/),
      "192.168.0.0/16",
    );
    await user.click(within(dialog).getByRole("button", { name: "Add range" }));
    await waitFor(() =>
      expect(calls(fn, "POST", allowPath)).toEqual([{ cidr: "192.168.0.0/16" }]),
    );
    await user.click(
      await within(section).findByRole("button", { name: "Remove 10.0.0.0/8" }),
    );
    await waitFor(() =>
      expect(
        fn.mock.calls.some(
          ([u, i]) =>
            String(u).includes("/access/allowlist?cidr=10.0.0.0%2F8") &&
            (i as RequestInit).method === "DELETE",
        ),
      ).toBe(true),
    );
  });

  it("is left out of the drawer and the Edit page without the license, and asks for nothing", async () => {
    const fn = stubRegistriesApi(
      world({ entitlements: { advanced_rbac: false }, allowlist: [range] }),
    );
    const first = renderPage(access, { registry: "h-npm" });
    const drawer = await screen.findByRole("dialog", { name: "Internal npm" });
    await within(drawer).findByText("Connect a client");
    expect(within(drawer).queryByText("Client IP ranges")).toBeNull();
    first.unmount();
    renderPage(access, { edit: "h-npm" });
    await screen.findByRole("region", { name: "Signing keys" });
    expect(screen.queryByRole("region", { name: "Client IP ranges" })).toBeNull();
    expect(urls(fn).some((u) => u.includes("/access/allowlist"))).toBe(false);
  });
});
