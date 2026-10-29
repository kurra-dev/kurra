import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { SigningKey } from "../../lib/types-registries";
import {
  AT,
  calls,
  reg,
  stubRegistriesApi,
  type RegistryWorld,
} from "../registry-common/registries-stub";
import { TenantSigningKeys } from "./tenant-signing-keys";
import type { TenantSigningKeysSearch } from "./tenant-keys-state";

const admin: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["registries:read", "registries:admin"],
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};
const reader: Me = { ...admin, permissions: ["registries:read"] };

const maven = reg({
  id: "h-maven",
  ecosystem: "maven",
  kind: "hosted",
  display_name: "Internal Maven",
});
const terraform = reg({
  id: "h-tf",
  ecosystem: "terraform",
  kind: "hosted",
  display_name: "Internal Terraform",
});
const apt = reg({ id: "m-apt", ecosystem: "apt", display_name: "Debian" });
const removed = reg({
  id: "h-old",
  ecosystem: "pypi",
  kind: "hosted",
  display_name: "Old wheels",
  state: "removed",
});

const SHARED = "DAB19C6C133BA2194EA45927CF4EC4E63970F1E1";

const key = (over: Partial<SigningKey> & { id: string }): SigningKey => ({
  tenant_id: "t1",
  registry_id: "h-maven",
  key_type: "openpgp",
  label: "release",
  public_key: "",
  fingerprint: SHARED,
  key_id: "CF4EC4E63970F1E1",
  algorithm: "RSA",
  bits: 4096,
  created_at_key: AT,
  expires_at_key: null,
  added_by: "u1",
  added_at: AT,
  revoked_at: null,
  ...over,
});

const world = (over: Partial<RegistryWorld> = {}): RegistryWorld => ({
  registries: [maven, terraform, apt, removed],
  ...over,
});

function renderScreen(
  w: RegistryWorld,
  props: {
    me?: Me;
    search?: TenantSigningKeysSearch;
    onSearchChange?: (patch: Partial<TenantSigningKeysSearch>) => void;
  } = {},
) {
  const fn = stubRegistriesApi(w);
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const view = renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={props.me ?? admin}>
        <TenantSigningKeys
          search={props.search ?? {}}
          onSearchChange={props.onSearchChange ?? (() => {})}
        />
      </AuthProvider>
    </QueryClientProvider>,
    { toast: true },
  );
  return { fn, ...view };
}

const tenantPath = "/api/v1/tenants/t1/signing-keys";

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

const sharedKeys = () => [
  key({ id: "k1", registry_id: "h-maven" }),
  key({ id: "k2", registry_id: "m-apt" }),
  key({
    id: "k3",
    registry_id: "h-tf",
    label: "terraform",
    fingerprint: "AB".repeat(20),
    key_id: "AB".repeat(8),
  }),
];

describe("tenant signing keys: the table", () => {
  it("lists a key reused across registries once, with how many registries trust it", async () => {
    renderScreen(world({ signingKeys: sharedKeys() }));
    const table = await screen.findByRole("table", { name: "Signing keys" });
    await waitFor(() =>
      expect(within(table).getAllByRole("row").slice(1)).toHaveLength(2),
    );
    const rows = within(table).getAllByRole("row").slice(1);
    const shared = rows.find((r) => within(r).queryByText("release"));
    expect(shared).toBeDefined();
    expect(within(shared!).getByText("2 registries")).toBeInTheDocument();
    expect(within(shared!).getByText("Active")).toBeInTheDocument();
    const solo = rows.find((r) => within(r).queryByText("terraform"));
    expect(within(solo!).getByText("1 registry")).toBeInTheDocument();
  });

  it("marks a key revoked on every registry and counts none", async () => {
    renderScreen(
      world({
        signingKeys: [key({ id: "k1", revoked_at: "2026-10-01T00:00:00Z" })],
      }),
    );
    const table = await screen.findByRole("table", { name: "Signing keys" });
    const row = await within(table).findByRole("row", { name: /release/ });
    expect(within(row).getByText("Revoked")).toBeInTheDocument();
    expect(within(row).getByText("None")).toBeInTheDocument();
  });

  it("leaves out the keys of a removed registry", async () => {
    renderScreen(
      world({
        signingKeys: [
          key({ id: "k1", registry_id: "h-old", label: "gone-key" }),
          key({
            id: "k2",
            registry_id: "h-maven",
            label: "kept",
            fingerprint: "CD".repeat(20),
          }),
        ],
      }),
    );
    await screen.findByText("kept");
    expect(screen.queryByText("gone-key")).not.toBeInTheDocument();
  });

  it("says so when no key is registered", async () => {
    renderScreen(world({ signingKeys: [] }));
    expect(await screen.findByText("No signing keys")).toBeInTheDocument();
  });

  it("opens a key's drawer from its row", async () => {
    const onSearchChange = vi.fn();
    const { user } = renderScreen(world({ signingKeys: sharedKeys() }), {
      onSearchChange,
    });
    const table = await screen.findByRole("table", { name: "Signing keys" });
    const row = await within(table).findByRole("row", { name: /release/ });
    await user.click(within(row).getByRole("link", { name: "release" }));
    expect(onSearchChange).toHaveBeenCalledWith({ key: SHARED });
  });
});

describe("tenant signing keys: refresh", () => {
  it("loads the list again from the toolbar", async () => {
    const { fn, user } = renderScreen(world({ signingKeys: sharedKeys() }));
    await screen.findByText("terraform");
    expect(calls(fn, "GET", tenantPath)).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "Refresh" }));
    await waitFor(() => expect(calls(fn, "GET", tenantPath)).toHaveLength(2));
  });
});

describe("tenant signing keys: search", () => {
  const rowNames = (table: HTMLElement) =>
    within(table)
      .getAllByRole("row")
      .slice(1)
      .map((r) => within(r).getAllByRole("link")[0]?.textContent);

  it("narrows the table to the keys the search text finds", async () => {
    renderScreen(world({ signingKeys: sharedKeys() }), {
      search: { q: "terraform" },
    });
    const table = await screen.findByRole("table", { name: "Signing keys" });
    await waitFor(() => expect(rowNames(table)).toEqual(["terraform"]));
  });

  it("finds a key by a registry it is on", async () => {
    renderScreen(world({ signingKeys: sharedKeys() }), {
      search: { q: "debian" },
    });
    const table = await screen.findByRole("table", { name: "Signing keys" });
    await waitFor(() => expect(rowNames(table)).toEqual(["release"]));
  });

  it("puts the typed text in the URL after a pause, replacing the entry", async () => {
    const onSearchChange = vi.fn();
    const { user } = renderScreen(world({ signingKeys: sharedKeys() }), {
      onSearchChange,
    });
    await screen.findByText("terraform");
    await user.type(
      screen.getByRole("searchbox", { name: "Search signing keys" }),
      "tera",
    );
    await waitFor(() =>
      expect(onSearchChange).toHaveBeenCalledWith(
        { q: "tera" },
        { replace: true },
      ),
    );
  });

  it("says nothing matches and clears the search from the empty state", async () => {
    const onSearchChange = vi.fn();
    const { user } = renderScreen(world({ signingKeys: sharedKeys() }), {
      search: { q: "zzz" },
      onSearchChange,
    });
    expect(
      await screen.findByText("No signing keys match this search"),
    ).toBeInTheDocument();
    expect(screen.getByText("Search: zzz")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(onSearchChange).toHaveBeenCalledWith({ q: undefined });
  });

  it("keeps a key open in the drawer when the search hides its row", async () => {
    renderScreen(world({ signingKeys: sharedKeys() }), {
      search: { q: "terraform", key: SHARED },
    });
    const drawer = await screen.findByRole("dialog");
    expect(within(drawer).getByText(SHARED)).toBeInTheDocument();
  });
});

describe("tenant signing keys: the drawer", () => {
  it("lists every registry the key is on, each linking to that registry's keys page", async () => {
    renderScreen(
      world({
        signingKeys: [
          ...sharedKeys(),
          key({
            id: "k4",
            registry_id: "h-tf",
            revoked_at: "2026-10-01T00:00:00Z",
          }),
        ],
      }),
      { search: { key: SHARED } },
    );
    const drawer = await screen.findByRole("dialog");
    const list = await within(drawer).findByRole("list", {
      name: "Registered on",
    });
    const items = within(list).getAllByRole("listitem");
    expect(items).toHaveLength(3);
    expect(
      within(list).getByRole("link", { name: "Internal Maven" }),
    ).toHaveAttribute("href", "/dashboard/registry/hosted?edit=h-maven&key=k1");
    expect(within(list).getByRole("link", { name: "Debian" })).toHaveAttribute(
      "href",
      "/dashboard/registry/mirrors?edit=m-apt&key=k2",
    );
    // Each row reads ecosystem glyph, hosted or mirror glyph, then the registry's name.
    const mavenRow = items.find((i) => within(i).queryByText("Internal Maven"));
    expect(
      within(mavenRow!)
        .getAllByRole("img")
        .map((i) => i.getAttribute("aria-label")),
    ).toEqual(["Maven", "Hosted"]);
    const aptRow = items.find((i) => within(i).queryByText("Debian"));
    expect(
      within(aptRow!)
        .getAllByRole("img")
        .map((i) => i.getAttribute("aria-label")),
    ).toEqual(["apt", "Mirror"]);
    const tf = items.find((i) => within(i).queryByText("Internal Terraform"));
    expect(within(tf!).getByText("Revoked")).toBeInTheDocument();
    expect(within(drawer).getByText(SHARED)).toBeInTheDocument();
  });

  it("closes by clearing the key from the URL", async () => {
    const onSearchChange = vi.fn();
    const { user } = renderScreen(world({ signingKeys: sharedKeys() }), {
      search: { key: SHARED },
      onSearchChange,
    });
    const drawer = await screen.findByRole("dialog");
    await user.keyboard("{Escape}");
    await waitFor(() =>
      expect(onSearchChange).toHaveBeenCalledWith({ key: undefined }),
    );
    expect(drawer).toBeDefined();
  });

  it("shows no drawer for a fingerprint the tenant doesn't hold", async () => {
    renderScreen(world({ signingKeys: sharedKeys() }), {
      search: { key: "0".repeat(40) },
    });
    await screen.findByRole("table", { name: "Signing keys" });
    await screen.findByText("terraform");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});

describe("tenant signing keys: permissions and failures", () => {
  it("asks for registries:admin without fetching anything", async () => {
    const { fn } = renderScreen(world({ signingKeys: sharedKeys() }), {
      me: reader,
    });
    expect(
      await screen.findByText("You can't view signing keys"),
    ).toBeInTheDocument();
    expect(calls(fn, "GET", tenantPath)).toHaveLength(0);
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
  });

  it("shows the same state when the server refuses the list", async () => {
    renderScreen(world({ signingKeysStatus: 403 }));
    expect(
      await screen.findByText("You can't view signing keys"),
    ).toBeInTheDocument();
  });
});
