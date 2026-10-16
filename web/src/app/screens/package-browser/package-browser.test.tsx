import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { axe, renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import { PACKAGE_SEARCH_ECOSYSTEMS } from "../../lib/types-packages";
import { PackageBrowser, type PackageBrowserProps } from "./package-browser";

// The browser tests cover the browser; the real pane (own queries) has its own tests. A stand-in that prints
// the coordinates keeps these assertions on the seam's props.
vi.mock("../package-detail", () => ({
  PackageDetailPane: (p: {
    ecosystem: string;
    name: string;
    version?: string;
    path?: string;
  }) => (
    <dl>
      <dd data-testid="detail-ecosystem">{p.ecosystem}</dd>
      <dd data-testid="detail-name">{p.name}</dd>
      <dd data-testid="detail-version">{p.version ?? "none"}</dd>
      <dd data-testid="detail-path">{p.path ?? "none"}</dd>
    </dl>
  ),
}));

const me: Me = {
  user_id: "u1",
  role: "admin",
  permissions: [
    "registries:read",
    "service_principals:read",
    "bucket:read",
    "registries:admin",
    "service_principals:write",
  ],
  tenant: { id: "t1", name: "Acme", slug: "acme", max_upstreams: 5 },
  organization: { id: "o1", name: "Org" },
  org_role: null,
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

// The visible input holds the run under the caret; the hidden `q` input mirrors the whole query text.
const queryText = () =>
  (document.querySelector('input[name="q"]') as HTMLInputElement).value;

const row = (name: string, ecosystem = "npm") => ({
  ecosystem,
  hosted: false,
  name,
  version_count: 3,
  last_accessed_at: new Date().toISOString(),
  download_count: 1,
});

interface World {
  packages?: ReturnType<typeof row>[];
  /** The tenant's active mirror registries (GET .../registries?kind=mirror). */
  mirrors?: unknown[];
  tokens?: unknown[];
  bucket404?: boolean;
  fail?: boolean;
  /** Serve the packages in cursor pages of this size. */
  pageSize?: number;
}

function stubApi(world: World = {}) {
  const {
    packages = [row("lodash"), row("requests", "pypi")],
    mirrors = [],
    tokens = [],
  } = world;
  const fn = vi.fn(async (input: string) => {
    const url = new URL(input, "http://x");
    if (url.pathname.endsWith("/artifacts")) {
      if (world.fail)
        return json({ error: { code: "internal", message: "boom" } }, 500);
      if (world.pageSize) {
        const from = Number(url.searchParams.get("cursor")) || 0;
        const to = from + world.pageSize;
        return json({
          data: packages.slice(from, to),
          meta:
            to < packages.length
              ? { has_more: true, next_cursor: String(to) }
              : { has_more: false },
        });
      }
      const limit = Number(url.searchParams.get("limit")) || 50;
      return json({
        data: packages.slice(0, limit),
        meta: { has_more: false },
      });
    }
    if (url.pathname.endsWith("/registries"))
      return json({ data: mirrors, meta: { has_more: false } });
    if (url.pathname.endsWith("/counts"))
      return json({ tokens: tokens.length });
    if (url.pathname.endsWith("/bucket")) {
      return world.bucket404
        ? json({ error: { code: "not_found", message: "none" } }, 404)
        : json({ bucket: "b" });
    }
    return json({}, 404);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

// Holds the committed query like the route's `q` does, so a pill click's rewrite comes back as the prop.
function Stateful(props: PackageBrowserProps) {
  const [query, setQuery] = useState(props.query);
  return (
    <PackageBrowser
      {...props}
      query={query}
      onQueryChange={(q) => {
        setQuery(q);
        props.onQueryChange?.(q);
      }}
    />
  );
}

function renderBrowser(props: PackageBrowserProps = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={me}>
        <Stateful {...props} />
      </AuthProvider>
    </QueryClientProvider>,
  );
}

afterEach(() => vi.unstubAllGlobals());

describe("unselected", () => {
  it("shows the prompt and the ecosystem toggles for a tenant with cached packages", async () => {
    stubApi();
    renderBrowser();
    expect(
      await screen.findByText(
        /Search for a package by name, or select an ecosystem/,
      ),
    ).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "npm" })).toHaveAttribute(
      "aria-pressed",
      "false",
    );
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  });

  it("does not search until something is typed or picked", async () => {
    const fn = stubApi();
    renderBrowser();
    await screen.findByText(
      /Search for a package by name, or select an ecosystem/,
    );
    const searches = fn.mock.calls.filter(([u]) =>
      new URL(u, "http://x").searchParams.has("name"),
    );
    expect(searches).toHaveLength(0);
  });

  it("shows the cold-start checklist for an empty tenant, with the bucket warning", async () => {
    stubApi({ packages: [], bucket404: true });
    renderBrowser();
    expect(await screen.findByText("Get started")).toBeInTheDocument();
    expect(screen.getByText("0 of 3 steps done")).toBeInTheDocument();
    expect(
      await screen.findByText("No object storage is configured"),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "npm" }),
    ).not.toBeInTheDocument();
  });

  it("counts real mirrors and tokens as progress", async () => {
    stubApi({
      packages: [],
      mirrors: [{ id: "m" }],
      tokens: [{ id: "k" }],
    });
    renderBrowser();
    expect(await screen.findByText("2 of 3 steps done")).toBeInTheDocument();
  });

  it("marks add-upstream unavailable when the user cannot administer registries", async () => {
    stubApi({ packages: [] });
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    renderWithProviders(
      <QueryClientProvider client={client}>
        <AuthProvider me={{ ...me, permissions: [] }}>
          <PackageBrowser />
        </AuthProvider>
      </QueryClientProvider>,
    );
    expect(
      (await screen.findAllByText("Needs the registries:admin permission."))
        .length,
    ).toBeGreaterThan(0);
  });

  it("has no axe violations", async () => {
    stubApi();
    const { container } = renderBrowser();
    await screen.findByText(
      /Search for a package by name, or select an ecosystem/,
    );
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("results", () => {
  it("lists rows with name, ecosystem, version count and relative time", async () => {
    stubApi();
    renderBrowser({ query: "l" });
    const option = await screen.findByRole("option", { name: /lodash/ });
    expect(within(option).getByText(/3 versions/)).toBeInTheDocument();
    expect(
      within(option).getByText("Last accessed just now"),
    ).toBeInTheDocument();
    expect(screen.getByText("2 packages")).toBeInTheDocument();
    expect(screen.queryByText(/for "l"/)).toBeNull();
  });

  it("shows the searching status only after the 300ms loading delay", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => new Promise<Response>(() => {})),
    );
    renderBrowser({ query: "l" });
    expect(screen.queryByText("Searching packages")).toBeNull();
    expect(await screen.findByText("Searching packages")).toBeInTheDocument();
  });

  it("styles each package name as a link, in the brand colour and underlined on hover", async () => {
    stubApi();
    renderBrowser({ query: "l" });
    const row = await screen.findByRole("option", { name: /lodash/ });
    const name = within(row).getByText("lodash");
    expect(name).toHaveClass("text-brand", "group-hover/li:underline");
    expect(row).toHaveClass("cursor-pointer");
  });

  it("uses compact density for the list", async () => {
    stubApi();
    renderBrowser({ query: "l" });
    const list = await screen.findByRole("listbox", { name: "Packages" });
    expect(list).toHaveAttribute("data-density", "compact");
  });

  it("shows neither the pills nor an Ecosystem filter once results are showing", async () => {
    stubApi();
    renderBrowser({ query: "l ecosystem:npm ecosystem:pypi" });
    await screen.findByRole("option", { name: /lodash/ });
    expect(screen.queryByRole("button", { name: "PyPI" })).toBeNull();
    expect(
      screen.queryByRole("list", { name: "Filter by ecosystem" }),
    ).toBeNull();
    expect(
      screen.queryByRole("combobox", { name: "Filter by ecosystem" }),
    ).toBeNull();
    expect(
      document.querySelector('[data-slot="package-browser-ecosystem-filter"]'),
    ).toBeNull();
  });

  it("sends a qualifier query as discrete params", async () => {
    const fn = stubApi();
    renderBrowser({ query: "ecosystem:pypi requests" });
    await screen.findByRole("option", { name: /lodash/ });
    const url = new URL(
      fn.mock.calls.find(([u]) => u.includes("ecosystem="))![0],
      "http://x",
    );
    expect(url.searchParams.get("ecosystem")).toBe("pypi");
    expect(url.searchParams.get("name")).toBe("requests");
  });

  it("offers a chip for every ecosystem the search accepts, apt included", async () => {
    stubApi();
    renderBrowser();
    const chips = await screen.findByRole("list", {
      name: "Filter by ecosystem",
    });
    const labels = within(chips)
      .getAllByRole("button")
      .map((b) => b.textContent);
    expect(labels).toHaveLength(PACKAGE_SEARCH_ECOSYSTEMS.length);
    expect(labels).toContain("apt");
  });

  it("a pill click writes the qualifier into the search text and searches", async () => {
    const fn = stubApi();
    const onQueryChange = vi.fn();
    const { user } = renderBrowser({ onQueryChange });
    await user.click(await screen.findByRole("button", { name: "PyPI" }));
    await screen.findByRole("option", { name: /lodash/ });
    expect(onQueryChange).toHaveBeenLastCalledWith("ecosystem:pypi");
    expect(queryText()).toBe("ecosystem:pypi");
    expect(
      fn.mock.calls.some(
        ([u]) =>
          new URL(u, "http://x").searchParams.get("ecosystem") === "pypi",
      ),
    ).toBe(true);
  });

  it("removing the last chip of an otherwise empty query clears q and returns to the landing state", async () => {
    stubApi();
    const onQueryChange = vi.fn();
    const { user } = renderBrowser({ query: "ecosystem:npm", onQueryChange });
    await screen.findByRole("option", { name: /lodash/ });
    await user.click(
      screen.getByRole("button", { name: "Remove ecosystem:npm" }),
    );
    expect(onQueryChange).toHaveBeenLastCalledWith(undefined);
    expect(
      await screen.findByText(
        /Search for a package by name, or select an ecosystem/,
      ),
    ).toBeInTheDocument();
  });

  it("applies a pill to what is typed but not yet committed", async () => {
    stubApi();
    const { user } = renderBrowser();
    await user.type(await screen.findByRole("searchbox"), "left pad");
    await user.click(await screen.findByRole("button", { name: "npm" }));
    expect(queryText()).toBe("left pad ecosystem:npm");
  });

  it("shows qualifiers as chips in the field and a chip's x removes it, commits and moves the filter", async () => {
    const fn = stubApi();
    const onQueryChange = vi.fn();
    const { user } = renderBrowser({
      query: "react ecosystem:npm ecosystem:pypi -ecosystem:docker",
      onQueryChange,
    });
    const field = await screen.findByRole("search");
    expect(
      within(field)
        .getAllByRole("listitem")
        .map((c) => c.textContent),
    ).toEqual(["ecosystem:npm", "ecosystem:pypi", "-ecosystem:docker"]);
    await user.click(
      within(field).getByRole("button", { name: "Remove ecosystem:npm" }),
    );
    expect(onQueryChange).toHaveBeenLastCalledWith(
      "react ecosystem:pypi -ecosystem:docker",
    );
    await waitFor(() =>
      expect(
        fn.mock.calls.some(
          ([u]) =>
            new URL(u, "http://x").searchParams.get("ecosystem") === "pypi",
        ),
      ).toBe(true),
    );
  });

  it("marks an unknown or malformed qualifier instead of silently searching it as text", async () => {
    stubApi();
    renderBrowser({ query: "ecosystem:cobol size:abc foo:bar" });
    expect(
      await screen.findByText(/ecosystem:cobol isn't valid for Ecosystem/),
    ).toBeInTheDocument();
    expect(screen.getByText(/size:abc isn't valid for/)).toBeInTheDocument();
    expect(screen.getByText(/foo:bar isn't a filter/)).toBeInTheDocument();
  });

  it("shows the empty state with a way back", async () => {
    stubApi({ packages: [] });
    const onQueryChange = vi.fn();
    const { user } = renderBrowser({ query: "nothing", onQueryChange });
    expect(await screen.findByText("No matching packages")).toBeInTheDocument();
    expect(
      screen.getByText(/kurra lists packages it has cached/),
    ).toBeInTheDocument();
    expect(screen.queryByText(/nothing/)).toBeNull();
    await user.click(
      screen.getByRole("button", { name: "Clear search and filters" }),
    );
    expect(onQueryChange).toHaveBeenCalledWith(undefined);
  });

  it("shows the error with Retry", async () => {
    stubApi({ fail: true });
    renderBrowser({ query: "x" });
    expect(
      await screen.findByText("Couldn't load packages", {}, { timeout: 3000 }),
    ).toBeInTheDocument();
    expect(screen.queryByText(/boom/)).toBeNull();
    expect(
      screen.getByRole("button", { name: "Try again" }),
    ).toBeInTheDocument();
  });

  it("calls onSelect on click and on Enter, not on arrow keys", async () => {
    stubApi();
    const onSelect = vi.fn();
    const { user } = renderBrowser({ query: "l", onSelect });
    const first = await screen.findByRole("option", { name: /lodash/ });
    first.focus();
    await user.keyboard("{ArrowDown}");
    expect(onSelect).not.toHaveBeenCalled();
    await user.keyboard("{Enter}");
    expect(onSelect).toHaveBeenCalledWith(
      expect.objectContaining({ ecosystem: "pypi", name: "requests" }),
    );
    await user.click(first);
    expect(onSelect).toHaveBeenLastCalledWith(
      expect.objectContaining({ name: "lodash" }),
    );
  });

  it("marks a hosted package's row, and opens it as hosted", async () => {
    stubApi({
      packages: [
        row("idna", "pypi"),
        { ...row("idna", "pypi"), hosted: true, version_count: 2 },
      ],
    });
    const onSelect = vi.fn();
    const { user } = renderBrowser({ query: "idna", onSelect });
    const options = await screen.findAllByRole("option", { name: /idna/ });
    expect(options).toHaveLength(2);
    expect(within(options[0]!).queryByText(/Hosted/)).toBeNull();
    expect(within(options[1]!).getByText(/Hosted/)).toBeInTheDocument();
    await user.click(options[1]!);
    expect(onSelect).toHaveBeenLastCalledWith(
      expect.objectContaining({
        ecosystem: "pypi",
        name: "idna",
        hosted: true,
      }),
    );
    await user.click(options[0]!);
    expect(onSelect).toHaveBeenLastCalledWith(
      expect.objectContaining({ ecosystem: "pypi", hosted: false }),
    );
  });

  it("commits the search field on Enter", async () => {
    stubApi();
    const onQueryChange = vi.fn();
    const { user } = renderBrowser({ onQueryChange });
    await user.type(
      await screen.findByRole("searchbox", { name: "Search packages" }),
      "left pad{Enter}",
    );
    expect(onQueryChange).toHaveBeenCalledWith("left pad");
  });

  it("has no axe violations", async () => {
    stubApi();
    const { container } = renderBrowser({ query: "l" });
    await screen.findByRole("option", { name: /lodash/ });
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("selected", () => {
  it("hides the ecosystem pills in the split view", async () => {
    stubApi();
    renderBrowser({
      query: "l",
      selected: { ecosystem: "npm", name: "lodash" },
    });
    await screen.findByTestId("detail-name");
    expect(
      screen.queryByRole("list", { name: "Filter by ecosystem" }),
    ).toBeNull();
  });

  it("renders the detail pane with the selected coordinates and marks the row", async () => {
    stubApi();
    renderBrowser({
      query: "l",
      selected: {
        ecosystem: "npm",
        name: "lodash",
        version: "4.17.21",
        path: "p",
      },
    });
    expect(await screen.findByTestId("detail-name")).toHaveTextContent(
      "lodash",
    );
    expect(screen.getByTestId("detail-version")).toHaveTextContent("4.17.21");
    expect(screen.getByTestId("detail-path")).toHaveTextContent("p");
    await waitFor(() =>
      expect(screen.getByRole("option", { name: /lodash/ })).toHaveAttribute(
        "aria-selected",
        "true",
      ),
    );
  });

  // A mirror's package and a hosted package of the same name are different: only the hosted row is marked
  // selected, and the pane is handed the hosted package's catalog id.
  it("selects the hosted package of a name, not the mirror's, and hands the pane its catalog id", async () => {
    stubApi({
      packages: [
        row("idna", "pypi"),
        { ...row("idna", "pypi"), hosted: true },
      ],
    });
    renderBrowser({
      selected: { ecosystem: "pypi", hosted: true, name: "idna" },
    });
    expect(await screen.findByTestId("detail-ecosystem")).toHaveTextContent(
      "pypi-published",
    );
    // A deep link with no query starts the search with the package's own ecosystem and scope.
    await waitFor(() => expect(queryText()).toBe("ecosystem:pypi hosted:true"));
    const options = await screen.findAllByRole("option", { name: /idna/ });
    await waitFor(() => {
      expect(options[0]).toHaveAttribute("aria-selected", "false");
      expect(options[1]).toHaveAttribute("aria-selected", "true");
    });
  });

  it("keeps Load more as the last item of the scrolling list while a package is selected, and it pages", async () => {
    const packages = Array.from({ length: 30 }, (_, i) => row(`pkg-${i}`));
    const fn = stubApi({ packages, pageSize: 20 });
    const { user } = renderBrowser({
      query: "pkg",
      selected: { ecosystem: "npm", name: "pkg-0" },
    });
    await screen.findByTestId("detail-name");
    const list = document.querySelector(
      '[data-slot="package-browser-list"]',
    ) as HTMLElement;
    const more = await within(list).findByRole("button", {
      name: "Load more packages",
    });
    // In the list's own scroll container, after every row: nothing between the last row and the button.
    const scroller = more.closest("div.overflow-y-auto");
    expect(scroller).not.toBeNull();
    const rows = within(list).getAllByRole("option");
    expect(rows).toHaveLength(20);
    expect(
      rows[rows.length - 1]!.compareDocumentPosition(more) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    await user.click(more);
    await waitFor(() =>
      expect(within(list).getAllByRole("option")).toHaveLength(30),
    );
    const cursors = fn.mock.calls
      .map(([u]) => new URL(u as string, "http://x"))
      .filter((u) => u.pathname.endsWith("/artifacts"))
      .map((u) => u.searchParams.get("cursor"));
    expect(cursors).toEqual([null, "20"]);
    expect(
      within(list).queryByRole("button", { name: "Load more packages" }),
    ).toBeNull();
  });

  it("opens the split view from a deep link with no query, seeding the ecosystem qualifier into the text", async () => {
    const fn = stubApi();
    renderBrowser({ selected: { ecosystem: "npm", name: "lodash" } });
    expect(await screen.findByTestId("detail-name")).toBeInTheDocument();
    expect(queryText()).toBe("ecosystem:npm");
    expect(screen.queryByRole("button", { name: "npm" })).toBeNull();
    await waitFor(() =>
      expect(fn.mock.calls.some(([u]) => u.includes("ecosystem=npm"))).toBe(
        true,
      ),
    );
  });

  it("offers Back to results, which clears the selection", async () => {
    stubApi();
    const onClearSelection = vi.fn();
    const { user } = renderBrowser({
      selected: { ecosystem: "npm", name: "lodash" },
      onClearSelection,
    });
    await user.click(
      await screen.findByRole("button", { name: "Back to results" }),
    );
    expect(onClearSelection).toHaveBeenCalled();
  });
});
