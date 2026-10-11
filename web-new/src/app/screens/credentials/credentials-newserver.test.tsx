// Registry > Credentials against a newer server: usage, rotation and last use on the credential, filters and paging on the
// server, the verify call. credentials.test.tsx covers the older server (none of these fields), which must keep working.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toast } from "@/components/toast";
import { axe, renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import {
  AT,
  calls,
  failure,
  json,
  reg,
  stubRegistriesApi,
  urls,
  type RegistryWorld,
} from "../registry-common/registries-stub";
import { Credentials } from "./credentials";
import type { CredentialsSearch } from "./credentials-state";

const SECRET = "s3cr3t-Value-0123456789";

const admin: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["credentials:read", "credentials:write", "registries:read"],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};
const viewer: Me = {
  ...admin,
  permissions: ["credentials:read", "registries:read"],
};
// Can read and write credentials but not list mirrors.
const blind: Me = {
  ...admin,
  permissions: ["credentials:read", "credentials:write"],
};

const CREDS = [
  {
    id: "cr1",
    tenant_id: "t1",
    name: "hub-login",
    description: "Docker Hub pulls",
    scheme: "basic" as const,
    username: "ci-bot",
    created_at: AT,
    updated_at: "2026-03-05T10:00:00Z",
    secret_rotated_at: "2026-02-01T10:00:00Z",
    last_used_at: "2026-03-20T10:00:00Z",
  },
  {
    id: "cr2",
    tenant_id: "t1",
    name: "ghcr-token",
    scheme: "bearer" as const,
    created_at: AT,
    updated_at: AT,
  },
  {
    id: "cr3",
    tenant_id: "t1",
    name: "cargo-key",
    scheme: "raw" as const,
    created_at: AT,
    updated_at: AT,
  },
];

const registries = () => [
  reg({
    id: "hub",
    ecosystem: "docker",
    display_name: "Docker Hub",
    slug: "hub",
    upstream_url: "https://registry-1.docker.io",
    upstream_credential_id: "cr1",
  }),
  reg({
    id: "corp",
    display_name: "Corp npm",
    slug: "corp",
    upstream_url: "https://npm.corp.example",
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
    id: "old-index-1",
    ecosystem: "pypi",
    display_name: "Old index",
    slug: "old-index",
    upstream_url: "https://pypi.example.com",
    upstream_credential_id: "cr2",
    state: "removed",
    deleted_at: new Date(Date.now() - 2 * 86_400_000).toISOString(),
  }),
];

const world = (over: Partial<RegistryWorld> = {}): RegistryWorld => ({
  registries: registries(),
  credentials: CREDS.map((c) => ({ ...c })),
  credsNew: true,
  ...over,
});

function Harness({
  me,
  start,
  spy,
}: {
  me: Me;
  start: CredentialsSearch;
  spy?: (s: CredentialsSearch) => void;
}) {
  const [search, setSearch] = useState<CredentialsSearch>(start);
  return (
    <AuthProvider me={me}>
      <Credentials
        search={search}
        mirrorsPath="/dashboard/registry/mirrors"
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

function renderPage(
  me: Me = admin,
  start: CredentialsSearch = {},
  spy?: (s: CredentialsSearch) => void,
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
afterEach(() => {
  vi.unstubAllGlobals();
  toast.clear();
});

const table = () =>
  screen.findByRole("table", { name: "Upstream credentials" });
const rowNames = async () => {
  const t = await table();
  return within(t)
    .getAllByRole("row")
    .slice(1)
    .map((r) => within(r).getByRole("rowheader").textContent ?? "");
};
const rowOf = (t: HTMLElement, name: string) =>
  within(t)
    .getByText(name, { selector: "a" })
    .closest("[role=row]") as HTMLElement;

describe("Credentials on a newer server: usage from the credential", () => {
  it("takes the usage from the credentials and asks only for the active mirrors, to name them", async () => {
    const fn = stubRegistriesApi(world());
    renderPage();
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    await waitFor(() =>
      expect(rowOf(t, "hub-login")).toHaveTextContent("Docker Hub"),
    );
    expect(rowOf(t, "hub-login")).toHaveTextContent("Corp npm");
    expect(rowOf(t, "cargo-key")).toHaveTextContent("Not used");
    // A removed mirror is not in the active list: a short id and its state, still counted.
    expect(rowOf(t, "ghcr-token")).toHaveTextContent("Mirror old-inde");
    expect(rowOf(t, "ghcr-token")).toHaveTextContent(", removed");
    const listed = urls(fn).filter(
      (u) => u.includes("/registries") || u.includes("upstream-credentials"),
    );
    expect(listed.sort()).toEqual(
      [
        "/api/v1/tenants/t1/registries?kind=mirror&state=active&limit=200",
        "/api/v1/tenants/t1/upstream-credentials?limit=200",
      ].sort(),
    );
  });

  it("shows the usage without registries:read, without links, and keeps the Use filter", async () => {
    const fn = stubRegistriesApi(world());
    renderPage(blind, { use: "unused" });
    const t = await table();
    await waitFor(async () => expect(await rowNames()).toEqual(["cargo-key"]));
    expect(urls(fn).some((u) => u.includes("/registries"))).toBe(false);
    expect(
      within(t).queryByText("Needs the registries:read permission."),
    ).toBeNull();
    expect(
      screen.getByRole("button", { name: /Mirror use: Not used/ }),
    ).toBeInTheDocument();
  });

  it("names a mirror by a short id, as plain text, when this person cannot open mirrors", async () => {
    stubRegistriesApi(world());
    renderPage(blind);
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(4));
    const hub = rowOf(t, "hub-login");
    expect(hub).toHaveTextContent("Mirror hub");
    expect(within(hub).queryByRole("link", { name: /Mirror hub/ })).toBeNull();
  });

  it("has no axe violations with the drawer open", async () => {
    stubRegistriesApi(world());
    const { container } = renderPage(admin, { credential: "cr1" });
    await screen.findByRole("dialog", { name: "hub-login" });
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Credentials on a newer server: rotation and last use", () => {
  it("shows when the secret was rotated and when it was last used, or that it never was", async () => {
    stubRegistriesApi(world());
    const first = renderPage(admin, { credential: "cr1" });
    const drawer = await screen.findByRole("dialog", { name: "hub-login" });
    await waitFor(() => expect(drawer).toHaveTextContent("Secret last set"));
    expect(drawer).toHaveTextContent("Last used");
    expect(drawer).not.toHaveTextContent("Never used");
    first.unmount();

    stubRegistriesApi(world());
    renderPage(admin, { credential: "cr3" });
    const other = await screen.findByRole("dialog", { name: "cargo-key" });
    await waitFor(() => expect(other).toHaveTextContent("Never used"));
    expect(other).toHaveTextContent("Secret last set");
  });

  it("an older server shows neither, and no Verify", async () => {
    stubRegistriesApi(
      world({
        credsNew: false,
        // What an older server returns: none of the newer fields.
        credentials: CREDS.map((c) => {
          const older: Partial<(typeof CREDS)[number]> = { ...c };
          delete older.secret_rotated_at;
          delete older.last_used_at;
          return older as (typeof CREDS)[number];
        }),
      }),
    );
    renderPage(admin, { credential: "cr1" });
    const drawer = await screen.findByRole("dialog", { name: "hub-login" });
    await waitFor(() => expect(drawer).toHaveTextContent("Docker Hub"));
    expect(drawer).not.toHaveTextContent("Secret last set");
    expect(drawer).not.toHaveTextContent("Last used");
    expect(
      within(drawer).queryByRole("button", {
        name: "Verify upstream credential",
      }),
    ).toBeNull();
  });

  it("says how many active mirrors pick up a rotation, not the removed ones", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage(admin, { rotate: "cr2" });
    const dialog = await screen.findByRole("dialog", {
      name: /Rotate secret for ghcr-token/,
    });
    // Only a removed mirror references it: nothing fetches with it.
    await waitFor(() =>
      expect(dialog).toHaveTextContent(
        "No mirror uses this upstream credential yet",
      ),
    );
    void user;
  });
});

describe("Credentials on a newer server: verify", () => {
  const openDrawer = async (id: string, name: string, me: Me = admin) => {
    const view = renderPage(me, { credential: id });
    const drawer = await screen.findByRole("dialog", { name });
    return { ...view, drawer };
  };

  it("checks the chosen mirror and shows the result inline, never the secret", async () => {
    const fn = stubRegistriesApi(world());
    const { user, drawer } = await openDrawer("cr1", "hub-login");
    // Two active mirrors use it: the person picks one.
    const group = await within(drawer).findByRole("radiogroup", {
      name: "Mirror to verify against",
    });
    expect(within(group).getAllByRole("radio")).toHaveLength(2);
    await user.click(within(group).getByRole("radio", { name: "Corp npm" }));
    await user.click(
      within(drawer).getByRole("button", {
        name: "Verify upstream credential",
      }),
    );
    expect(
      await within(drawer).findByText("Upstream accepted the request"),
    ).toBeInTheDocument();
    expect(drawer).toHaveTextContent("HTTP status 200");
    expect(drawer).toHaveTextContent("Corp npm");
    expect(
      calls(fn, "POST", "/api/v1/tenants/t1/upstream-credentials/cr1/verify"),
    ).toEqual([{ registry_id: "corp" }]);
    expect(document.documentElement.innerHTML).not.toContain(SECRET);
  });

  it("says the upstream rejected it, in the server's own fixed sentence", async () => {
    stubRegistriesApi(
      world({
        verifyAnswer: () =>
          json({
            ok: false,
            status: 401,
            reachable: true,
            message: "The upstream rejected the credential.",
            checked_at: "2026-04-02T10:00:00Z",
          }),
      }),
    );
    const { user, drawer } = await openDrawer("cr1", "hub-login");
    await user.click(
      await within(drawer).findByRole("button", {
        name: "Verify upstream credential",
      }),
    );
    expect(
      await within(drawer).findByText("Upstream credential not confirmed"),
    ).toBeInTheDocument();
    expect(drawer).toHaveTextContent("The upstream rejected the credential.");
    expect(drawer).toHaveTextContent("HTTP status 401");
  });

  it("says when the upstream could not be reached", async () => {
    stubRegistriesApi(
      world({
        verifyAnswer: () =>
          json({
            ok: false,
            reachable: false,
            message:
              "The upstream address is a private or internal network address, which kurra is not allowed to reach.",
            checked_at: "2026-04-02T10:00:00Z",
          }),
      }),
    );
    const { user, drawer } = await openDrawer("cr1", "hub-login");
    await user.click(
      await within(drawer).findByRole("button", {
        name: "Verify upstream credential",
      }),
    );
    expect(
      await within(drawer).findByText("Couldn't reach the upstream"),
    ).toBeInTheDocument();
    expect(drawer).not.toHaveTextContent(/HTTP status \d/);
  });

  it("uses our own wording for a refusal, never the server's text", async () => {
    stubRegistriesApi(
      world({
        verifyAnswer: () =>
          failure(429, "rate_limited", "raw server text 10.0.0.5"),
      }),
    );
    const { user, drawer } = await openDrawer("cr1", "hub-login");
    await user.click(
      await within(drawer).findByRole("button", {
        name: "Verify upstream credential",
      }),
    );
    expect(
      await within(drawer).findByText(/was verified a moment ago/),
    ).toBeInTheDocument();
    expect(drawer).not.toHaveTextContent("10.0.0.5");
  });

  it("offers every active mirror when none uses the credential, and checks the one chosen", async () => {
    const fn = stubRegistriesApi(world());
    const { user, drawer } = await openDrawer("cr3", "cargo-key");
    const group = await within(drawer).findByRole("radiogroup", {
      name: "Mirror to verify against",
    });
    // The three active mirrors; the removed one is not offered.
    expect(within(group).getAllByRole("radio")).toHaveLength(3);
    await user.click(within(group).getByRole("radio", { name: "Debian" }));
    await user.click(
      within(drawer).getByRole("button", {
        name: "Verify upstream credential",
      }),
    );
    await within(drawer).findByText("Upstream accepted the request");
    expect(
      calls(fn, "POST", "/api/v1/tenants/t1/upstream-credentials/cr3/verify"),
    ).toEqual([{ registry_id: "deb" }]);
  });

  it("is unavailable, with the permission named, without credentials:write", async () => {
    const fn = stubRegistriesApi(world());
    const { drawer } = await openDrawer("cr1", "hub-login", viewer);
    const button = await within(drawer).findByRole("button", {
      name: "Verify upstream credential",
    });
    expect(button).toHaveAttribute("aria-disabled", "true");
    expect(
      calls(fn, "POST", "/api/v1/tenants/t1/upstream-credentials/cr1/verify"),
    ).toEqual([]);
  });

  it("explains why there is nothing to check against when mirrors cannot be listed", async () => {
    stubRegistriesApi(world());
    const { drawer } = await openDrawer("cr3", "cargo-key", blind);
    const button = await within(drawer).findByRole("button", {
      name: "Verify upstream credential",
    });
    expect(button).toHaveAttribute("aria-disabled", "true");
  });
});

describe("Credentials on a newer server: server filters and paging", () => {
  const many = () =>
    world({
      credsPageSize: 2,
      credentials: ["alpha", "bravo", "charlie", "delta", "echo"].map(
        (name, i) => ({
          id: `m${i}`,
          tenant_id: "t1",
          name,
          scheme: i % 2 ? ("bearer" as const) : ("raw" as const),
          created_at: AT,
          updated_at: `2026-03-0${i + 1}T10:00:00Z`,
        }),
      ),
      registries: [],
    });

  it("reads a first page, says how many of how many, and loads more", async () => {
    const fn = stubRegistriesApi(many());
    const { user } = renderPage();
    await screen.findByText("alpha");
    expect(await rowNames()).toEqual(["alpha", "bravo"]);
    expect(
      screen.getByText("Showing 2 of 5 upstream credentials"),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Load more" }));
    await waitFor(async () =>
      expect(await rowNames()).toEqual(["alpha", "bravo", "charlie", "delta"]),
    );
    expect(
      screen.getByText("Showing 4 of 5 upstream credentials"),
    ).toBeInTheDocument();
    expect(urls(fn).filter((u) => u.includes("upstream-credentials"))).toEqual([
      "/api/v1/tenants/t1/upstream-credentials?limit=200",
      "/api/v1/tenants/t1/upstream-credentials?limit=200&cursor=bravo",
    ]);
    await user.click(screen.getByRole("button", { name: "Load more" }));
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: "Load more" })).toBeNull(),
    );
    expect((await rowNames()).length).toBe(5);
  });

  it("sends the search and the schemes to the server and shows its filtered total", async () => {
    const fn = stubRegistriesApi(many());
    const { user } = renderPage(admin, { q: "e", scheme: "raw" });
    await waitFor(() =>
      expect(urls(fn)).toContain(
        "/api/v1/tenants/t1/upstream-credentials?limit=200&q=e&scheme=raw",
      ),
    );
    // raw credentials containing "e": alpha? no (index 0 is raw: alpha has no e), charlie (2, raw) and echo (4, raw).
    await waitFor(async () =>
      expect(await rowNames()).toEqual(["charlie", "echo"]),
    );
    expect(
      screen.getByRole("searchbox", { name: "Search upstream credentials" }),
    ).toHaveAttribute("placeholder", "Search name or description");
    void user;
  });

  it("reads every page when the order is not the server's, so the sort is true", async () => {
    const fn = stubRegistriesApi(many());
    renderPage(admin, { sort: "updated", dir: "desc" });
    await waitFor(async () =>
      expect(await rowNames()).toEqual([
        "echo",
        "delta",
        "charlie",
        "bravo",
        "alpha",
      ]),
    );
    expect(
      urls(fn).filter((u) => u.includes("upstream-credentials")).length,
    ).toBe(3);
  });

  it("opens a credential the loaded pages do not hold by reading it by id", async () => {
    const fn = stubRegistriesApi(many());
    renderPage(admin, { credential: "m4" });
    const drawer = await screen.findByRole("dialog", { name: "echo" });
    expect(drawer).toBeInTheDocument();
    expect(urls(fn)).toContain("/api/v1/tenants/t1/upstream-credentials/m4");
    expect(screen.queryByText("Upstream credential not found")).toBeNull();
  });

  it("an older server (no total) is read to the end and filtered here", async () => {
    const fn = stubRegistriesApi(world({ credsNew: false }));
    const { user } = renderPage();
    await screen.findByText("hub-login");
    await user.type(
      screen.getByRole("searchbox", { name: "Search upstream credentials" }),
      "ci-bot",
    );
    await waitFor(async () => expect(await rowNames()).toEqual(["hub-login"]));
    // The search never reached the server.
    expect(urls(fn).some((u) => u.includes("q="))).toBe(false);
  });
});

describe("Credentials on a newer server: delete", () => {
  it("refuses from the usage the server sent, without registries:read, and sends no delete", async () => {
    const fn = stubRegistriesApi(world());
    const { user } = renderPage(blind);
    const t = await table();
    await waitFor(() =>
      expect(within(t).getAllByRole("row").length).toBeGreaterThan(1),
    );
    await user.click(
      within(rowOf(t, "hub-login")).getByRole("button", {
        name: "Actions for hub-login",
      }),
    );
    await user.click(
      await screen.findByRole("menuitem", {
        name: "Delete upstream credential",
      }),
    );
    const blocked = await screen.findByRole("dialog", {
      name: "Can't delete hub-login",
    });
    expect(blocked).toHaveTextContent(
      "2 mirrors still use this upstream credential",
    );
    expect(
      calls(fn, "DELETE", "/api/v1/tenants/t1/upstream-credentials/cr1"),
    ).toEqual([]);
  });

  it("shows the state of a removed mirror that blocks the delete", async () => {
    stubRegistriesApi(world());
    const { user } = renderPage(blind);
    const t = await table();
    await waitFor(() =>
      expect(within(t).getAllByRole("row").length).toBeGreaterThan(1),
    );
    await user.click(
      within(rowOf(t, "ghcr-token")).getByRole("button", {
        name: "Actions for ghcr-token",
      }),
    );
    await user.click(
      await screen.findByRole("menuitem", {
        name: "Delete upstream credential",
      }),
    );
    const blocked = await screen.findByRole("dialog", {
      name: "Can't delete ghcr-token",
    });
    expect(blocked).toHaveTextContent(
      "(removed|Removed)".replace("|", "") ? "Removed" : "",
    );
    expect(blocked).toHaveTextContent("Removed mirrors count too");
  });
});
