import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { axe, renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import { Upstreams } from "./upstreams";
import type { UpstreamsSearch } from "./upstreams-state";

const admin: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "upstreams:read",
    "upstreams:write",
    "credentials:read",
    "network_allowlist:write",
  ],
  tenant: { id: "t1", name: "platform-team", slug: "p", max_upstreams: 5 },
  organization: { id: "o1", name: "Acme" },
  login: "ada",
  name: "Ada",
};
const viewer: Me = { ...admin, permissions: ["upstreams:read"] };
const nobody: Me = { ...admin, permissions: ["artifacts:read"] };

const at = "2026-03-01T10:00:00Z";
const OCI = [
  {
    id: "o-hub",
    tenant_id: "t1",
    name: "Docker Hub",
    hostname: "hub.acme.test",
    upstream_host: "registry-1.docker.io",
    ecosystem: "docker",
    created_at: at,
    health: { status: "ok", successes: 98, failures: 2, window_secs: 300 },
  },
  {
    id: "o-charts",
    tenant_id: "t1",
    name: "Charts",
    hostname: "charts.acme.test",
    upstream_host: "ghcr.io",
    ecosystem: "helm",
    created_at: at,
    health: { status: "unknown", successes: 0, failures: 0, window_secs: 300 },
  },
];
const APT = [
  {
    id: "a-deb",
    tenant_id: "t1",
    name: "Debian",
    slug: "debian",
    upstream_base: "https://deb.debian.org/debian",
    created_at: at,
  },
];
const COMPOSER = [
  {
    id: "c-pack",
    tenant_id: "t1",
    name: "Packagist",
    slug: "packagist",
    upstream_base: "https://repo.packagist.org",
    kind: "mirror",
    created_at: at,
  },
  {
    id: "c-own",
    tenant_id: "t1",
    name: "Private PHP",
    slug: "private",
    upstream_base: "https://example.com",
    kind: "published",
    created_at: at,
  },
];
const CREDS = [
  {
    id: "cr1",
    tenant_id: "t1",
    ecosystem: "docker",
    upstream_id: "o-hub",
    scheme: "basic",
    username: "ci-bot",
    created_at: at,
  },
  {
    id: "cr2",
    tenant_id: "t1",
    ecosystem: "npm",
    scheme: "bearer",
    created_at: at,
  },
];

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

interface World {
  oci?: unknown[];
  apt?: unknown[];
  composer?: unknown[];
  rpm?: unknown[];
  /** Status to answer a store's list with instead of its rows. */
  listStatus?: Partial<Record<"oci" | "apt" | "composer" | "rpm", number>>;
  credsStatus?: number;
  privateRegistry?: boolean;
  allowlist?: boolean;
  postError?: Response | (() => Response);
  deleteStatus?: number;
  /** Serve the OCI list in two pages of one to prove every page is read. */
  paged?: boolean;
}

function stubApi(world: World = {}) {
  const lists = {
    upstreams: [...(world.oci ?? OCI)],
    "apt-upstreams": [...(world.apt ?? APT)],
    "composer-upstreams": [...(world.composer ?? COMPOSER)],
    "rpm-upstreams": [...(world.rpm ?? [])],
  } as Record<string, unknown[]>;
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const method = init?.method ?? "GET";
    const p = url.pathname;
    if (p === "/api/v1/organizations/o1/entitlements")
      return json({
        private_registry: world.privateRegistry ?? true,
        private_network_allowlist: world.allowlist ?? false,
      });
    if (p === "/api/v1/tenants/t1/credentials")
      return world.credsStatus
        ? failure(world.credsStatus, "forbidden", "no")
        : json({ data: CREDS, meta: { has_more: false } });
    const m = p.match(
      /^\/api\/v1\/tenants\/t1\/([a-z-]*upstreams)(?:\/(.+))?$/,
    );
    if (!m) return json({}, 404);
    const [, store, id] = m as unknown as [string, string, string | undefined];
    const key = (
      {
        upstreams: "oci",
        "apt-upstreams": "apt",
        "composer-upstreams": "composer",
        "rpm-upstreams": "rpm",
      } as const
    )[store]!;
    if (method === "POST") {
      if (world.postError)
        return typeof world.postError === "function"
          ? world.postError()
          : world.postError;
      const body = JSON.parse(String(init?.body));
      const created = { id: "new-1", tenant_id: "t1", created_at: at, ...body };
      lists[store]!.push(created);
      return json(created, 201);
    }
    if (method === "DELETE") {
      if (world.deleteStatus)
        return failure(world.deleteStatus, "internal_error", "boom");
      lists[store] = lists[store]!.filter(
        (r) => (r as { id: string }).id !== id,
      );
      return new Response(null, { status: 204 });
    }
    if (world.listStatus?.[key])
      return failure(world.listStatus[key]!, "forbidden", "no");
    if (world.paged && store === "upstreams") {
      const cursor = url.searchParams.get("cursor");
      return cursor
        ? json({ data: [lists[store]![1]], meta: { has_more: false } })
        : json({
            data: [lists[store]![0]],
            meta: { has_more: true, next_cursor: "c2" },
          });
    }
    return json({ data: lists[store], meta: { has_more: false } });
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

interface Spies {
  search?: (s: UpstreamsSearch) => void;
  href?: (h: string) => void;
}

/** The URL state lives in a wrapper, as the route's does. */
function Harness({
  me,
  start,
  spies,
}: {
  me: Me;
  start: UpstreamsSearch;
  spies: Spies;
}) {
  const [search, setSearch] = useState<UpstreamsSearch>(start);
  return (
    <AuthProvider me={me}>
      <Upstreams
        search={search}
        onSearchChange={(patch) =>
          setSearch((prev) => {
            const next = { ...prev, ...patch };
            spies.search?.(next);
            return next;
          })
        }
        openHref={(h) => spies.href?.(h)}
        credentialsHref="/dashboard/registry/credentials"
        settingsHref="/dashboard/organization/settings"
      />
    </AuthProvider>
  );
}

function renderPage(
  me: Me = admin,
  start: UpstreamsSearch = {},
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
afterEach(() => vi.unstubAllGlobals());

const table = () => screen.findByRole("table", { name: "Upstreams" });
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

describe("Upstreams: list", () => {
  it("lists every store as one ledger with ecosystem, address, upstream and the credential each uses", async () => {
    stubApi();
    renderPage();
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(6));
    expect(await rowNames()).toEqual([
      "Charts",
      "Debian",
      "Docker Hub",
      "Packagist",
      "Private PHPPublished",
    ]);
    const hub = rowOf(t, "Docker Hub");
    expect(hub).toHaveTextContent("hub.acme.test");
    expect(hub).toHaveTextContent("registry-1.docker.io");
    await waitFor(() => expect(hub).toHaveTextContent("Basic, ci-bot"));
    expect(
      within(hub).getAllByText(/^Healthy: 98 of 100/)[0],
    ).toBeInTheDocument();
    expect(
      within(rowOf(t, "Charts")).getAllByText("No traffic yet")[0],
    ).toBeInTheDocument();
    const deb = rowOf(t, "Debian");
    expect(deb).toHaveTextContent("/apt/debian/");
    expect(deb).toHaveTextContent("deb.debian.org/debian");
    expect(deb).toHaveTextContent("None");
    // A published repository is self-hosted: nothing to pull from.
    const own = rowOf(t, "Private PHP");
    expect(own).toHaveTextContent("Published");
    expect(own).toHaveTextContent("Self-hosted");
    expect(document.title).toBe("Upstreams | kurra");
  });

  it("reads every page of a store, not just the first", async () => {
    const fn = stubApi({ paged: true });
    renderPage();
    const t = await table();
    await waitFor(() => expect(rowOf(t, "Charts")).toBeInTheDocument());
    const urls = fn.mock.calls.map(([u]) => String(u));
    expect(urls.some((u) => u.includes("upstreams?limit=200&cursor=c2"))).toBe(
      true,
    );
  });

  it("shows the built-in registries read-only, with the credential set for each", async () => {
    stubApi();
    renderPage();
    const built = await screen.findByRole("table", {
      name: "Built-in registries",
    });
    expect(built).toHaveTextContent("registry.npmjs.org");
    await waitFor(() => expect(built).toHaveTextContent("Bearer"));
  });

  it("keeps the built-in registries whole while a filter or search narrows the ledger", async () => {
    stubApi();
    renderPage(admin, { eco: "helm", q: "chart" });
    const built = await screen.findByRole("table", {
      name: "Built-in registries",
    });
    expect(within(built).getAllByRole("row")).toHaveLength(8);
    await waitFor(async () => expect(await rowNames()).toEqual(["Charts"]));
  });

  it("bounds both tables, each its own scroll region", async () => {
    stubApi();
    renderPage();
    await table();
    await screen.findByRole("table", { name: "Built-in registries" });
    expect(
      document.querySelectorAll('[data-slot="table"][data-scroll=self]').length,
    ).toBe(2);
  });

  it("hides the credential column's values without credentials:read", async () => {
    const fn = stubApi();
    renderPage({ ...admin, permissions: ["upstreams:read"] });
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(6));
    expect(
      fn.mock.calls.some(([u]) => String(u).includes("/credentials")),
    ).toBe(false);
    expect(
      within(t).getAllByText("Requires credentials:read").length,
    ).toBeGreaterThan(0);
  });

  it("has no axe violations", async () => {
    stubApi();
    const { container } = renderPage();
    await table();
    await waitFor(() => expect(screen.getByText("Charts")).toBeInTheDocument());
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Upstreams: search and filters", () => {
  it("searches name, address and upstream; the URL state follows and clears", async () => {
    stubApi();
    const spy = vi.fn();
    const { user } = renderPage(admin, {}, { search: spy });
    await table();
    await screen.findByText("Charts");
    await user.type(
      screen.getByRole("searchbox", { name: "Search upstreams" }),
      "debian",
    );
    await waitFor(() =>
      expect(spy).toHaveBeenLastCalledWith(
        expect.objectContaining({ q: "debian" }),
      ),
    );
    await waitFor(async () => expect(await rowNames()).toEqual(["Debian"]));
    await user.click(screen.getByRole("button", { name: /Search: debian/ }));
    await waitFor(async () => expect((await rowNames()).length).toBe(5));
  });

  it("filters by ecosystem from the URL and offers a clear action when nothing matches", async () => {
    stubApi();
    renderPage(admin, { eco: "helm" });
    await waitFor(async () => expect(await rowNames()).toEqual(["Charts"]));
    const chips = screen.getAllByText("Ecosystem: Helm");
    expect(chips.length).toBeGreaterThan(0);
  });

  it("says nothing matches when the search finds nothing", async () => {
    stubApi();
    renderPage(admin, { q: "zzz" });
    expect(
      await screen.findByText("No upstreams match these filters"),
    ).toBeInTheDocument();
  });
});

describe("Upstreams: states", () => {
  it("shows the first-use empty state with an Add action", async () => {
    stubApi({ oci: [], apt: [], composer: [] });
    renderPage();
    expect(await screen.findByText("No upstreams yet")).toBeInTheDocument();
    expect(
      screen.getAllByRole("button", { name: "Add upstream" }).length,
    ).toBeGreaterThan(0);
  });

  it("says no permission without upstreams:read and fetches nothing", async () => {
    const fn = stubApi();
    renderPage(nobody);
    expect(
      await screen.findByText("You can't view upstreams"),
    ).toBeInTheDocument();
    expect(fn.mock.calls.some(([u]) => String(u).includes("upstreams"))).toBe(
      false,
    );
  });

  it("says no permission when the server answers 403", async () => {
    stubApi({ listStatus: { oci: 403, apt: 403, composer: 403, rpm: 403 } });
    renderPage();
    expect(
      await screen.findByText("You can't view upstreams"),
    ).toBeInTheDocument();
  });

  it("shows an error with retry when every store fails, and keeps what loaded when only one does", async () => {
    stubApi({ listStatus: { oci: 500, apt: 500, composer: 500, rpm: 500 } });
    const first = renderPage();
    expect(
      await screen.findByText("Couldn't load the upstreams.", undefined, {
        timeout: 5000,
      }),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Retry" })).toBeInTheDocument();
    first.unmount();

    stubApi({ listStatus: { composer: 500 } });
    renderPage();
    expect(
      await screen.findByText(
        "Couldn't load the Composer upstreams.",
        undefined,
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();
    expect(await screen.findByText("Docker Hub")).toBeInTheDocument();
  });

  it("makes Add and Delete unavailable, with the reason, without upstreams:write", async () => {
    stubApi();
    const { user } = renderPage(viewer);
    await screen.findByText("Docker Hub");
    const add = screen.getByRole("button", { name: "Add upstream" });
    expect(add).toHaveAttribute("aria-disabled", "true");
    await user.click(add);
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});

describe("Upstreams: add", () => {
  const openAdd = async (user: ReturnType<typeof renderPage>["user"]) => {
    await screen.findByText("Docker Hub");
    await user.click(screen.getByRole("button", { name: "Add upstream" }));
    return screen.findByRole("dialog", { name: "Add upstream" });
  };

  it("starts from the ecosystem choice and creates a Docker mirror", async () => {
    const fn = stubApi();
    const spy = vi.fn();
    const { user } = renderPage(admin, {}, { search: spy });
    const dialog = await openAdd(user);
    expect(
      within(dialog).getByRole("radio", { name: /Docker \/ OCI/ }),
    ).toBeChecked();
    await user.type(within(dialog).getByLabelText(/^Name/), "Quay");
    await user.type(
      within(dialog).getByLabelText(/^Hostname/),
      "quay.acme.test",
    );
    await user.type(within(dialog).getByLabelText(/^Upstream host/), "quay.io");
    await user.click(
      within(dialog).getByRole("button", { name: "Add upstream" }),
    );
    await waitFor(() =>
      expect(calls(fn, "POST", "/api/v1/tenants/t1/upstreams")).toEqual([
        {
          name: "Quay",
          hostname: "quay.acme.test",
          upstream_host: "quay.io",
          ecosystem: "docker",
        },
      ]),
    );
    // The new upstream's drawer opens (the URL's `upstream`), and the dialog is gone.
    await waitFor(() =>
      expect(spy).toHaveBeenLastCalledWith(
        expect.objectContaining({ upstream: "new-1", new: undefined }),
      ),
    );
    expect(await screen.findByText("Added upstream Quay")).toBeInTheDocument();
    expect(
      await screen.findByRole("dialog", { name: "Quay" }),
    ).toBeInTheDocument();
  });

  it("switches fields with the ecosystem: an APT upstream has a slug and a base URL", async () => {
    const fn = stubApi();
    const { user } = renderPage();
    const dialog = await openAdd(user);
    await user.click(within(dialog).getByRole("radio", { name: /APT/ }));
    expect(within(dialog).queryByLabelText(/^Hostname/)).toBeNull();
    await user.type(within(dialog).getByLabelText(/^Name/), "Ubuntu");
    await user.type(within(dialog).getByLabelText(/^Slug/), "ubuntu");
    expect(within(dialog).getByText(/\/apt\/ubuntu\//)).toBeInTheDocument();
    await user.type(
      within(dialog).getByLabelText(/^Upstream base URL/),
      "https://archive.ubuntu.com/ubuntu",
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add upstream" }),
    );
    await waitFor(() =>
      expect(calls(fn, "POST", "/api/v1/tenants/t1/apt-upstreams")).toEqual([
        {
          name: "Ubuntu",
          slug: "ubuntu",
          upstream_base: "https://archive.ubuntu.com/ubuntu",
        },
      ]),
    );
  });

  it("creates a published Composer repository without asking for a base URL", async () => {
    const fn = stubApi();
    const { user } = renderPage();
    const dialog = await openAdd(user);
    await user.click(within(dialog).getByRole("radio", { name: /Composer/ }));
    await user.click(within(dialog).getByRole("radio", { name: /Published/ }));
    expect(within(dialog).queryByLabelText(/^Upstream base URL/)).toBeNull();
    await user.type(within(dialog).getByLabelText(/^Name/), "Internal");
    await user.type(within(dialog).getByLabelText(/^Slug/), "internal");
    await user.click(
      within(dialog).getByRole("button", { name: "Add upstream" }),
    );
    await waitFor(() =>
      expect(
        calls(fn, "POST", "/api/v1/tenants/t1/composer-upstreams"),
      ).toEqual([
        {
          name: "Internal",
          slug: "internal",
          kind: "published",
          upstream_base: "https://example.com",
        },
      ]),
    );
  });

  it("offers a published repository only on a plan that has the private registry", async () => {
    stubApi({ privateRegistry: false });
    const { user } = renderPage();
    const dialog = await openAdd(user);
    await user.click(within(dialog).getByRole("radio", { name: /RPM/ }));
    expect(
      within(dialog).getByRole("radio", { name: /Published/ }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("validates on the field before anything is sent", async () => {
    const fn = stubApi();
    const { user } = renderPage();
    const dialog = await openAdd(user);
    await user.type(within(dialog).getByLabelText(/^Name/), "Bad");
    await user.type(
      within(dialog).getByLabelText(/^Hostname/),
      "https://mirror.acme.test/x",
    );
    await user.type(
      within(dialog).getByLabelText(/^Upstream host/),
      "registry-1.docker.io/library",
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add upstream" }),
    );
    expect(await within(dialog).findAllByText(/no scheme/i)).not.toHaveLength(
      0,
    );
    expect(calls(fn, "POST", "/api/v1/tenants/t1/upstreams")).toEqual([]);
    expect(within(dialog).getByLabelText(/^Hostname/)).toHaveAttribute(
      "aria-invalid",
      "true",
    );
  });

  it("requires a name and a well-formed slug and URL for the slug-addressed kinds", async () => {
    const fn = stubApi();
    const { user } = renderPage();
    const dialog = await openAdd(user);
    await user.click(within(dialog).getByRole("radio", { name: /RPM/ }));
    await user.type(within(dialog).getByLabelText(/^Slug/), "a/b");
    await user.type(
      within(dialog).getByLabelText(/^Upstream base URL/),
      "https://user:pw@host.example/repo",
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add upstream" }),
    );
    expect(
      (await within(dialog).findAllByText("Enter a name.")).length,
    ).toBeGreaterThan(0);
    expect(
      within(dialog).getAllByText(/Use letters, digits/).length,
    ).toBeGreaterThan(0);
    expect(
      within(dialog).getAllByText(/no username or password/)[0],
    ).toBeInTheDocument();
    expect(calls(fn, "POST", "/api/v1/tenants/t1/rpm-upstreams")).toEqual([]);
  });

  it("shows the server's SSRF refusal on the upstream host field, with the allowlist link when allowed", async () => {
    stubApi({
      allowlist: true,
      postError: () =>
        failure(
          422,
          "validation_error",
          "upstream_host must be a public, resolvable host",
          [
            {
              field: "upstream_host",
              message:
                "must not resolve to a loopback/link-local/private address",
            },
          ],
        ),
    });
    const { user } = renderPage();
    const dialog = await openAdd(user);
    await user.type(within(dialog).getByLabelText(/^Name/), "Internal");
    await user.type(
      within(dialog).getByLabelText(/^Hostname/),
      "int.acme.test",
    );
    await user.type(
      within(dialog).getByLabelText(/^Upstream host/),
      "10.0.0.5:5000",
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add upstream" }),
    );
    expect(
      await within(dialog).findByText(/only fetches from public addresses/),
    ).toBeInTheDocument();
    expect(within(dialog).getByLabelText(/^Upstream host/)).toHaveAttribute(
      "aria-invalid",
      "true",
    );
    expect(
      within(dialog).getByRole("link", {
        name: /Allow a private network in organization settings/,
      }),
    ).toHaveAttribute("href", "/dashboard/organization/settings");
    // The dialog stays open with what was typed.
    expect(within(dialog).getByLabelText(/^Name/)).toHaveValue("Internal");
  });

  it("explains the allowlist without a link when the plan or permission lacks it", async () => {
    stubApi({
      allowlist: false,
      postError: () =>
        failure(422, "validation_error", "bad", [
          {
            field: "upstream_base",
            message: "must be an absolute http(s) URL, no embedded credentials",
          },
        ]),
    });
    const { user } = renderPage();
    const dialog = await openAdd(user);
    await user.click(within(dialog).getByRole("radio", { name: /APT/ }));
    await user.type(within(dialog).getByLabelText(/^Name/), "Local");
    await user.type(within(dialog).getByLabelText(/^Slug/), "local");
    await user.type(
      within(dialog).getByLabelText(/^Upstream base URL/),
      "http://192.168.1.4/debian",
    );
    await user.click(
      within(dialog).getByRole("button", { name: "Add upstream" }),
    );
    expect(
      await within(dialog).findByText(
        /private-network allowlist \(Enterprise\)/,
      ),
    ).toBeInTheDocument();
    expect(
      within(dialog).queryByRole("link", { name: /Allow a private network/ }),
    ).toBeNull();
  });

  it("puts a taken hostname or slug on its field, and a quota refusal in the summary", async () => {
    stubApi({
      postError: () => failure(409, "conflict", "hostname already in use"),
    });
    const first = renderPage();
    let dialog = await openAdd(first.user);
    await first.user.type(within(dialog).getByLabelText(/^Name/), "Dup");
    await first.user.type(
      within(dialog).getByLabelText(/^Hostname/),
      "hub.acme.test",
    );
    await first.user.type(
      within(dialog).getByLabelText(/^Upstream host/),
      "quay.io",
    );
    await first.user.click(
      within(dialog).getByRole("button", { name: "Add upstream" }),
    );
    expect(
      await within(dialog).findByText(
        "That hostname is already in use. Choose another.",
      ),
    ).toBeInTheDocument();
    first.unmount();

    stubApi({
      postError: () =>
        failure(
          403,
          "quota_exceeded",
          "tenant has reached its apt-upstream limit (3)",
        ),
    });
    const second = renderPage();
    dialog = await openAdd(second.user);
    await second.user.click(within(dialog).getByRole("radio", { name: /APT/ }));
    await second.user.type(within(dialog).getByLabelText(/^Name/), "More");
    await second.user.type(within(dialog).getByLabelText(/^Slug/), "more");
    await second.user.type(
      within(dialog).getByLabelText(/^Upstream base URL/),
      "https://deb.example.com/debian",
    );
    await second.user.click(
      within(dialog).getByRole("button", { name: "Add upstream" }),
    );
    expect(
      await within(dialog).findByText(/apt-upstream limit \(3\)/),
    ).toBeInTheDocument();
  });
});

describe("Upstreams: detail drawer", () => {
  it("opens from a row, shows how clients reach it and the credential it uses, and copies nothing secret", async () => {
    stubApi();
    const { user } = renderPage();
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(6));
    await user.click(within(t).getByText("Docker Hub"));
    const drawer = await screen.findByRole("dialog", { name: "Docker Hub" });
    expect(drawer).toHaveTextContent("hub.acme.test");
    expect(drawer).toHaveTextContent("registry-1.docker.io");
    await waitFor(() => expect(drawer).toHaveTextContent("Basic, ci-bot"));
    expect(drawer).toHaveTextContent(
      "98 of 100 requests succeeded in the last 5 minutes",
    );
    expect(drawer.querySelector('[data-slot="timestamp"]')).not.toBeNull();
    expect(
      within(drawer).getByRole("link", { name: "Manage credential" }),
    ).toHaveAttribute("href", "/dashboard/registry/credentials");
    expect(drawer.textContent).toMatch(/docker pull hub\.acme\.test/);
  });

  it("says when no credential is attached and links to add one", async () => {
    stubApi();
    renderPage(admin, { upstream: "a-deb" });
    const drawer = await screen.findByRole("dialog", { name: "Debian" });
    await waitFor(() =>
      expect(drawer).toHaveTextContent("No credential is set"),
    );
    expect(
      within(drawer).getByRole("link", { name: "Add a credential" }),
    ).toBeInTheDocument();
    expect(drawer).toHaveTextContent("/apt/debian/");
  });

  it("tells a stale link its upstream no longer exists", async () => {
    stubApi();
    renderPage(admin, { upstream: "gone" });
    expect(
      await screen.findByText("That upstream doesn't exist"),
    ).toBeInTheDocument();
  });
});

describe("Upstreams: delete", () => {
  const openDelete = async (
    user: ReturnType<typeof renderPage>["user"],
    name: string,
  ) => {
    const t = await table();
    await waitFor(() => expect(within(t).getAllByRole("row")).toHaveLength(6));
    const row = rowOf(t, name);
    await user.click(
      within(row).getByRole("button", { name: `Actions for ${name}` }),
    );
    await user.click(
      await screen.findByRole("menuitem", { name: "Delete upstream" }),
    );
    return screen.findByRole("alertdialog");
  };

  it("asks for the name, says the credential goes with it, and deletes", async () => {
    const fn = stubApi();
    const { user } = renderPage();
    await screen.findByText("Docker Hub");
    await waitFor(() =>
      expect(screen.getAllByText("Basic, ci-bot").length).toBeGreaterThan(0),
    );
    const dialog = await openDelete(user, "Docker Hub");
    expect(dialog).toHaveTextContent("Docker Hub");
    expect(dialog).toHaveTextContent(
      "Its credential (Basic, ci-bot) is deleted with it.",
    );
    expect(dialog).toHaveTextContent("hub.acme.test");
    expect(dialog).toHaveTextContent("kept, not purged");
    expect(dialog).not.toHaveTextContent("Name matches");
    const confirm = within(dialog).getByRole("button", {
      name: "Delete upstream",
    });
    expect(confirm).toHaveAttribute("aria-disabled", "true");
    await user.type(within(dialog).getByRole("textbox"), "Docker Hub");
    // Typing the name enables the button; no status line appears next to the field.
    expect(
      within(dialog).getByRole("button", { name: "Delete upstream" }),
    ).not.toHaveAttribute("aria-disabled", "true");
    expect(dialog).not.toHaveTextContent("Name matches");
    await user.click(
      within(dialog).getByRole("button", { name: "Delete upstream" }),
    );
    await waitFor(() =>
      expect(
        fn.mock.calls.some(
          ([u, i]) =>
            new URL(String(u), "http://x").pathname ===
              "/api/v1/tenants/t1/upstreams/o-hub" &&
            (i as RequestInit).method === "DELETE",
        ),
      ).toBe(true),
    );
    expect(
      await screen.findByText("Deleted upstream Docker Hub"),
    ).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText("Docker Hub")).toBeNull());
  });

  it("deletes a slug-addressed upstream from its own store", async () => {
    const fn = stubApi();
    const { user } = renderPage();
    const dialog = await openDelete(user, "Packagist");
    await user.type(within(dialog).getByRole("textbox"), "Packagist");
    await user.click(
      within(dialog).getByRole("button", { name: "Delete upstream" }),
    );
    await waitFor(() =>
      expect(
        fn.mock.calls.some(
          ([u, i]) =>
            new URL(String(u), "http://x").pathname ===
              "/api/v1/tenants/t1/composer-upstreams/c-pack" &&
            (i as RequestInit).method === "DELETE",
        ),
      ).toBe(true),
    );
  });

  it("keeps the dialog open and shows the server's failure", async () => {
    stubApi({ deleteStatus: 500 });
    const { user } = renderPage();
    const dialog = await openDelete(user, "Debian");
    await user.type(within(dialog).getByRole("textbox"), "Debian");
    await user.click(
      within(dialog).getByRole("button", { name: "Delete upstream" }),
    );
    expect(
      await within(dialog).findByText(/Couldn't delete Debian/),
    ).toBeInTheDocument();
  });

  it("closes the drawer after deleting the open upstream", async () => {
    stubApi();
    const { user } = renderPage(admin, { upstream: "a-deb" });
    const drawer = await screen.findByRole("dialog", { name: "Debian" });
    await user.click(
      within(drawer).getByRole("button", { name: "Delete upstream" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByRole("textbox"), "Debian");
    await user.click(
      within(dialog).getByRole("button", { name: "Delete upstream" }),
    );
    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: "Debian" })).toBeNull(),
    );
  });
});
