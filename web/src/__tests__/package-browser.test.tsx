import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor, fireEvent } from "@testing-library/react";

import { PackageBrowser } from "@/screens/package-browser";
import { renderWithProviders } from "@/test/render";

vi.mock("@tanstack/react-router", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("@tanstack/react-router")>();
  return {
    ...actual,
    Link: ({ to, children }: { to: string; children: React.ReactNode }) => (
      <a href={to}>{children}</a>
    ),
  };
});

// PackageDetail's own rendering (versions, checksums, governance, ...)
// is package-detail.test.tsx's job — mocked here to a bare marker so
// this file stays focused on PackageBrowser's own concerns: the
// empty/list/split state switch, facets, load-more, and routing a
// selection to the right pane at all.
vi.mock("@/screens/package-detail", () => ({
  PackageDetail: ({ params }: { params: { ecosystem: string; name: string } }) => (
    <div>Detail: {params.ecosystem}/{params.name}</div>
  ),
}));

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

// Routes a mocked fetch by URL substring — the split/list pane always
// queries credentials+bucket alongside the results list (UnselectedPane's
// own onboarding-gate probes), so every test needs all three answered,
// not just the one it cares about.
function stubFetch({
  packages = { data: [], meta: { has_more: false } },
  credentials = [{ id: "c1" }],
  bucketConfigured = true,
  // Answers UnselectedPane's separate "has this tenant cached anything
  // at all" probe (the /artifacts?limit=1 call) — defaults to whatever
  // `packages` says so tests that don't care about the distinction keep
  // working unchanged; pass explicitly to test them diverging (e.g. the
  // current search's filtered result is empty but the tenant's cache
  // as a whole isn't).
  hasAnyCached,
}: {
  packages?: unknown;
  credentials?: unknown[];
  bucketConfigured?: boolean;
  hasAnyCached?: boolean;
} = {}) {
  const fetchMock = vi.fn().mockImplementation((url: string) => {
    if (url.includes("/credentials")) return Promise.resolve(jsonResponse({ data: credentials }));
    if (url.includes("/bucket")) {
      return Promise.resolve(
        bucketConfigured
          ? jsonResponse({ bucket: "kurra-dev", region: "us-east-1" })
          : jsonResponse({ error: { code: "not_found", message: "no bucket configured" } }, 404),
      );
    }
    if (url.includes("/artifacts")) {
      if (url.includes("limit=1")) {
        const anyCached =
          hasAnyCached ?? ((packages as { data?: unknown[] })?.data?.length ?? 0) > 0;
        return Promise.resolve(
          jsonResponse({ data: anyCached ? [{ ecosystem: "npm", name: "x" }] : [], meta: { has_more: false } }),
        );
      }
      return Promise.resolve(jsonResponse(packages));
    }
    return Promise.resolve(jsonResponse({ data: [] }));
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

// Excludes UnselectedPane's own unfiltered "has this tenant cached
// anything at all" probe (limit=1, fired once at mount off a stable
// query key) — these tests are about the results list's own filtered
// search requests, not that separate onboarding-gate check.
function artifactsCallCount(fetchMock: ReturnType<typeof vi.fn>) {
  return fetchMock.mock.calls.filter(
    ([url]) => String(url).includes("/artifacts") && !String(url).includes("limit=1"),
  ).length;
}

describe("PackageBrowser", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  describe("before anything has been searched or selected", () => {
    it("shows a centered prompt, not the results list, and fetches nothing", async () => {
      const fetchMock = stubFetch();

      renderWithProviders(<PackageBrowser />);

      await waitFor(() => {
        expect(
          screen.getByText("Search for a package above, or browse by ecosystem below."),
        ).toBeInTheDocument();
      });
      // Only UnselectedPane's own onboarding-gate probes ran — the
      // filtered results list stays disabled until a search actually
      // happens (usePackages' own `enabled` flag).
      expect(artifactsCallCount(fetchMock)).toBe(0);
    });

    it("shows the cold-start checklist when the tenant has no credentials configured", async () => {
      stubFetch({ credentials: [], bucketConfigured: false });

      renderWithProviders(<PackageBrowser />);

      await waitFor(() => {
        expect(screen.getByText("Nothing to search yet")).toBeInTheDocument();
      });
      expect(screen.getByText("Connect object storage")).toBeInTheDocument();
      expect(screen.getByText("Add your first credential")).toBeInTheDocument();
      expect(screen.getByText("0 of 2 required")).toBeInTheDocument();
    });

    it("marks the checklist's storage step done when a bucket is already connected", async () => {
      stubFetch({ credentials: [], bucketConfigured: true });

      renderWithProviders(<PackageBrowser />);

      await waitFor(() => {
        expect(screen.getByText("1 of 2 required")).toBeInTheDocument();
      });
    });

    it("shows the quiet prompt, not the checklist, when the tenant already has cached artifacts despite incomplete onboarding", async () => {
      stubFetch({ credentials: [], bucketConfigured: false, hasAnyCached: true });

      renderWithProviders(<PackageBrowser />);

      await waitFor(() => {
        expect(
          screen.getByText("Search for a package above, or browse by ecosystem below."),
        ).toBeInTheDocument();
      });
      expect(screen.queryByText("Nothing to search yet")).not.toBeInTheDocument();
    });

    it("clicking an ecosystem pill alone, with no query typed anywhere, starts a search and shows the results list", async () => {
      const fetchMock = stubFetch({
        packages: {
          data: [
            {
              ecosystem: "npm",
              name: "left-pad",
              version_count: 12,
              last_accessed_at: "2026-09-02T00:00:00Z",
              download_count: 30,
            },
          ],
          meta: { has_more: false },
        },
      });

      renderWithProviders(<PackageBrowser />);
      await waitFor(() =>
        expect(
          screen.getByText("Search for a package above, or browse by ecosystem below."),
        ).toBeInTheDocument(),
      );
      expect(artifactsCallCount(fetchMock)).toBe(0);

      fireEvent.click(screen.getByRole("button", { name: "npm" }));

      await waitFor(() => expect(screen.getByText("left-pad")).toBeInTheDocument());
      expect(artifactsCallCount(fetchMock)).toBe(1);
      const lastCall = fetchMock.mock.calls
        .filter(([url]) => String(url).includes("/artifacts"))
        .at(-1)?.[0] as string;
      expect(lastCall).toContain("ecosystem=npm");
    });
  });

  describe("once a query has been searched", () => {
    it("shows a full-width results list, with no search box and no detail pane, on this screen", async () => {
      stubFetch({
        packages: {
          data: [
            {
              ecosystem: "npm",
              name: "left-pad",
              version_count: 12,
              last_accessed_at: "2026-09-02T00:00:00Z",
              download_count: 30,
            },
          ],
          meta: { has_more: false },
        },
      });

      renderWithProviders(<PackageBrowser query="left-pad" />);

      await waitFor(() => {
        expect(screen.getByText("left-pad")).toBeInTheDocument();
      });
      expect(screen.getByText("12 versions")).toBeInTheDocument();
      expect(screen.getByText(/for "left-pad"/)).toBeInTheDocument();
      // The on-page search box was removed — GlobalSearch (the header)
      // is the only way to change the query now.
      expect(screen.queryByPlaceholderText(/Search packages/)).not.toBeInTheDocument();
      expect(screen.queryByText(/^Detail:/)).not.toBeInTheDocument();

      const link = screen.getByText("left-pad").closest("a");
      expect(link?.getAttribute("href")).toBe("/packages");
    });

    it("translates key:value qualifiers in the query prop into request query params", async () => {
      const fetchMock = stubFetch();

      renderWithProviders(
        <PackageBrowser query="left ecosystem:npm -ecosystem:docker size:>10mb" />,
      );

      await waitFor(() => expect(artifactsCallCount(fetchMock)).toBe(1));
      const lastCall = fetchMock.mock.calls
        .filter(([url]) => String(url).includes("/artifacts"))
        .at(-1)?.[0] as string;
      expect(lastCall).toContain("name=left");
      expect(lastCall).toContain("ecosystem=npm");
      expect(lastCall).toContain("not_ecosystem=docker");
      expect(lastCall).toContain("min_size_bytes=10485760");
    });

    it("shows a Load more button only when the page reports has_more", async () => {
      stubFetch({
        packages: {
          data: [
            {
              ecosystem: "npm",
              name: "left-pad",
              version_count: 1,
              last_accessed_at: "2026-09-02T00:00:00Z",
              download_count: 3,
            },
          ],
          meta: { has_more: true, next_cursor: "abc" },
        },
      });

      renderWithProviders(<PackageBrowser query="left-pad" />);

      await waitFor(() => {
        expect(screen.getByText("Load more")).toBeInTheDocument();
      });
    });

    it("toggles an ecosystem facet pill on click and includes it in the next request, on top of the existing query", async () => {
      const fetchMock = stubFetch();
      renderWithProviders(<PackageBrowser query="left-pad" />);
      await waitFor(() => expect(artifactsCallCount(fetchMock)).toBe(1));

      fireEvent.click(screen.getByRole("button", { name: "npm" }));

      await waitFor(() => expect(artifactsCallCount(fetchMock)).toBe(2));
      const lastCall = fetchMock.mock.calls
        .filter(([url]) => String(url).includes("/artifacts"))
        .at(-1)?.[0] as string;
      expect(lastCall).toContain("ecosystem=npm");
    });

    it("shows 'No matching packages' when the search comes back empty", async () => {
      stubFetch();

      renderWithProviders(<PackageBrowser query="left-pad" />);

      await waitFor(() => {
        expect(screen.getByText("No matching packages")).toBeInTheDocument();
      });
    });
  });

  describe("once a package is selected", () => {
    it("renders the split pane's detail side instead of the prompt", async () => {
      stubFetch();

      renderWithProviders(<PackageBrowser selected={{ ecosystem: "npm", name: "left-pad" }} />);

      await waitFor(() => {
        expect(screen.getByText("Detail: npm/left-pad")).toBeInTheDocument();
      });
      expect(
        screen.queryByText("Search for a package above, or browse by ecosystem below."),
      ).not.toBeInTheDocument();
    });

    it("still fetches and shows the results list alongside the detail pane, even with no query (a direct/deep link)", async () => {
      const fetchMock = stubFetch({
        packages: {
          data: [
            {
              ecosystem: "npm",
              name: "left-pad",
              version_count: 12,
              last_accessed_at: "2026-09-02T00:00:00Z",
              download_count: 30,
            },
          ],
          meta: { has_more: false },
        },
      });

      renderWithProviders(<PackageBrowser selected={{ ecosystem: "npm", name: "left-pad" }} />);

      await waitFor(() => expect(artifactsCallCount(fetchMock)).toBe(1));
      expect(screen.getByText("Detail: npm/left-pad")).toBeInTheDocument();
      // The linked package's own ecosystem pill is pre-seeded active.
      expect(screen.getByRole("button", { name: "npm" })).toHaveAttribute("aria-pressed", "true");
    });
  });
});
