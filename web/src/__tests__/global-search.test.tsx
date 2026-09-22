import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor, fireEvent, within } from "@testing-library/react";

import { GlobalSearch } from "@/components/global-search";
import { renderWithProviders } from "@/test/render";

const navigate = vi.fn();

vi.mock("@tanstack/react-router", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("@tanstack/react-router")>();
  return {
    ...actual,
    Link: ({
      to,
      children,
      onClick,
    }: {
      to: string;
      children: React.ReactNode;
      onClick?: () => void;
    }) => (
      <a href={to} onClick={onClick}>
        {children}
      </a>
    ),
    useNavigate: () => navigate,
  };
});

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

function stubFetch(packages: unknown[] = []) {
  const fetchMock = vi.fn().mockImplementation((url: string) => {
    if (String(url).includes("/artifacts")) {
      return Promise.resolve(jsonResponse({ data: packages, meta: { has_more: false } }));
    }
    return Promise.resolve(jsonResponse({ data: [] }));
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

// Types into the box and waits for the debounced dropdown to actually
// settle (not just appear) — a plain screen.getByText(query) resolves
// too early, since the query text itself is also what SearchInput's own
// chip overlay shows immediately, synchronously, well before the
// debounced fetch/dropdown exist at all; and the listbox itself renders
// its "Searching…" loading row before the fetch resolves.
async function search(query: string) {
  fireEvent.change(screen.getByPlaceholderText(/Search packages/), {
    target: { value: query },
  });
  const listbox = await screen.findByRole("listbox", {}, { timeout: 1000 });
  await waitFor(() => expect(within(listbox).queryByText("Searching…")).not.toBeInTheDocument());
  return listbox;
}

describe("GlobalSearch", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    navigate.mockClear();
  });

  it("shows no dropdown until something is typed", () => {
    stubFetch();
    renderWithProviders(<GlobalSearch />);
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  });

  it("debounces: doesn't fetch on every keystroke, only after typing pauses", async () => {
    const fetchMock = stubFetch();
    renderWithProviders(<GlobalSearch />);

    fireEvent.change(screen.getByPlaceholderText(/Search packages/), {
      target: { value: "left-pad" },
    });

    // Immediately after typing, nothing has fired yet.
    expect(fetchMock).not.toHaveBeenCalled();

    await waitFor(() => expect(fetchMock).toHaveBeenCalled(), { timeout: 1000 });
  });

  it("shows matching packages in a dropdown, each linking straight to its detail page", async () => {
    stubFetch([
      { ecosystem: "npm", name: "left-pad", version_count: 12, last_accessed_at: "2026-09-02T00:00:00Z" },
    ]);
    renderWithProviders(<GlobalSearch />);

    const listbox = await search("left-pad");

    const row = within(listbox).getByText("left-pad");
    expect(row.closest("a")?.getAttribute("href")).toBe("/packages");
  });

  it("shows 'No matching packages' once the search resolves empty", async () => {
    stubFetch([]);
    renderWithProviders(<GlobalSearch />);

    const listbox = await search("nothing-like-this");

    expect(within(listbox).getByText("No matching packages.")).toBeInTheDocument();
  });

  it("closes the dropdown after clicking a suggestion", async () => {
    stubFetch([{ ecosystem: "npm", name: "left-pad", version_count: 1, last_accessed_at: "2026-09-02T00:00:00Z" }]);
    renderWithProviders(<GlobalSearch />);

    const listbox = await search("left-pad");
    fireEvent.click(within(listbox).getByText("left-pad"));

    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  });

  it("pressing Enter runs a full search instead of picking a suggestion", async () => {
    stubFetch([{ ecosystem: "npm", name: "left-pad", version_count: 1, last_accessed_at: "2026-09-02T00:00:00Z" }]);
    renderWithProviders(<GlobalSearch />);

    await search("left-pad");
    fireEvent.keyDown(screen.getByPlaceholderText(/Search packages/), { key: "Enter" });

    expect(navigate).toHaveBeenCalledWith({
      to: "/packages",
      search: { q: "left-pad" },
    });
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  });

  it("clicking 'See all results' runs the same full search", async () => {
    stubFetch([{ ecosystem: "npm", name: "left-pad", version_count: 1, last_accessed_at: "2026-09-02T00:00:00Z" }]);
    renderWithProviders(<GlobalSearch />);

    const listbox = await search("left-pad");
    fireEvent.click(within(listbox).getByText(/See all results for/));

    expect(navigate).toHaveBeenCalledWith({
      to: "/packages",
      search: { q: "left-pad" },
    });
  });

  it("closes the dropdown on Escape", async () => {
    stubFetch([{ ecosystem: "npm", name: "left-pad", version_count: 1, last_accessed_at: "2026-09-02T00:00:00Z" }]);
    renderWithProviders(<GlobalSearch />);

    await search("left-pad");
    fireEvent.keyDown(screen.getByPlaceholderText(/Search packages/), { key: "Escape" });

    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  });

  it("closes the dropdown on an outside click", async () => {
    stubFetch([{ ecosystem: "npm", name: "left-pad", version_count: 1, last_accessed_at: "2026-09-02T00:00:00Z" }]);
    renderWithProviders(
      <div>
        <GlobalSearch />
        <button type="button">outside</button>
      </div>,
    );

    await search("left-pad");
    fireEvent.pointerDown(screen.getByText("outside"));

    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  });

  it("shows a qualifier hint list on focus, even with nothing typed", () => {
    stubFetch();
    renderWithProviders(<GlobalSearch />);

    fireEvent.focus(screen.getByPlaceholderText(/Search packages/));

    const listbox = screen.getByRole("listbox");
    expect(within(listbox).getByText("Filter by")).toBeInTheDocument();
    expect(within(listbox).getByText("ecosystem:")).toBeInTheDocument();
    expect(within(listbox).getByText("Package ecosystem")).toBeInTheDocument();
  });

  it("suggests matching qualifier keys while typing a bare prefix, and clicking one completes it", () => {
    stubFetch();
    renderWithProviders(<GlobalSearch />);

    const input = screen.getByPlaceholderText(/Search packages/) as HTMLInputElement;
    fireEvent.change(input, { target: { value: "eco" } });

    const listbox = screen.getByRole("listbox");
    expect(within(listbox).getByText("ecosystem:")).toBeInTheDocument();
    // "eco" matches no real package name/qualifier, so nothing else renders.
    expect(within(listbox).queryByText("No matching packages.")).not.toBeInTheDocument();

    fireEvent.click(within(listbox).getByText("ecosystem:"));

    expect(input.value).toBe("ecosystem:");
    // Stays open, ready for the next suggestion — not treated like picking
    // a package result.
    expect(screen.getByRole("listbox")).toBeInTheDocument();
  });

  it("suggests matching ecosystem values for a partial ecosystem: qualifier, and clicking one completes it", () => {
    stubFetch();
    renderWithProviders(<GlobalSearch />);

    const input = screen.getByPlaceholderText(/Search packages/) as HTMLInputElement;
    fireEvent.change(input, { target: { value: "ecosystem:np" } });

    const listbox = screen.getByRole("listbox");
    expect(within(listbox).getByText("npm")).toBeInTheDocument();

    fireEvent.click(within(listbox).getByText("npm"));

    expect(input.value).toBe("ecosystem:npm ");
  });

  it("does not show qualifier suggestions for an unremarkable free-text query", async () => {
    stubFetch([]);
    renderWithProviders(<GlobalSearch />);

    const listbox = await search("left-pad");

    expect(within(listbox).queryByText("Filter by")).not.toBeInTheDocument();
  });
});
