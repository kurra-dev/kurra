import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { untranslatedText } from "@/test/pseudo";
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
import {
  NETWORK_ALLOWLIST_SECTION,
  settingsSectionHref,
} from "../org-settings";
import { Mirrors } from "./mirrors";
import type { MirrorsSearch } from "./mirrors-state";

const admin: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "registries:read",
    "registries:admin",
    "registries:hard_delete",
    "credentials:read",
    "network_allowlist:write",
    "upstream_access:write",
    "entitlements:read",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};
const viewer: Me = { ...admin, permissions: ["registries:read"] };
const nobody: Me = { ...admin, permissions: ["artifacts:read"] };

const CREDS = [
  {
    id: "cr1",
    tenant_id: "t1",
    name: "hub-login",
    scheme: "basic" as const,
    username: "ci-bot",
    created_at: "2026-03-01T10:00:00Z",
    updated_at: "2026-03-01T10:00:00Z",
  },
  {
    id: "cr2",
    tenant_id: "t1",
    name: "ghcr-token",
    scheme: "bearer" as const,
    created_at: "2026-03-01T10:00:00Z",
    updated_at: "2026-03-01T10:00:00Z",
  },
];

const registries = () => [
  reg({
    id: "npmjs",
    display_name: "Public npm",
    slug: "npmjs",
    upstream_url: "https://registry.npmjs.org",
    seed_key: "npmjs",
  }),
  reg({
    id: "hub",
    ecosystem: "docker",
    display_name: "Docker Hub",
    slug: "hub",
    upstream_url: "https://registry-1.docker.io",
    upstream_credential_id: "cr1",
  }),
  reg({
    id: "deb",
    ecosystem: "apt",
    display_name: "Debian",
    slug: "debian",
    upstream_url: "https://deb.debian.org/debian",
  }),
  reg({
    id: "old",
    ecosystem: "pypi",
    display_name: "Old index",
    slug: "old-index",
    upstream_url: "https://pypi.example.com",
    state: "removed",
    deleted_at: new Date(Date.now() - 2 * 86_400_000).toISOString(),
    retention_days: 30,
  }),
  reg({
    id: "gone",
    ecosystem: "cargo",
    display_name: "Gone crates",
    slug: "gone",
    upstream_url: "https://crates.example.com",
    state: "purged",
  }),
  // A hosted registry: never listed here.
  reg({ id: "own", kind: "hosted", display_name: "Own npm", slug: "own" }),
];

function world(over: Partial<RegistryWorld> = {}): RegistryWorld {
  return { registries: registries(), credentials: CREDS, ...over };
}

interface Spies {
  search?: (s: MirrorsSearch) => void;
}

/** The URL state lives in a wrapper, as the route's does. */
function Harness({
  me,
  start,
  spies,
}: {
  me: Me;
  start: MirrorsSearch;
  spies: Spies;
}) {
  const [search, setSearch] = useState<MirrorsSearch>(start);
  return (
    <AuthProvider me={me}>
      <Mirrors
        search={search}
        onSearchChange={(patch) =>
          setSearch((prev) => {
            const next = { ...prev, ...patch };
            spies.search?.(next);
            return next;
          })
        }
        credentialsHref="/dashboard/registry/credentials"
        settingsHref={settingsSectionHref(NETWORK_ALLOWLIST_SECTION)}
        storageHref="/dashboard/registry/storage"
      />
    </AuthProvider>
  );
}

function renderPage(
  me: Me = admin,
  start: MirrorsSearch = {},
  spies: Spies = {},
  locale?: string,
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <Harness me={me} start={start} spies={spies} />
    </QueryClientProvider>,
    { toast: true, ...(locale ? { locale } : {}) },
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

const table = () => screen.findByRole("table", { name: "Mirrors" });
// An edit form is always a page that replaces the list, not a dialog, so its form is found by its heading and the page that
// holds it.
async function editPage(heading: string): Promise<HTMLElement> {
  await screen.findByRole("heading", { name: heading });
  return document.querySelector<HTMLElement>('[data-slot="mirrors"]')!;
}
const rowOf = (t: HTMLElement, name: string) =>
  within(t)
    .getByText(name, { selector: "a" })
    .closest("[role=row]") as HTMLElement;
const rowNames = async () => {
  const t = await table();
  return within(t)
    .getAllByRole("row")
    .slice(1)
    .map((r) => within(r).getByRole("rowheader").textContent ?? "");
};
type User = ReturnType<typeof renderPage>["user"];

describe("Mirrors: list", () => {
  it("lists the active mirrors of every ecosystem as one ledger with address, upstream and credential", async () => {
    stubRegistriesApi(world());
    renderPage();
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    expect(await rowNames()).toEqual([
      "Debian",
      "Docker Hub",
      "Public npmDefault",
    ]);
    const hub = rowOf(t, "Docker Hub");
    // Hostname-addressed: its own host, not a path.
    expect(hub).toHaveTextContent("hub.registry.test");
    expect(hub).toHaveTextContent("registry-1.docker.io");
    await waitFor(() =>
      expect(hub).toHaveTextContent("hub-login (Basic, ci-bot)"),
    );
    const deb = rowOf(t, "Debian");
    expect(deb).toHaveTextContent("/apt/debian/");
    expect(deb).toHaveTextContent("deb.debian.org/debian");
    expect(deb).toHaveTextContent("None");
    // The default mirror is tagged; a hosted registry and removed or purged ones are not listed.
    expect(rowOf(t, "Public npm")).toHaveTextContent("Default");
    expect(within(t).queryByText("Own npm")).toBeNull();
    expect(within(t).queryByText("Old index")).toBeNull();
    expect(document.title).toBe("Mirrors | Kurra");
  });

  it("asks the unified endpoint for mirrors only, not four stores", async () => {
    const fn = stubRegistriesApi(world());
    renderPage();
    await table();
    await screen.findByText("Debian");
    const listed = urls(fn).filter((u) => u.includes("/registries"));
    expect(listed).toEqual([
      "/api/v1/tenants/t1/registries?kind=mirror&state=active&limit=200",
    ]);
    expect(
      urls(fn).some((u) => /\/(apt-|rpm-|composer-)?upstreams/.test(u)),
    ).toBe(false);
  });

  it("reads every page, not just the first", async () => {
    const fn = stubRegistriesApi(world({ paged: true }));
    renderPage();
    await table();
    await waitFor(() =>
      expect(screen.getByText("Public npm")).toBeInTheDocument(),
    );
    expect(urls(fn).some((u) => u.includes("cursor=c2"))).toBe(true);
  });

  it("has one bounded, self-scrolling ledger", async () => {
    stubRegistriesApi(world());
    renderPage();
    await table();
    expect(
      document.querySelectorAll('[data-slot="table"][data-scroll=self]'),
    ).toHaveLength(1);
  });

  it("hides the credential column's values without credentials:read, and does not ask for them", async () => {
    const fn = stubRegistriesApi(world());
    renderPage({ ...admin, permissions: ["registries:read"] });
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    expect(urls(fn).some((u) => u.includes("upstream-credentials"))).toBe(
      false,
    );
    expect(
      within(t).getAllByText(
        "Showing the upstream credential needs the credentials:read permission.",
      ).length,
    ).toBeGreaterThan(0);
  });

  it("marks a mirror that needs attention with its warning in the status", async () => {
    stubRegistriesApi(
      world({
        registries: [
          reg({
            id: "hub",
            ecosystem: "docker",
            display_name: "Docker Hub",
            slug: "hub",
            upstream_url: "https://registry-1.docker.io",
            warnings: ["Pulls from Docker Hub are anonymous"],
            credential_recommended: true,
          }),
        ],
      }),
    );
    renderPage();
    const t = await table();
    await waitFor(() =>
      expect(
        within(t).getAllByText(/Pulls from Docker Hub are anonymous/).length,
      ).toBeGreaterThan(0),
    );
  });

  it("has no axe violations", async () => {
    stubRegistriesApi(world());
    const { container } = renderPage();
    await table();
    await waitFor(() => expect(screen.getByText("Debian")).toBeInTheDocument());
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Mirrors: sorting", () => {
  it("can be sorted by every column", async () => {
    stubRegistriesApi(world());
    renderPage();
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    expectEveryColumnSortable(t);
  });

  it("sorts by the upstream from its header, then reverses", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage();
    await waitFor(async () => expect((await rowNames()).length).toBe(3));
    const header = within(await table()).getByRole("button", {
      name: "Upstream",
    });
    await user.click(header);
    // deb.debian.org sorts before both registry hosts.
    await waitFor(async () => expect((await rowNames())[0]).toBe("Debian"));
    await user.click(header);
    await waitFor(async () => expect((await rowNames()).at(-1)).toBe("Debian"));
  });

  it("keeps the mirrors with no credential last either way", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage();
    await waitFor(async () => expect((await rowNames()).length).toBe(3));
    const header = within(await table()).getByRole("button", {
      name: "Upstream credential",
    });
    await user.click(header);
    await waitFor(async () => expect((await rowNames())[0]).toBe("Docker Hub"));
    await user.click(header);
    await waitFor(async () => expect((await rowNames())[0]).toBe("Docker Hub"));
  });
});

describe("Mirrors: search and filters", () => {
  it("searches name, address and upstream; the URL state follows and clears", async () => {
    stubRegistriesApi(world());
    const spy = vi.fn();
    const { user } = renderPage(admin, {}, { search: spy });
    await table();
    await screen.findByText("Debian");
    await user.type(
      screen.getByRole("searchbox", { name: "Search mirrors" }),
      "debian",
    );
    await waitFor(() =>
      expect(spy).toHaveBeenLastCalledWith(
        expect.objectContaining({ q: "debian" }),
      ),
    );
    await waitFor(async () => expect(await rowNames()).toEqual(["Debian"]));
    await user.click(screen.getByRole("button", { name: /Search: debian/ }));
    await waitFor(async () => expect((await rowNames()).length).toBe(3));
  });

  it("filters by ecosystem from the URL", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { eco: "docker" });
    await waitFor(async () => expect(await rowNames()).toEqual(["Docker Hub"]));
    expect(screen.getAllByText("Ecosystem: Docker").length).toBeGreaterThan(0);
  });

  it("shows removed mirrors, with their retention, when asked, and fetches that state only", async () => {
    const fn = stubRegistriesApi(world());
    renderPage(admin, { state: "removed" });
    const t = await table();
    await waitFor(async () => expect(await rowNames()).toEqual(["Old index"]));
    expect(
      within(rowOf(t, "Old index")).getAllByText(/28 days left to restore/)
        .length,
    ).toBeGreaterThan(0);
    expect(urls(fn).some((u) => u.includes("state=removed"))).toBe(true);
    expect(urls(fn).some((u) => u.includes("state=active"))).toBe(false);
    expect(screen.getAllByText("Status: Removed").length).toBeGreaterThan(0);
  });

  it("merges several states and marks a purged mirror as gone", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { state: "active,purged" });
    const t = await table();
    await waitFor(async () =>
      expect(await rowNames()).toEqual([
        "Debian",
        "Docker Hub",
        "Gone crates",
        "Public npmDefault",
      ]),
    );
    expect(
      within(rowOf(t, "Gone crates")).getAllByText(/can't be restored/).length,
    ).toBeGreaterThan(0);
  });

  it("says nothing matches when the search finds nothing", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { q: "zzz" });
    expect(
      await screen.findByText("No mirrors match your filters"),
    ).toBeInTheDocument();
  });
});

describe("Mirrors: states", () => {
  it("shows the first-use empty state with an Add action", async () => {
    stubRegistriesApi(world({ registries: [] }));
    renderPage();
    expect(await screen.findByText("No mirrors yet")).toBeInTheDocument();
    expect(
      screen.getAllByRole("button", { name: "Add mirror" }).length,
    ).toBeGreaterThan(0);
  });

  it("says no permission without registries:read and fetches nothing", async () => {
    const fn = stubRegistriesApi(world());
    renderPage(nobody);
    expect(
      await screen.findByText("You can't view mirrors"),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/requires the registries:read permission/),
    ).toBeInTheDocument();
    expect(urls(fn).some((u) => u.includes("/registries"))).toBe(false);
  });

  it("says no permission when the server answers 403", async () => {
    stubRegistriesApi(world({ listStatus: { active: 403 } }));
    renderPage();
    expect(
      await screen.findByText("You can't view mirrors"),
    ).toBeInTheDocument();
  });

  it("shows an error with retry when the list fails, and keeps what loaded when only one state does", async () => {
    stubRegistriesApi(world({ listStatus: { active: 500 } }));
    const first = renderPage();
    expect(
      await screen.findByText(/^Couldn't load mirrors\. /, undefined, {
        timeout: 5000,
      }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /Try again$/ }),
    ).toBeInTheDocument();
    first.unmount();

    stubRegistriesApi(world({ listStatus: { removed: 500 } }));
    renderPage(admin, { state: "active,removed" });
    expect(
      await screen.findByText("Couldn't load the Removed mirrors.", undefined, {
        timeout: 5000,
      }),
    ).toBeInTheDocument();
    expect(await screen.findByText("Docker Hub")).toBeInTheDocument();
  });

  it("makes Add, Edit and Remove unavailable, with the reason, without registries:admin", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage(viewer);
    await screen.findByText("Docker Hub");
    const add = screen.getByRole("button", { name: "Add mirror" });
    expect(add).toHaveAttribute("aria-disabled", "true");
    await user.click(add);
    expect(screen.queryByRole("dialog")).toBeNull();
    await user.click(
      screen.getByRole("button", { name: "Actions for Debian" }),
    );
    expect(
      await screen.findByRole("menuitem", { name: "Remove mirror" }),
    ).toHaveAttribute("aria-disabled", "true");
  });
});

/** The form page in the pseudo-locale, where its heading's name is no longer the English one. */
const pseudoPage = async () => {
  await screen.findByRole("heading", { level: 1 });
  await waitFor(() =>
    expect(document.querySelector('form[data-variant="page"]')).not.toBeNull(),
  );
  return document.querySelector<HTMLElement>('form[data-variant="page"]')!;
};

/** A form page (six or more controls, CEF-01): its heading names it, and the form holds the fields and the save bar. */
const formPage = async (name: string) => {
  await screen.findByRole("heading", { level: 1, name });
  return document.querySelector<HTMLElement>('form[data-variant="page"]')!;
};

describe("Mirrors: add", () => {
  const openAdd = async (user: User) => {
    await screen.findByText("Docker Hub");
    await user.click(screen.getByRole("button", { name: "Add mirror" }));
    return formPage("Add mirror");
  };
  const fill = async (
    user: User,
    dialog: HTMLElement,
    slug: string,
    url: string,
    name?: string,
  ) => {
    if (name) await user.type(within(dialog).getByLabelText(/^Name/), name);
    await user.type(
      within(dialog).getByLabelText(/^(Slug|Platform hostname)/),
      slug,
    );
    await user.type(within(dialog).getByLabelText(/^Upstream URL/), url);
  };
  const submit = (user: User, dialog: HTMLElement) =>
    user.click(within(dialog).getByRole("button", { name: "Add mirror" }));

  it("creates an npm mirror on the unified endpoint and opens its drawer", async () => {
    const fn = stubRegistriesApi(world());
    const spy = vi.fn();
    const { user } = renderPage(admin, {}, { search: spy });
    const dialog = await openAdd(user);
    expect(
      await within(dialog).findByText(
        /Clients use https:\/\/kurra\.example\.com\/npm\/<slug>\//,
      ),
    ).toBeInTheDocument();
    await fill(
      user,
      dialog,
      "corp-npm",
      "https://npm.corp.example",
      "Corp npm",
    );
    await submit(user, dialog);
    await waitFor(() =>
      expect(calls(fn, "POST", "/api/v1/tenants/t1/registries")).toEqual([
        {
          ecosystem: "npm",
          kind: "mirror",
          slug: "corp-npm",
          display_name: "Corp npm",
          upstream_url: "https://npm.corp.example",
        },
      ]),
    );
    await waitFor(() =>
      expect(spy).toHaveBeenLastCalledWith(
        expect.objectContaining({ mirror: "new-1", new: undefined }),
      ),
    );
    expect(
      await screen.findByText("Added mirror Corp npm"),
    ).toBeInTheDocument();
    expect(
      await screen.findByRole("dialog", { name: "Corp npm" }),
    ).toBeInTheDocument();
  });

  it("defaults the name to the slug and links an existing credential", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage();
    const dialog = await openAdd(user);
    await fill(user, dialog, "mine", "https://npm.corp.example");
    await user.click(
      within(dialog).getByRole("combobox", { name: /^Upstream credential/ }),
    );
    await user.click(
      await screen.findByRole("option", { name: "ghcr-token (Bearer)" }),
    );
    await submit(user, dialog);
    await waitFor(() =>
      expect(calls(fn, "POST", "/api/v1/tenants/t1/registries")).toEqual([
        {
          ecosystem: "npm",
          kind: "mirror",
          slug: "mine",
          upstream_url: "https://npm.corp.example",
          upstream_credential_id: "cr2",
        },
      ]),
    );
  });

  it("explains hostname addressing for Docker and sends the ecosystem the person chose", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage();
    const dialog = await openAdd(user);
    await user.click(
      within(dialog).getByRole("combobox", { name: /^Ecosystem/ }),
    );
    await user.click(await screen.findByRole("option", { name: "Docker" }));
    await fill(user, dialog, "quay", "https://quay.io");
    expect(
      await within(dialog).findByText(/https:\/\/quay\.registry\.example\.com/),
    ).toBeInTheDocument();
    await submit(user, dialog);
    await waitFor(() =>
      expect(
        calls(fn, "POST", "/api/v1/tenants/t1/registries")[0],
      ).toMatchObject({
        ecosystem: "docker",
        slug: "quay",
      }),
    );
  });

  it("starts on the ecosystem in the URL, and sends settings.oci for an OCI Helm mirror", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "helm-oci" });
    const dialog = await formPage("Add mirror");
    await fill(user, dialog, "charts", "https://ghcr.io");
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

  it("fixes a Homebrew mirror's upstream to ghcr.io, and frees the field again for another ecosystem", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "homebrew" });
    const dialog = await formPage("Add mirror");
    const upstream =
      within(dialog).getByLabelText<HTMLInputElement>(/^Upstream URL/);
    expect(upstream.value).toBe("https://ghcr.io");
    expect(upstream).toHaveAttribute("readonly");
    expect(
      within(dialog).getByText(/a Homebrew mirror always fetches from there/),
    ).toBeInTheDocument();

    const choose = async (name: string) => {
      await user.click(
        within(dialog).getByRole("combobox", { name: /^Ecosystem/ }),
      );
      await user.click(await screen.findByRole("option", { name }));
    };
    await choose("npm");
    const free =
      within(dialog).getByLabelText<HTMLInputElement>(/^Upstream URL/);
    expect(free.value).toBe("");
    expect(free).not.toHaveAttribute("readonly");
    await choose("Homebrew");
    expect(
      within(dialog).getByLabelText<HTMLInputElement>(/^Upstream URL/).value,
    ).toBe("https://ghcr.io");

    await user.type(within(dialog).getByLabelText(/^Slug/), "brew");
    await submit(user, dialog);
    await waitFor(() =>
      expect(
        calls(fn, "POST", "/api/v1/tenants/t1/registries")[0],
      ).toMatchObject({
        ecosystem: "homebrew",
        kind: "mirror",
        slug: "brew",
        upstream_url: "https://ghcr.io",
      }),
    );
  });

  it("validates the slug and the URL on their fields before anything is sent", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage();
    const dialog = await openAdd(user);
    await fill(user, dialog, "Bad_Slug", "https://user:pw@host.example/");
    await submit(user, dialog);
    expect(
      await within(dialog).findByText(/lowercase letters, digits and hyphens/),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByText(/without a username or password/),
    ).toBeInTheDocument();
    expect(within(dialog).getByLabelText(/^Slug/)).toHaveAttribute(
      "aria-invalid",
      "true",
    );
    expect(calls(fn, "POST", "/api/v1/tenants/t1/registries")).toEqual([]);
  });

  it("holds a hostname slug to the host rules", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "docker" });
    const dialog = await formPage("Add mirror");
    await fill(user, dialog, "registry", "https://quay.io");
    await submit(user, dialog);
    expect(
      await within(dialog).findByText(/Kurra reserves that hostname/),
    ).toBeInTheDocument();
    expect(calls(fn, "POST", "/api/v1/tenants/t1/registries")).toEqual([]);
  });

  it("shows the server's private-network refusal on the URL field, with the allowlist link when allowed", async () => {
    stubRegistriesApi(
      world({
        postError: () =>
          failure(
            422,
            "validation_error",
            "upstream_url must be a public, resolvable host",
            [
              {
                field: "upstream_url",
                message:
                  "must be a public, resolvable host: not loopback, link-local, or a private address",
              },
            ],
          ),
      }),
    );
    const { user } = renderPage();
    const dialog = await openAdd(user);
    await fill(user, dialog, "internal", "http://10.0.0.5:4873");
    await submit(user, dialog);
    expect(
      await within(dialog).findByText(/can only reach public addresses/),
    ).toBeInTheDocument();
    expect(within(dialog).getByLabelText(/^Upstream URL/)).toHaveAttribute(
      "aria-invalid",
      "true",
    );
    expect(
      within(dialog).getByRole("link", {
        name: "Manage the network allowlist",
      }),
    ).toHaveAttribute(
      "href",
      "/dashboard/organization/settings#network-allowlist",
    );
    // The dialog stays open with what was typed.
    expect(within(dialog).getByLabelText(/^Slug/)).toHaveValue("internal");
  });

  it("explains the allowlist without a link when the person can't edit it", async () => {
    stubRegistriesApi(
      world({
        postError: () =>
          failure(422, "validation_error", "bad", [
            {
              field: "upstream_url",
              message:
                "must be a public, resolvable host: not loopback, link-local, or a private address",
            },
          ]),
      }),
    );
    const { user } = renderPage({
      ...admin,
      permissions: admin.permissions.filter(
        (p) => p !== "network_allowlist:write",
      ),
    });
    const dialog = await openAdd(user);
    await fill(user, dialog, "local", "http://192.168.1.4/");
    await submit(user, dialog);
    expect(
      await within(dialog).findByText(
        /An organization owner can add the range to the network allowlist\./,
      ),
    ).toBeInTheDocument();
    expect(
      within(dialog).queryByRole("link", {
        name: "Manage the network allowlist",
      }),
    ).toBeNull();
  });

  it("puts a taken slug on its field, a missing base domain on the ecosystem and an unknown credential on its field", async () => {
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
    const first = renderPage();
    let dialog = await openAdd(first.user);
    await fill(first.user, dialog, "debian", "https://deb.example.com");
    await submit(first.user, dialog);
    expect(
      await within(dialog).findByText(/Kurra never reuses one/),
    ).toBeInTheDocument();
    first.unmount();

    stubRegistriesApi(
      world({
        postError: () =>
          failure(
            422,
            "validation_error",
            "ecosystem needs hostname addressing",
            [
              {
                field: "ecosystem",
                message:
                  "needs hostname addressing, but this deployment has no registry base domain configured",
              },
              {
                field: "upstream_credential_id",
                message: "does not name an upstream credential of this tenant",
              },
            ],
          ),
      }),
    );
    const second = renderPage();
    dialog = await openAdd(second.user);
    await fill(second.user, dialog, "quay", "https://quay.io");
    await submit(second.user, dialog);
    expect(
      await within(dialog).findByText(/no registry base domain configured/),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByText(/That upstream credential doesn't exist/),
    ).toBeInTheDocument();
  });

  it("says a credential isn't allowed to go to the chosen upstream, not that it is gone", async () => {
    stubRegistriesApi(
      world({
        postError: () =>
          failure(
            422,
            "validation_error",
            "upstream_credential_id is not bound",
            [
              {
                field: "upstream_credential_id",
                message: "is not covered by the credential's allowed_upstreams",
              },
            ],
          ),
      }),
    );
    const { user } = renderPage();
    const dialog = await openAdd(user);
    await fill(user, dialog, "quay", "https://quay.io");
    await submit(user, dialog);
    expect(
      await within(dialog).findByText(
        /isn't allowed to be sent to this upstream/,
      ),
    ).toBeInTheDocument();
    expect(
      within(dialog).queryByText(/That upstream credential doesn't exist/),
    ).toBeNull();
  });

  it("disables the credential choice, with the reason, without credentials:read", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage({
      ...admin,
      permissions: ["registries:read", "registries:admin"],
    });
    const dialog = await openAdd(user);
    expect(
      within(dialog).getByRole("combobox", { name: /^Upstream credential/ }),
    ).toBeDisabled();
    expect(
      within(dialog).getByText(/Listing upstream credentials requires the/),
    ).toBeInTheDocument();
  });
});

describe("Mirrors: delivery mode", () => {
  /** Reads the tenant's storage and settings, as an admin with the storage and settings permissions does. */
  const withStorage: Me = {
    ...admin,
    permissions: [
      ...admin.permissions,
      "bucket:read",
      "bucket:write",
      "settings:read",
    ],
  };
  const control = (scope: HTMLElement) =>
    within(scope).getByRole("combobox", { name: /^Delivery mode/ });
  const fillAdd = async (user: User, page: HTMLElement) => {
    await user.type(within(page).getByLabelText(/^Slug/), "corp");
    await user.type(
      within(page).getByLabelText(/^Upstream URL/),
      "https://npm.corp.example",
    );
  };
  const post = (fn: ReturnType<typeof stubRegistriesApi>) =>
    calls(fn, "POST", "/api/v1/tenants/t1/registries");

  it("starts on inherit, shows what the tenant gives, and sends no key for it", async () => {
    const fn = stubRegistriesApi(
      world({ tenantSettings: { delivery_mode: "redirect" } }),
    );
    const { user } = renderPage(withStorage);
    const page = await (async () => {
      await screen.findByText("Docker Hub");
      await user.click(screen.getByRole("button", { name: "Add mirror" }));
      return formPage("Add mirror");
    })();
    await waitFor(() =>
      expect(control(page)).toHaveTextContent(
        "Inherit from tenant (currently: Redirect to storage) (default)",
      ),
    );
    expect(page).toHaveTextContent(/via the public endpoint/);
    await fillAdd(user, page);
    await user.click(within(page).getByRole("button", { name: "Add mirror" }));
    await waitFor(() => expect(post(fn)).toHaveLength(1));
    expect(post(fn)[0]).not.toHaveProperty("settings");
  });

  it("sends settings.delivery_mode when a mode is chosen, beside the ecosystem's own settings", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "helm-oci" });
    const page = await formPage("Add mirror");
    await user.type(
      within(page).getByLabelText(/^Platform hostname/),
      "charts",
    );
    await user.type(
      within(page).getByLabelText(/^Upstream URL/),
      "https://ghcr.io",
    );
    await user.click(control(page));
    await user.click(
      await screen.findByRole("option", { name: "Redirect to storage" }),
    );
    await user.click(within(page).getByRole("button", { name: "Add mirror" }));
    await waitFor(() =>
      expect(post(fn)[0]).toMatchObject({
        ecosystem: "helm",
        settings: { oci: true, delivery_mode: "redirect" },
      }),
    );
  });

  it("is unavailable, with the server's reason, for a registry that can only proxy", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "apk" });
    const page = await formPage("Add mirror");
    await waitFor(() => expect(control(page)).toBeDisabled());
    expect(page).toHaveTextContent(
      "This registry always streams through Kurra. clients of this registry can't follow a redirect to storage.",
    );
    await fillAdd(user, page);
    await user.click(within(page).getByRole("button", { name: "Add mirror" }));
    await waitFor(() => expect(post(fn)).toHaveLength(1));
    expect(post(fn)[0]).not.toHaveProperty("settings");
  });

  it("follows the ecosystem chosen: classic Helm proxies only, OCI Helm can redirect", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "helm" });
    const page = await formPage("Add mirror");
    await waitFor(() => expect(control(page)).toBeDisabled());
    await user.click(
      within(page).getByRole("combobox", { name: /^Ecosystem/ }),
    );
    await user.click(
      await screen.findByRole("option", { name: "Helm (OCI images)" }),
    );
    await waitFor(() => expect(control(page)).toBeEnabled());
  });

  it("closes Redirect, and links to Object storage, when the storage can't presign", async () => {
    stubRegistriesApi(world({ bucketInfo: { can_presign: false } }));
    const { user } = renderPage(withStorage, { new: "npm" });
    const page = await formPage("Add mirror");
    await waitFor(() =>
      expect(page).toHaveTextContent(/bucket has no public endpoint/),
    );
    expect(
      within(page).getByRole("link", { name: "Open object storage" }),
    ).toHaveAttribute("href", "/dashboard/registry/storage");
    await user.click(control(page));
    expect(
      await screen.findByRole("option", { name: "Redirect to storage" }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(
      screen.getByRole("option", { name: "Proxy through Kurra" }),
    ).not.toHaveAttribute("aria-disabled", "true");
  });

  it("closes Redirect when the tenant has no storage yet", async () => {
    stubRegistriesApi(world({ bucket: null }));
    const { user } = renderPage(withStorage, { new: "npm" });
    const page = await formPage("Add mirror");
    await waitFor(() =>
      expect(page).toHaveTextContent(/no object storage yet/),
    );
    await user.click(control(page));
    expect(
      await screen.findByRole("option", { name: "Redirect to storage" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("shows the capability's warnings under the control", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { new: "docker" });
    const page = await formPage("Add mirror");
    await waitFor(() =>
      expect(page).toHaveTextContent(
        "Clients must reach the storage endpoint for layers.",
      ),
    );
  });

  describe("on edit", () => {
    const withMode = (settings: Record<string, unknown>) =>
      world({
        registries: [
          reg({
            id: "hub",
            ecosystem: "docker",
            display_name: "Docker Hub",
            slug: "hub",
            upstream_url: "https://registry-1.docker.io",
            settings,
          }),
          reg({
            id: "npmjs",
            display_name: "Public npm",
            slug: "npmjs",
            upstream_url: "https://registry.npmjs.org",
          }),
          reg({
            id: "alp",
            ecosystem: "apk",
            display_name: "Alpine",
            slug: "alpine",
            upstream_url: "https://dl-cdn.alpinelinux.org",
          }),
        ],
      });
    const patch = (fn: ReturnType<typeof stubRegistriesApi>, id: string) =>
      calls(fn, "PATCH", `/api/v1/tenants/t1/registries/${id}`);

    it("removes the key when the mode goes back to inherit, keeping the other settings", async () => {
      const fn = stubRegistriesApi(
        withMode({ delivery_mode: "redirect", blob_fetch_mode: "cache_first" }),
      );
      const { user } = renderPage(admin, { edit: "hub" });
      const page = await formPage("Edit Docker Hub");
      expect(control(page)).toHaveTextContent("Redirect to storage");
      await user.click(control(page));
      await user.click(
        await screen.findByRole("option", { name: /^Inherit from tenant/ }),
      );
      await user.click(
        within(page).getByRole("button", { name: "Save changes" }),
      );
      await waitFor(() =>
        expect(patch(fn, "hub")).toEqual([
          { settings: { blob_fetch_mode: "cache_first" } },
        ]),
      );
    });

    it("sets redirect on a registry that inherits, on the Edit page even for a five-control form", async () => {
      const fn = stubRegistriesApi(withMode({}));
      const { user } = renderPage(admin, { edit: "npmjs" });
      const dialog = await formPage("Edit Public npm");
      await user.click(control(dialog));
      await user.click(
        await screen.findByRole("option", { name: "Redirect to storage" }),
      );
      await user.click(
        within(dialog).getByRole("button", { name: "Save changes" }),
      );
      await waitFor(() =>
        expect(patch(fn, "npmjs")).toEqual([
          { settings: { delivery_mode: "redirect" } },
        ]),
      );
    });

    it("keeps the control unavailable on a proxy-only registry and never sends it", async () => {
      const fn = stubRegistriesApi(withMode({}));
      const { user } = renderPage(admin, { edit: "alp" });
      const dialog = await formPage("Edit Alpine");
      expect(control(dialog)).toBeDisabled();
      expect(dialog).toHaveTextContent(/always streams through Kurra/);
      const name = within(dialog).getByLabelText(/^Name/);
      await user.clear(name);
      await user.type(name, "Alpine edge");
      await user.click(
        within(dialog).getByRole("button", { name: "Save changes" }),
      );
      await waitFor(() =>
        expect(patch(fn, "alp")).toEqual([{ display_name: "Alpine edge" }]),
      );
    });

    it("puts the server's refusal of settings.delivery_mode on its control", async () => {
      stubRegistriesApi(
        world({
          patchError: () =>
            failure(422, "validation_error", "settings are invalid", [
              {
                field: "settings.delivery_mode",
                message:
                  "can't be redirect: the registry's clients can't follow it",
              },
            ]),
        }),
      );
      const { user } = renderPage(admin, { edit: "deb" });
      const dialog = await editPage("Edit Debian");
      await user.click(control(dialog));
      await user.click(
        await screen.findByRole("option", { name: "Redirect to storage" }),
      );
      await user.click(
        within(dialog).getByRole("button", { name: "Save changes" }),
      );
      expect(
        await within(dialog).findByText(
          "can't be redirect: the registry's clients can't follow it",
        ),
      ).toBeInTheDocument();
    });
  });

  describe("in the drawer", () => {
    it("shows the mode and where it comes from", async () => {
      stubRegistriesApi(world());
      renderPage(admin, { mirror: "deb" });
      const drawer = await screen.findByRole("dialog", { name: "Debian" });
      expect(drawer).toHaveTextContent("Delivery");
      expect(drawer).toHaveTextContent("Proxy through Kurra (default)");
    });

    it("says what happens instead, and why, when redirect can't be used", async () => {
      stubRegistriesApi(
        world({
          registries: [
            reg({
              id: "npmjs",
              display_name: "Public npm",
              slug: "npmjs",
              upstream_url: "https://registry.npmjs.org",
              delivery: {
                mode: "redirect",
                source: "tenant",
                effective: "proxy",
                reason: "This tenant's storage can't create presigned URLs.",
              },
              warnings: [
                "Delivery mode is redirect but downloads are proxied: this tenant's storage can't create presigned URLs.",
              ],
            }),
          ],
        }),
      );
      renderPage(admin, { mirror: "npmjs" });
      const drawer = await screen.findByRole("dialog", { name: "Public npm" });
      expect(drawer).toHaveTextContent(
        "Redirect to storage (inherited from the tenant)",
      );
      expect(drawer).toHaveTextContent(
        "Downloads stream through Kurra now. This tenant's storage can't create presigned URLs.",
      );
      expect(drawer).toHaveTextContent(
        "Delivery mode is redirect but downloads are proxied",
      );
    });
  });
});

describe("Mirrors: no object storage", () => {
  it("warns that nothing can be fetched, with a link for someone who can change storage", async () => {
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

  it("tells everyone else to ask an admin, with no link", async () => {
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

  it("says nothing while the tenant has storage", async () => {
    stubRegistriesApi(world());
    renderPage({
      ...admin,
      permissions: [...admin.permissions, "bucket:read"],
    });
    await screen.findByText("Docker Hub");
    expect(screen.queryByText("No object storage is configured")).toBeNull();
  });
});

describe("Mirrors: detail drawer", () => {
  it("points clients at the deployment's public base URL, in the drawer and its install snippet", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage();
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    expect(window.location.origin).not.toBe("https://kurra.example.com");
    await user.click(within(t).getByText("Public npm"));
    const drawer = await screen.findByRole("dialog", { name: "Public npm" });
    await waitFor(() =>
      expect(drawer).toHaveTextContent("https://kurra.example.com/npm/npmjs/"),
    );
    expect(drawer.textContent).not.toContain(window.location.origin);
  });

  it("reaches a hostname-addressed mirror over http when the deployment's base URL is plain http", async () => {
    stubRegistriesApi(
      world({
        discovery: {
          base_url: "http://localhost:8080",
          registry_base_domain: "registry.test",
          registry_hostname_verify: "cname",
          registry_scheme: "http",
          homebrew_metadata: true,
        },
      }),
    );
    const { user } = renderPage();
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    await user.click(within(t).getByText("Docker Hub"));
    const drawer = await screen.findByRole("dialog", { name: "Docker Hub" });
    await waitFor(() =>
      expect(drawer).toHaveTextContent("http://hub.registry.test"),
    );
  });

  it("opens from a row and shows how clients reach it, where it pulls from and the credential", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage();
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    await user.click(within(t).getByText("Docker Hub"));
    const drawer = await screen.findByRole("dialog", { name: "Docker Hub" });
    expect(drawer).toHaveTextContent("https://hub.registry.test");
    expect(drawer).toHaveTextContent("registry-1.docker.io");
    await waitFor(() =>
      expect(drawer).toHaveTextContent("hub-login (Basic, ci-bot)"),
    );
    expect(drawer).toHaveTextContent("Restorable for 30 days after removal");
    expect(drawer).toHaveTextContent(
      "You can't change it, and Kurra never reuses it.",
    );
    expect(drawer.querySelector('[data-slot="timestamp"]')).not.toBeNull();
    expect(
      within(drawer).getByRole("link", { name: "Manage upstream credential" }),
    ).toHaveAttribute("href", "/dashboard/registry/credentials?credential=cr1");
    // The snippet points a client at the mirror, with a placeholder, never a token.
    expect(
      within(drawer).getByRole("tab", { name: "Configure" }),
    ).toBeInTheDocument();
    expect(drawer.textContent).toMatch(/docker login hub\.registry\.test/);
    // The registry is read once, from the list: no per-id fetch.
    expect(urls(fn).some((u) => u.endsWith("/registries/hub"))).toBe(false);
  });

  it("says a mirror has no credential and that Kurra then asks anonymously", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { mirror: "deb" });
    const drawer = await screen.findByRole("dialog", { name: "Debian" });
    expect(drawer).toHaveTextContent("No upstream credential is set");
    expect(drawer).toHaveTextContent("https://deb.debian.org/debian");
    expect(drawer).toHaveTextContent("/apt/debian/");
  });

  it("recommends a credential when the server says one is recommended", async () => {
    stubRegistriesApi(
      world({
        registries: [
          reg({
            id: "hub",
            ecosystem: "docker",
            display_name: "Docker Hub",
            slug: "hub",
            upstream_url: "https://registry-1.docker.io",
            credential_recommended: true,
          }),
        ],
      }),
    );
    renderPage(admin, { mirror: "hub" });
    const drawer = await screen.findByRole("dialog", { name: "Docker Hub" });
    expect(drawer).toHaveTextContent("A credential is recommended");
    expect(drawer).not.toHaveTextContent("No upstream credential is set");
  });

  it("shows the warnings the server computed", async () => {
    stubRegistriesApi(
      world({
        registries: [
          reg({
            id: "hub",
            ecosystem: "docker",
            display_name: "Docker Hub",
            slug: "hub",
            upstream_url: "https://registry-1.docker.io",
            warnings: ["Pulls from Docker Hub are anonymous"],
          }),
        ],
      }),
    );
    renderPage(admin, { mirror: "hub" });
    const drawer = await screen.findByRole("dialog", { name: "Docker Hub" });
    expect(
      await within(drawer).findByText("Needs attention"),
    ).toBeInTheDocument();
  });

  it("explains a removed mirror, offers Restore, and a purged one only says it is gone", async () => {
    stubRegistriesApi(world());
    const first = renderPage(admin, { mirror: "old", state: "removed" });
    const drawer = await screen.findByRole("dialog", { name: "Old index" });
    expect(drawer).toHaveTextContent("removed and no longer serves clients");
    expect(drawer).toHaveTextContent("28 more days");
    expect(
      within(drawer).getAllByRole("button", { name: "Restore mirror" }).length,
    ).toBeGreaterThan(0);
    first.unmount();

    stubRegistriesApi(world());
    renderPage(admin, { mirror: "gone", state: "purged" });
    const purged = await screen.findByRole("dialog", { name: "Gone crates" });
    expect(purged).toHaveTextContent("was purged");
    expect(
      within(purged).queryByRole("button", { name: "Restore mirror" }),
    ).toBeNull();
  });

  it("tells a stale link its mirror no longer exists", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { mirror: "gone-for-good" });
    expect(
      await screen.findByText("Couldn't find that mirror"),
    ).toBeInTheDocument();
  });
});

describe("Mirrors: client IP ranges in the drawer", () => {
  it("lists the ranges and leaves changing them to the Edit page", async () => {
    stubRegistriesApi(
      world({ allowlist: [{ cidr: "10.0.0.0/8", upstream_id: "deb" }] }),
    );
    renderPage(admin, { mirror: "deb" });
    const drawer = await screen.findByRole("dialog", { name: "Debian" });
    const list = await within(drawer).findByRole("list", {
      name: "Client IP ranges",
    });
    expect(list).toHaveTextContent("10.0.0.0/8");
    expect(within(drawer).queryByLabelText(/^CIDR range/)).toBeNull();
    expect(
      within(drawer).queryByRole("button", { name: "Add range" }),
    ).toBeNull();
    expect(
      within(drawer).queryByRole("button", { name: "Remove 10.0.0.0/8" }),
    ).toBeNull();
  });

  it("is left out without the license, and asks for nothing", async () => {
    const fn = stubRegistriesApi(
      world({ entitlements: { advanced_rbac: false }, allowlist: [] }),
    );
    renderPage(admin, { mirror: "deb" });
    const drawer = await screen.findByRole("dialog", { name: "Debian" });
    await within(drawer).findByText("Connect a client");
    expect(within(drawer).queryByText("Client IP ranges")).toBeNull();
    expect(urls(fn).some((u) => u.includes("/access/allowlist"))).toBe(false);
  });

  it("is left out on a deployment without the routes, and says what is needed without upstream_access:write", async () => {
    stubRegistriesApi(world({ allowlistStatus: 404 }));
    const first = renderPage(admin, { mirror: "deb" });
    const drawer = await screen.findByRole("dialog", { name: "Debian" });
    await within(drawer).findByText("Connect a client");
    await waitFor(() =>
      expect(within(drawer).queryByText("Client IP ranges")).toBeNull(),
    );
    first.unmount();

    const fn = stubRegistriesApi(world());
    renderPage(
      {
        ...admin,
        permissions: [
          "registries:read",
          "credentials:read",
          "entitlements:read",
        ],
      },
      { mirror: "deb" },
    );
    const plain = await screen.findByRole("dialog", { name: "Debian" });
    expect(
      await within(plain).findByText(/Managing client IP ranges requires the/),
    ).toBeInTheDocument();
    expect(urls(fn).some((u) => u.includes("/access/allowlist"))).toBe(false);
  });
});

describe("Mirrors: client IP ranges on the Edit page", () => {
  it("lists the ranges, adds one and removes one", async () => {
    const fn = stubRegistriesApi(
      world({ allowlist: [{ cidr: "10.0.0.0/8", upstream_id: "deb" }] }),
    );
    const { user } = renderPage(admin, { edit: "deb" });
    const section = await screen.findByRole("region", {
      name: "Client IP ranges",
    });
    const list = await within(section).findByRole("list", {
      name: "Client IP ranges",
    });
    expect(list).toHaveTextContent("10.0.0.0/8");
    // Adding is a dialog, opened from the button at the section's heading.
    await user.click(
      within(section).getByRole("button", { name: "Add range" }),
    );
    const dialog = await screen.findByRole("dialog", {
      name: "Add a client IP range",
    });
    await user.type(
      within(dialog).getByLabelText(/^CIDR range/),
      "192.168.0.0/16",
    );
    await user.click(within(dialog).getByRole("button", { name: "Add range" }));
    await waitFor(() =>
      expect(
        calls(fn, "POST", "/api/v1/tenants/t1/registries/deb/access/allowlist"),
      ).toEqual([{ cidr: "192.168.0.0/16" }]),
    );
    expect(await screen.findByText("Added 192.168.0.0/16")).toBeInTheDocument();
    await user.click(
      await within(section).findByRole("button", {
        name: "Remove 10.0.0.0/8",
      }),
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

  it("warns that the first range turns the restriction on, and rejects a malformed range", async () => {
    const fn = stubRegistriesApi(world({ allowlist: [] }));
    const { user } = renderPage(admin, { edit: "deb" });
    const section = await screen.findByRole("region", {
      name: "Client IP ranges",
    });
    expect(
      await within(section).findByText(/No ranges yet/),
    ).toBeInTheDocument();
    await user.click(
      within(section).getByRole("button", { name: "Add range" }),
    );
    const dialog = await screen.findByRole("dialog", {
      name: "Add a client IP range",
    });
    expect(
      within(dialog).getByText(/lock out your own address/),
    ).toBeInTheDocument();
    await user.type(within(dialog).getByLabelText(/^CIDR range/), "not-a-cidr");
    await user.click(within(dialog).getByRole("button", { name: "Add range" }));
    expect(
      (
        await within(dialog).findAllByText(
          "Enter a range in CIDR notation, for example 10.0.0.0/8.",
        )
      ).length,
    ).toBeGreaterThan(0);
    expect(
      calls(fn, "POST", "/api/v1/tenants/t1/registries/deb/access/allowlist"),
    ).toEqual([]);
  });

  it("is left out without the license", async () => {
    const fn = stubRegistriesApi(
      world({ entitlements: { advanced_rbac: false }, allowlist: [] }),
    );
    renderPage(admin, { edit: "deb" });
    await screen.findByRole("region", { name: "Signing keys" });
    expect(
      screen.queryByRole("region", { name: "Client IP ranges" }),
    ).toBeNull();
    expect(urls(fn).some((u) => u.includes("/access/allowlist"))).toBe(false);
  });
});

describe("Mirrors: hostname-addressed registries", () => {
  const hostnameField = (page: HTMLElement) =>
    within(page).findByLabelText(/^Platform hostname/);

  it("shows the real address, with the base domain beside the field, before anything is submitted", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "docker" });
    const page = await formPage("Add mirror");
    expect(
      await within(page).findByText(".registry.example.com"),
    ).toBeInTheDocument();
    expect(
      within(page).getByText(/https:\/\/<hostname>\.registry\.example\.com/),
    ).toBeInTheDocument();
    await user.type(await hostnameField(page), "team-a");
    expect(
      within(page).getByText(/https:\/\/team-a\.registry\.example\.com/),
    ).toBeInTheDocument();
  });

  it("prefixes a path registry's slug with the deployment's public base URL, not the console's own origin", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "npm" });
    const page = await formPage("Add mirror");
    expect(
      await within(page).findByText("https://kurra.example.com/npm/"),
    ).toBeInTheDocument();
    expect(window.location.origin).not.toBe("https://kurra.example.com");
    expect(
      page.querySelector('[data-slot="affix-input-trailing"]'),
    ).toHaveTextContent("/");
    await user.type(within(page).getByLabelText(/^Slug/), "corp");
    expect(
      within(page).getByText(
        /Clients use https:\/\/kurra\.example\.com\/npm\/corp\//,
      ),
    ).toBeInTheDocument();
  });

  it("uses the scheme and base domain the deployment reports", async () => {
    stubRegistriesApi(
      world({
        discovery: {
          base_url: "http://localhost:8080",
          registry_base_domain: "local.kurra.dev",
          registry_hostname_verify: "cname",
          registry_scheme: "http",
          homebrew_metadata: true,
        },
      }),
    );
    const { user } = renderPage(admin, { new: "docker" });
    const page = await formPage("Add mirror");
    await user.type(await hostnameField(page), "team-a");
    expect(
      await within(page).findByText(/http:\/\/team-a\.local\.kurra\.dev/),
    ).toBeInTheDocument();
  });

  it.each([
    ["a dot", "team.a", /one DNS label, so it can't contain a dot/],
    ["an uppercase letter", "Team", /one DNS label, so it can't contain a dot/],
    ["a leading hyphen", "-team", /can't start or end with a hyphen/],
    ["a trailing hyphen", "team-", /can't start or end with a hyphen/],
    ["an xn-- prefix", "xn--team", /can't start with xn--/],
    ["hyphens in positions 3 and 4", "ab--cd", /third and fourth positions/],
    ["a reserved label", "registry", /Kurra reserves that hostname/],
    ["more than 63 characters", "a".repeat(64), /63 characters or fewer/],
  ])(
    "refuses a hostname with %s on the form, naming the rule",
    async (_what, value, message) => {
      const fn = stubRegistriesApi(world());
      const { user } = renderPage(admin, { new: "docker" });
      const page = await formPage("Add mirror");
      const input = await hostnameField(page);
      await user.click(input);
      await user.paste(value);
      await user.tab();
      expect(await within(page).findByText(message)).toBeInTheDocument();
      expect(input).toHaveAttribute("aria-invalid", "true");
      expect(calls(fn, "POST", "/api/v1/tenants/t1/registries")).toEqual([]);
    },
  );

  it("says so before submitting when the deployment has no base domain", async () => {
    const fn = stubRegistriesApi(
      world({
        discovery: {
          base_url: "https://kurra.example.com",
          registry_base_domain: "",
          registry_hostname_verify: "cname",
          registry_scheme: "https",
          homebrew_metadata: true,
        },
      }),
    );
    const { user } = renderPage(admin, { new: "docker" });
    const page = await formPage("Add mirror");
    expect(
      await within(page).findByText(/An operator sets one with/),
    ).toBeInTheDocument();
    const add = within(page).getByRole("button", { name: "Add mirror" });
    expect(add).toHaveAttribute("aria-disabled", "true");
    await user.click(add);
    expect(calls(fn, "POST", "/api/v1/tenants/t1/registries")).toEqual([]);

    await user.click(
      within(page).getByRole("combobox", { name: /^Ecosystem/ }),
    );
    expect(
      await screen.findByRole("option", {
        name: "Docker (needs a registry base domain)",
      }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByRole("option", { name: "npm" })).not.toHaveAttribute(
      "aria-disabled",
      "true",
    );
  });

  it("switches the field and its address between path and hostname addressing, keeping what was typed", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "npm" });
    const page = await formPage("Add mirror");
    await user.type(within(page).getByLabelText(/^Slug/), "shared");
    expect(
      await within(page).findByText(
        /Clients use https:\/\/kurra\.example\.com\/npm\/shared\//,
      ),
    ).toBeInTheDocument();
    expect(within(page).queryByText(".registry.example.com")).toBeNull();

    await user.click(
      within(page).getByRole("combobox", { name: /^Ecosystem/ }),
    );
    await user.click(await screen.findByRole("option", { name: "Docker" }));
    expect(await hostnameField(page)).toHaveValue("shared");
    expect(
      await within(page).findByText(".registry.example.com"),
    ).toBeInTheDocument();
    expect(
      within(page).getByText(/https:\/\/shared\.registry\.example\.com/),
    ).toBeInTheDocument();

    await user.click(
      within(page).getByRole("combobox", { name: /^Ecosystem/ }),
    );
    await user.click(await screen.findByRole("option", { name: "npm" }));
    expect(within(page).getByLabelText(/^Slug/)).toHaveValue("shared");
    expect(within(page).queryByText(".registry.example.com")).toBeNull();
  });

  it("shows the hostname read-only on the Edit form, with Copy and a way to manage the registry's hostnames", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { edit: "hub" });
    const page = await formPage("Edit Docker Hub");
    const hostname = within(page).getByLabelText(/^Hostname/);
    expect(hostname).toHaveValue("hub.registry.test");
    expect(hostname).toHaveAttribute("readonly");
    expect(
      within(page).getByRole("button", { name: /^Copy/ }),
    ).toBeInTheDocument();
    expect(
      within(page).getByRole("button", { name: "Manage hostnames" }),
    ).toBeInTheDocument();
    expect(
      within(page).getByText(/other hostnames keep working/i),
    ).toBeInTheDocument();
  });

  it("shows no hostname on the Edit form of a path-addressed registry", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { edit: "deb" });
    const page = await formPage("Edit Debian");
    expect(within(page).queryByLabelText(/^Hostname/)).toBeNull();
  });
});

describe("Mirrors: custom hostnames", () => {
  const customField = (page: HTMLElement) =>
    within(page).findByLabelText(/^Custom hostname/);
  const upstream = (page: HTMLElement) =>
    within(page).getByLabelText(/^Upstream URL/);
  const add = (page: HTMLElement) =>
    within(page).getByRole("button", { name: "Add mirror" });

  it("offers a custom hostname to a hostname-addressed registry, and not to a path-addressed one", async () => {
    stubRegistriesApi(world());
    const first = renderPage(admin, { new: "docker" });
    const page = await formPage("Add mirror");
    expect(await customField(page)).toBeInTheDocument();
    expect(page).toHaveTextContent(
      "Optional. A name such as docker.example.com",
    );
    first.unmount();

    renderPage(admin, { new: "npm" });
    const npm = await formPage("Add mirror");
    await within(npm).findByLabelText(/^Slug/);
    expect(within(npm).queryByLabelText(/^Custom hostname/)).toBeNull();
  });

  it("shows the DNS records to add for a name on the organisation's own domain, aimed at the platform hostname made from it", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "docker" });
    const page = await formPage("Add mirror");
    await user.type(await customField(page), "Docker.Acme.com");
    expect(
      await within(page).findByText("Add these DNS records first"),
    ).toBeInTheDocument();
    expect(page).toHaveTextContent(
      "docker.acme.com CNAME docker-acme-com.registry.example.com",
    );
    await waitFor(() =>
      expect(page).toHaveTextContent(
        "_kurra-challenge.docker.acme.com TXT kurra-verify=t1token",
      ),
    );
    expect(page).toHaveTextContent("It must already resolve to Kurra");

    // A platform hostname typed by the person is the target instead.
    await user.type(within(page).getByLabelText(/^Platform hostname/), "hub");
    expect(page).toHaveTextContent(
      "docker.acme.com CNAME hub.registry.example.com",
    );
  });

  it("shows no record for a name under the base domain, or where the deployment does not verify", async () => {
    stubRegistriesApi(world());
    const first = renderPage(admin, { new: "docker" });
    let page = await formPage("Add mirror");
    await first.user.type(await customField(page), "acme.registry.example.com");
    expect(page).toHaveTextContent("so nothing else needs setting up");
    expect(within(page).queryByText("Add these DNS records first")).toBeNull();
    first.unmount();

    stubRegistriesApi(
      world({
        discovery: {
          base_url: "https://kurra.example.com",
          registry_base_domain: "registry.example.com",
          registry_hostname_verify: "off",
          registry_scheme: "https",
          homebrew_metadata: true,
        },
      }),
    );
    const second = renderPage(admin, { new: "docker" });
    page = await formPage("Add mirror");
    await second.user.type(await customField(page), "docker.acme.com");
    expect(within(page).queryByText("Add these DNS records first")).toBeNull();
  });

  it("makes the platform hostname optional beside a custom one, and sends the hostname without a slug", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "docker" });
    const page = await formPage("Add mirror");
    await user.type(await customField(page), "Docker.Acme.com");
    await user.type(upstream(page), "https://registry-1.docker.io");
    await user.click(add(page));
    await waitFor(() =>
      expect(calls(fn, "POST", "/api/v1/tenants/t1/registries")).toEqual([
        {
          ecosystem: "docker",
          kind: "mirror",
          hostname: "docker.acme.com",
          upstream_url: "https://registry-1.docker.io",
        },
      ]),
    );
  });

  it("sends the platform hostname too when the person typed one", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "docker" });
    const page = await formPage("Add mirror");
    await user.type(await customField(page), "docker.acme.com");
    await user.type(within(page).getByLabelText(/^Platform hostname/), "hub2");
    await user.type(upstream(page), "https://registry-1.docker.io");
    await user.click(add(page));
    await waitFor(() =>
      expect(
        calls(fn, "POST", "/api/v1/tenants/t1/registries")[0],
      ).toMatchObject({ slug: "hub2", hostname: "docker.acme.com" }),
    );
  });

  it("still wants a platform hostname when there is no custom one", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "docker" });
    const page = await formPage("Add mirror");
    await user.type(upstream(page), "https://registry-1.docker.io");
    await user.click(add(page));
    expect(
      await within(page).findByText("Enter a hostname."),
    ).toBeInTheDocument();
    expect(calls(fn, "POST", "/api/v1/tenants/t1/registries")).toEqual([]);
  });

  it("holds a custom hostname to the rules before anything is sent", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { new: "docker" });
    const page = await formPage("Add mirror");
    const input = await customField(page);
    await user.type(input, "docker");
    await user.type(upstream(page), "https://registry-1.docker.io");
    await user.click(add(page));
    expect(
      await within(page).findByText(
        /Enter a full hostname, such as docker\.example\.com/,
      ),
    ).toBeInTheDocument();
    expect(input).toHaveAttribute("aria-invalid", "true");
    expect(calls(fn, "POST", "/api/v1/tenants/t1/registries")).toEqual([]);
  });

  it("shows the server's refusal on the custom hostname field, in its own words", async () => {
    stubRegistriesApi(
      world({
        postError: () =>
          failure(422, "validation_error", "hostname is not verified", [
            {
              field: "hostname",
              message:
                "is not verified: the name has no CNAME record: add a DNS record docker.acme.com CNAME hub.registry.example.com, then retry",
            },
          ]),
      }),
    );
    const { user } = renderPage(admin, { new: "docker" });
    const page = await formPage("Add mirror");
    await user.type(await customField(page), "docker.acme.com");
    await user.type(upstream(page), "https://registry-1.docker.io");
    await user.click(add(page));
    const field = await customField(page);
    await waitFor(() => expect(field).toHaveAttribute("aria-invalid", "true"));
    expect(
      within(page).getByText(
        /docker\.acme\.com CNAME hub\.registry\.example\.com/,
      ),
    ).toBeInTheDocument();
  });

  it("opens the registry's hostnames from its Edit form", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage(admin, { edit: "hub" });
    const page = await formPage("Edit Docker Hub");
    await user.click(
      within(page).getByRole("button", { name: "Manage hostnames" }),
    );
    const drawer = await screen.findByRole("dialog", {
      name: "Hostnames of Docker Hub",
    });
    expect(drawer).toHaveTextContent("hub.registry.test");
    expect(drawer).toHaveTextContent("Primary");
    expect(drawer).toHaveTextContent("Platform");
  });
});

describe("Mirrors: edit", () => {
  it("changes only what changed: the name and detaching the credential", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { edit: "hub" });
    const dialog = await formPage("Edit Docker Hub");
    await waitFor(() =>
      expect(
        within(dialog).getByRole("combobox", { name: /^Upstream credential/ }),
      ).not.toHaveAttribute("aria-disabled", "true"),
    );
    const name = within(dialog).getByLabelText(/^Name/);
    await user.clear(name);
    await user.type(name, "Hub (prod)");
    await user.click(
      within(dialog).getByRole("combobox", { name: /^Upstream credential/ }),
    );
    await user.click(
      await screen.findByRole("option", { name: "None (anonymous)" }),
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(calls(fn, "PATCH", "/api/v1/tenants/t1/registries/hub")).toEqual([
        { display_name: "Hub (prod)", upstream_credential_id: "" },
      ]),
    );
    expect(await screen.findByText("Saved Hub (prod)")).toBeInTheDocument();
  });

  it("edits the retention and an ecosystem setting, replacing the settings object whole", async () => {
    const fn = stubRegistriesApi(
      world({
        registries: [
          reg({
            id: "tf",
            ecosystem: "terraform",
            display_name: "Terraform",
            slug: "tf",
            upstream_url: "https://registry.terraform.io",
            settings: {
              module_passthrough: "allow",
              delivery_mode: "proxy",
            },
          }),
        ],
      }),
    );
    const { user } = renderPage(admin, { edit: "tf" });
    const dialog = await formPage("Edit Terraform");
    const days = within(dialog).getByLabelText(/^Retention/);
    await user.clear(days);
    await user.type(days, "90");
    await user.click(
      within(dialog).getByRole("combobox", {
        name: /^Module sources Kurra can't cache/,
      }),
    );
    await user.click(await screen.findByRole("option", { name: "Refuse it" }));
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(calls(fn, "PATCH", "/api/v1/tenants/t1/registries/tf")).toEqual([
        {
          retention_days: 90,
          settings: { module_passthrough: "block", delivery_mode: "proxy" },
        },
      ]),
    );
  });

  it("offers Cache first as a Docker mirror's only fetch mode, the retired Direct no longer", async () => {
    stubRegistriesApi(
      world({
        registries: [
          reg({
            id: "hub",
            ecosystem: "docker",
            display_name: "Docker Hub",
            slug: "hub",
            upstream_url: "https://registry-1.docker.io",
          }),
        ],
      }),
    );
    const { user } = renderPage(admin, { edit: "hub" });
    const dialog = await formPage("Edit Docker Hub");
    await user.click(
      within(dialog).getByRole("combobox", { name: /^Fetch mode/ }),
    );
    const options = await screen.findAllByRole("option");
    expect(options.map((o) => o.textContent)).toEqual(["Cache first"]);
    expect(
      within(dialog).getByText(/checked against policy before it is served/),
    ).toBeInTheDocument();
  });

  it("offers no identity fields and starts with Save unavailable", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { edit: "deb" });
    const dialog = await editPage("Edit Debian");
    expect(within(dialog).queryByLabelText(/^Slug/)).toBeNull();
    expect(within(dialog).queryByLabelText(/^Ecosystem/)).toBeNull();
    expect(
      within(dialog).getByRole("button", { name: "Save changes" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("puts the server's refusal of the new upstream on its field", async () => {
    stubRegistriesApi(
      world({
        patchError: () =>
          failure(422, "validation_error", "upstream_url", [
            {
              field: "upstream_url",
              message:
                "must be a public, resolvable host: not loopback, link-local, or a private address",
            },
          ]),
      }),
    );
    const { user } = renderPage(admin, { edit: "deb" });
    const dialog = await editPage("Edit Debian");
    const url = within(dialog).getByLabelText(/^Upstream URL/);
    await user.clear(url);
    await user.type(url, "http://10.1.1.1/debian");
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    expect(
      await within(dialog).findByText(/can only reach public addresses/),
    ).toBeInTheDocument();
  });

  it("validates before sending", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { edit: "deb" });
    const dialog = await editPage("Edit Debian");
    const name = within(dialog).getByLabelText(/^Name/);
    await user.clear(name);
    await user.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    expect(
      await within(dialog).findByText("Enter a name."),
    ).toBeInTheDocument();
    expect(calls(fn, "PATCH", "/api/v1/tenants/t1/registries/deb")).toEqual([]);
  });

  it("shows its credential's upstream rate limit in the details panel", async () => {
    const [login, ...rest] = CREDS;
    stubRegistriesApi(
      world({
        credentials: [
          {
            ...login!,
            upstream_rate_limit: { requests_per_second: 5, burst: 10 },
          },
          ...rest,
        ],
      }),
    );
    renderPage(admin, { mirror: "hub" });
    const drawer = await screen.findByRole("dialog", { name: "Docker Hub" });
    await waitFor(() =>
      expect(drawer).toHaveTextContent(
        "5 requests per second, up to 10 at once, set on the credential hub-login",
      ),
    );
  });
});

describe("Mirrors: remove, restore and purge", () => {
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

  it("removes softly: asks for the name, states the restore window and the slug, and removes", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage();
    await openMenu(user, "Docker Hub", "Remove mirror");
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent("Docker Hub");
    expect(dialog).toHaveTextContent("restore it for 30 days");
    expect(dialog).toHaveTextContent("slug hub stays taken");
    expect(dialog).toHaveTextContent("https://hub.registry.test");
    expect(dialog).not.toHaveTextContent("Matches");
    const confirm = within(dialog).getByRole("button", {
      name: "Remove mirror",
    });
    expect(confirm).toHaveAttribute("aria-disabled", "true");
    await user.type(within(dialog).getByRole("textbox"), "Docker Hub");
    await user.click(
      within(dialog).getByRole("button", { name: "Remove mirror" }),
    );
    await waitFor(() =>
      expect(
        fn.mock.calls.some(
          ([u, i]) =>
            new URL(String(u), "http://x").pathname ===
              "/api/v1/tenants/t1/registries/hub" &&
            (i as RequestInit).method === "DELETE",
        ),
      ).toBe(true),
    );
    expect(
      await screen.findByText(
        "Removed Docker Hub. You can restore it for 30 days.",
      ),
    ).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText("Docker Hub")).toBeNull());
  });

  it("keeps the dialog open and shows the server's failure", async () => {
    stubRegistriesApi(world({ removeStatus: 500 }));
    const { user } = renderPage();
    await openMenu(user, "Debian", "Remove mirror");
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByRole("textbox"), "Debian");
    await user.click(
      within(dialog).getByRole("button", { name: "Remove mirror" }),
    );
    expect(
      await within(dialog).findByText(/Couldn't remove Debian/),
    ).toBeInTheDocument();
  });

  it("closes the drawer after removing the open mirror", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage(admin, { mirror: "deb" });
    const drawer = await screen.findByRole("dialog", { name: "Debian" });
    await user.click(
      within(drawer).getByRole("button", { name: "Remove mirror" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByRole("textbox"), "Debian");
    await user.click(
      within(dialog).getByRole("button", { name: "Remove mirror" }),
    );
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(
      await screen.findByText(
        "Removed Debian. You can restore it for 30 days.",
      ),
    ).toBeInTheDocument();
  });

  it("restores a removed mirror from its row", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { state: "removed" });
    await openMenu(user, "Old index", "Restore mirror");
    await waitFor(() =>
      expect(
        fn.mock.calls.some(
          ([u, i]) =>
            String(u).endsWith("/registries/old/restore") &&
            (i as RequestInit).method === "POST",
        ),
      ).toBe(true),
    );
    expect(await screen.findByText("Restored Old index")).toBeInTheDocument();
  });

  it("says so when the retention ended before the restore", async () => {
    stubRegistriesApi(
      world({
        restoreError: () =>
          failure(
            409,
            "conflict",
            "the retention period for this registry has ended; it can no longer be restored",
          ),
      }),
    );
    const { user } = renderPage(admin, { mirror: "old", state: "removed" });
    const drawer = await screen.findByRole("dialog", { name: "Old index" });
    await user.click(
      within(drawer).getAllByRole("button", { name: "Restore mirror" })[0]!,
    );
    expect(
      await screen.findByText(
        /Retention has ended, so this registry can't be restored/,
      ),
    ).toBeInTheDocument();
  });

  it("purges a removed mirror after a typed confirmation, and needs registries:hard_delete", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(admin, { state: "removed" });
    await openMenu(user, "Old index", "Purge content");
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent("You can't undo this.");
    expect(dialog).toHaveTextContent("slug old-index stays taken");
    await user.type(within(dialog).getByRole("textbox"), "Old index");
    await user.click(
      within(dialog).getByRole("button", { name: "Purge content" }),
    );
    await waitFor(() =>
      expect(
        fn.mock.calls.some(
          ([u, i]) =>
            String(u).endsWith("/registries/old/purge") &&
            (i as RequestInit).method === "POST",
        ),
      ).toBe(true),
    );
    expect(await screen.findByText("Purged Old index")).toBeInTheDocument();
  });

  it("makes purge unavailable without registries:hard_delete", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage(
      { ...admin, permissions: ["registries:read", "registries:admin"] },
      { state: "removed" },
    );
    const t = await table();
    await waitFor(() =>
      expect(within(t).getAllByRole("row").length).toBeGreaterThan(1),
    );
    await user.click(
      within(rowOf(t, "Old index")).getByRole("button", {
        name: "Actions for Old index",
      }),
    );
    expect(
      await screen.findByRole("menuitem", { name: "Purge content" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("explains a storage that cannot purge by prefix", async () => {
    stubRegistriesApi(
      world({
        purgeError: () =>
          failure(501, "not_implemented", "storage cannot delete by prefix"),
      }),
    );
    const { user } = renderPage(admin, { state: "removed" });
    await openMenu(user, "Old index", "Purge content");
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByRole("textbox"), "Old index");
    await user.click(
      within(dialog).getByRole("button", { name: "Purge content" }),
    );
    expect(
      await within(dialog).findByText(
        /can't delete a registry's content, so nothing was purged/,
      ),
    ).toBeInTheDocument();
  });

  describe("purging a cache", () => {
    const openDialog = async (user: User) => {
      const drawer = await screen.findByRole("dialog", { name: "Debian" });
      await user.click(
        await within(drawer).findByRole("button", { name: "Purge cache" }),
      );
      return screen.findByRole("alertdialog");
    };

    it("asks for the name, purges and shows how many objects were deleted", async () => {
      const fn = stubRegistriesApi(world());
      const { user } = renderPage(admin, { mirror: "deb" });
      const dialog = await openDialog(user);
      expect(dialog).toHaveTextContent("You can't undo this.");
      expect(dialog).toHaveTextContent(
        "fetches each package from its upstream",
      );
      expect(
        within(dialog).getByRole("button", { name: "Purge cache" }),
      ).toHaveAttribute("aria-disabled", "true");
      await user.type(within(dialog).getByRole("textbox"), "Debian");
      await user.click(
        within(dialog).getByRole("button", { name: "Purge cache" }),
      );
      await waitFor(() =>
        expect(
          fn.mock.calls.some(
            ([u, i]) =>
              String(u).endsWith("/registries/deb/cache/purge") &&
              (i as RequestInit).method === "POST",
          ),
        ).toBe(true),
      );
      expect(
        await screen.findByText(
          "Purged the cache of Debian. 12 objects deleted.",
        ),
      ).toBeInTheDocument();
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    });

    it("explains a storage that cannot delete by prefix", async () => {
      stubRegistriesApi(
        world({
          purgeCacheError: () =>
            failure(501, "not_implemented", "storage cannot delete by prefix"),
        }),
      );
      const { user } = renderPage(admin, { mirror: "deb" });
      const dialog = await openDialog(user);
      await user.type(within(dialog).getByRole("textbox"), "Debian");
      await user.click(
        within(dialog).getByRole("button", { name: "Purge cache" }),
      );
      expect(
        await within(dialog).findByText(
          /can't delete a mirror's cache, so nothing was purged/,
        ),
      ).toBeInTheDocument();
    });

    it("is absent without registries:hard_delete", async () => {
      stubRegistriesApi(world());
      renderPage(
        { ...admin, permissions: ["registries:read", "registries:admin"] },
        { mirror: "deb" },
      );
      const drawer = await screen.findByRole("dialog", { name: "Debian" });
      await within(drawer).findByRole("button", { name: "Edit mirror" });
      expect(
        within(drawer).queryByRole("button", { name: "Purge cache" }),
      ).not.toBeInTheDocument();
    });

    it("is absent for a removed mirror", async () => {
      stubRegistriesApi(world());
      renderPage(admin, { mirror: "old", state: "removed" });
      const drawer = await screen.findByRole("dialog", { name: "Old index" });
      await within(drawer).findByText(/This mirror is removed/);
      expect(
        within(drawer).queryByRole("button", { name: "Purge cache" }),
      ).not.toBeInTheDocument();
    });
  });
});

// Under the pseudo-locale every message is accented, so English left in the page is hardcoded or concatenated.
describe("Mirrors: pseudo-locale", () => {
  // Fixture data, not copy: registry names, tenant name, credential names and the server's own warning.
  const allow = [
    /^(Public npm|Docker Hub|Debian|Old index|Gone crates|Corp npm)$/,
    /^Public npm,? /,
    /^Actions for /,
    /^hub-login/,
    /^ghcr-token/,
    /^platform-team$/,
    "Clients must reach the storage endpoint for layers.",
    // Ecosystem names, which are proper nouns.
    /^(npm|PyPI|Maven|NuGet|Go|Cargo|RubyGems|Composer|Terraform|Alpine \(apk\)|OCI \(Docker\)|Docker|Helm.*|apt|RPM|Homebrew)$/,
    // Text that components and screens outside this owner still draw in English.
    /^(Any|Wrap lines|Wrap|More actions|Warning:|Cancel|No changes to save)$/,
  ];
  const render = (me: Me, search: MirrorsSearch) =>
    renderPage(me, search, {}, "en-XA");

  it("has no untranslated text in the list", async () => {
    stubRegistriesApi(world());
    const { container } = render(admin, {});
    // The first render in this locale loads its catalog, which can outlast the default one second.
    await screen.findByRole("table", {}, { timeout: 8000 });
    await waitFor(() =>
      expect(within(container).getAllByRole("row")).toHaveLength(4),
    );
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("has no untranslated text in the empty and no-permission states", async () => {
    stubRegistriesApi(world({ registries: [] }));
    const first = render(admin, {});
    await waitFor(() =>
      expect(
        first.container.querySelector("[data-slot=empty-state]"),
      ).not.toBeNull(),
    );
    expect(untranslatedText(first.container, { allow })).toEqual([]);
    first.unmount();

    stubRegistriesApi(world());
    const second = render(nobody, {});
    await waitFor(() =>
      expect(
        second.container.querySelector("[data-slot=empty-state]"),
      ).not.toBeNull(),
    );
    expect(untranslatedText(second.container, { allow })).toEqual([]);
  });

  it("has no untranslated text in the details panel", async () => {
    stubRegistriesApi(
      world({ allowlist: [{ cidr: "10.0.0.0/8", upstream_id: "hub" }] }),
    );
    render(admin, { mirror: "hub" });
    const drawer = await screen.findByRole("dialog");
    await waitFor(() => expect(drawer).toHaveTextContent("hub-login"));
    await waitFor(() => expect(drawer).toHaveTextContent("10.0.0.0/8"));
    expect(untranslatedText(drawer, { allow })).toEqual([]);
  });

  it("has no untranslated text for a removed mirror", async () => {
    stubRegistriesApi(world());
    render(admin, { mirror: "old", state: "removed" });
    const drawer = await screen.findByRole("dialog");
    await waitFor(() => expect(drawer).toHaveTextContent("Old index"));
    expect(untranslatedText(drawer, { allow })).toEqual([]);
  });

  it("has no untranslated text in the Add dialog", async () => {
    stubRegistriesApi(world());
    render(admin, { new: "docker" });
    const page = await pseudoPage();
    expect(untranslatedText(page, { allow })).toEqual([]);
  });

  it("has no untranslated text in the Edit page", async () => {
    stubRegistriesApi(world());
    render(admin, { edit: "hub" });
    const page = await pseudoPage();
    expect(untranslatedText(page, { allow })).toEqual([]);
  });

  it("has no untranslated text in the Edit form", async () => {
    stubRegistriesApi(world());
    render(admin, { edit: "deb" });
    // The heading is accented under the pseudo-locale, so the page is found by the heading's level.
    await screen.findByRole("heading", { level: 1 });
    const form = document.querySelector<HTMLElement>('[data-slot="mirrors"]')!;
    expect(untranslatedText(form, { allow })).toEqual([]);
  });

  it("has no untranslated text in the Remove and Purge dialogs", async () => {
    stubRegistriesApi(world());
    const { user } = render(admin, { mirror: "deb" });
    const drawer = await screen.findByRole("dialog");
    await waitFor(() =>
      expect(
        drawer.querySelector('button[aria-haspopup="dialog"]'),
      ).not.toBeNull(),
    );
    // The first dialog button in the footer is Remove.
    await user.click(drawer.querySelector('button[aria-haspopup="dialog"]')!);
    const confirm = await screen.findByRole("alertdialog");
    expect(untranslatedText(confirm, { allow })).toEqual([]);
  });

  it("has no untranslated text in the Purge dialog", async () => {
    stubRegistriesApi(world());
    const { user } = render(admin, { mirror: "old", state: "removed" });
    const drawer = await screen.findByRole("dialog");
    await waitFor(() =>
      expect(
        drawer.querySelector('button[aria-haspopup="dialog"]'),
      ).not.toBeNull(),
    );
    await user.click(drawer.querySelector('button[aria-haspopup="dialog"]')!);
    const confirm = await screen.findByRole("alertdialog");
    expect(untranslatedText(confirm, { allow })).toEqual([]);
  });
});

describe("Mirrors: signing keys on the Edit page", () => {
  const key = {
    id: "k1",
    tenant_id: "t1",
    registry_id: "deb",
    key_type: "openpgp",
    label: "debian-archive",
    public_key: "",
    fingerprint: "A1B2C3D4E5F60718293A4B5C6D7E8F9012345678",
    key_id: "6D7E8F9012345678",
    algorithm: "RSA",
    bits: 4096,
    created_at_key: "2026-03-01T10:00:00Z",
    expires_at_key: null,
    added_by: "u1",
    added_at: "2026-03-01T10:00:00Z",
    revoked_at: null,
  };

  it("keeps the drawer to the mirror's own details and fetches no keys for it", async () => {
    const fn = stubRegistriesApi(world({ signingKeys: [key] }));
    renderPage(admin, { mirror: "deb" });
    const drawer = await screen.findByRole("dialog", { name: "Debian" });
    await within(drawer).findByText("Connect a client");
    expect(within(drawer).queryByText("Signing keys")).toBeNull();
    expect(within(drawer).queryByText("debian-archive")).toBeNull();
    expect(
      within(drawer).queryByRole("button", { name: "Manage signing keys" }),
    ).toBeNull();
    expect(urls(fn).some((u) => u.includes("/signing-keys"))).toBe(false);
  });

  it("lists the keys of a mirror whose upstream publishes none of its own and registers one in a dialog", async () => {
    stubRegistriesApi(world({ signingKeys: [key] }));
    const { user } = renderPage(admin, { edit: "deb" });
    const section = await screen.findByRole("region", {
      name: "Signing keys",
    });
    const table = await within(section).findByRole("table", {
      name: "Registered signing keys",
    });
    await waitFor(() => expect(table).toHaveTextContent("debian-archive"));
    // Registering is a dialog, opened from the button above the table.
    await user.click(
      within(section).getByRole("button", { name: "Register key" }),
    );
    expect(
      await screen.findByRole("dialog", { name: "Register a key" }),
    ).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await waitFor(() =>
      expect(
        screen.queryByRole("dialog", { name: "Register a key" }),
      ).toBeNull(),
    );
  });

  it("marks the key a link pointed at", async () => {
    stubRegistriesApi(world({ signingKeys: [key] }));
    renderPage(admin, { edit: "deb", key: "k1" });
    const section = await screen.findByRole("region", {
      name: "Signing keys",
    });
    expect(await within(section).findByText("Linked")).toBeInTheDocument();
  });

  it("leaves the section out for a mirror whose upstream publishes its own keys", async () => {
    stubRegistriesApi(world());
    renderPage(admin, { edit: "npmjs" });
    await screen.findByRole("heading", { level: 1, name: /Public npm/ });
    expect(screen.queryByRole("region", { name: "Signing keys" })).toBeNull();
  });
});

describe("Mirrors: mirror limit", () => {
  // Three active mirrors in the fixture.
  const limited = (max: number) =>
    world({ entitlements: { max_mirrors: max } });
  const REASON = /This tenant can have 3 mirrors, and that limit is reached/;

  it("shows how many of the limit are in use", async () => {
    stubRegistriesApi(limited(10));
    renderPage();
    expect(await screen.findByText("3 of 10 mirrors")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Add mirror" }),
    ).not.toHaveAttribute("aria-disabled", "true");
  });

  it("shows no count when the plan has no limit", async () => {
    stubRegistriesApi(limited(0));
    renderPage();
    await screen.findByText("Public npm");
    expect(screen.queryByText(/^\d+ of \d+ mirrors?$/)).toBeNull();
  });

  it("makes Add unavailable with the reason at the limit, and the permission reason wins without registries:admin", async () => {
    stubRegistriesApi(limited(3));
    const first = renderPage();
    expect(await screen.findByText("3 of 3 mirrors")).toBeInTheDocument();
    const add = screen.getByRole("button", { name: "Add mirror" });
    expect(add).toHaveAttribute("aria-disabled", "true");
    expect(add).toHaveAccessibleDescription(REASON);
    first.unmount();

    stubRegistriesApi(limited(3));
    renderPage({
      ...viewer,
      permissions: [...viewer.permissions, "entitlements:read"],
    });
    await screen.findByText("3 of 3 mirrors");
    expect(
      screen.getByRole("button", { name: "Add mirror" }),
    ).toHaveAccessibleDescription(/registries:admin/);
  });

  it("makes Restore unavailable at the limit, in the row menu and the drawer, and works under it", async () => {
    stubRegistriesApi(limited(3));
    const first = renderPage(admin, { state: "removed" });
    await screen.findByText("3 of 3 mirrors");
    const t = await table();
    await waitFor(() =>
      expect(within(t).getAllByRole("row").length).toBeGreaterThan(1),
    );
    await first.user.click(
      within(rowOf(t, "Old index")).getByRole("button", {
        name: "Actions for Old index",
      }),
    );
    const item = await screen.findByRole("menuitem", {
      name: "Restore mirror",
    });
    expect(item).toHaveAttribute("aria-disabled", "true");
    expect(item).toHaveAccessibleDescription(REASON);
    first.unmount();

    stubRegistriesApi(limited(3));
    renderPage(admin, { mirror: "old", state: "removed" });
    const drawer = await screen.findByRole("dialog", { name: "Old index" });
    await screen.findByText("3 of 3 mirrors");
    await waitFor(() =>
      expect(
        within(drawer).getByRole("button", { name: "Restore mirror" }),
      ).toHaveAttribute("aria-disabled", "true"),
    );
    expect(
      within(drawer).getByRole("button", { name: "Restore mirror" }),
    ).toHaveAccessibleDescription(REASON);
    // The banner has no Restore action of its own at the limit; it says why instead.
    expect(drawer).toHaveTextContent(REASON);
  });

  it("restores under the limit", async () => {
    const fn = stubRegistriesApi(limited(10));
    const { user } = renderPage(admin, { mirror: "old", state: "removed" });
    const drawer = await screen.findByRole("dialog", { name: "Old index" });
    await screen.findByText("3 of 10 mirrors");
    const buttons = within(drawer).getAllByRole("button", {
      name: "Restore mirror",
    });
    await user.click(buttons[buttons.length - 1]!);
    await waitFor(() =>
      expect(
        fn.mock.calls.some(([u]) =>
          String(u).endsWith("/registries/old/restore"),
        ),
      ).toBe(true),
    );
  });
});
