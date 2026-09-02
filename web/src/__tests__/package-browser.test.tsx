import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor } from "@testing-library/react";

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

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

describe("PackageBrowser", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders the empty state when nothing is cached yet", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(jsonResponse({ data: [], meta: { has_more: false } })),
    );

    renderWithProviders(<PackageBrowser />);

    await waitFor(() => {
      expect(screen.getByText("Nothing cached yet")).toBeInTheDocument();
    });
  });

  it("renders a row per cached artifact and links to its detail page", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        jsonResponse({
          data: [
            {
              ecosystem: "npm",
              name: "left-pad",
              version: "1.3.0",
              path: "",
              size_bytes: 1024,
              cached_at: "2026-09-01T00:00:00Z",
              last_accessed_at: "2026-09-02T00:00:00Z",
              download_count: 3,
            },
          ],
          meta: { has_more: false },
        }),
      ),
    );

    renderWithProviders(<PackageBrowser />);

    await waitFor(() => {
      expect(screen.getByText("left-pad")).toBeInTheDocument();
    });
    const link = screen.getByText("left-pad").closest("a");
    expect(link?.getAttribute("href")).toBe("/packages/detail");
  });

  it("shows a Load more button only when the page reports has_more", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        jsonResponse({
          data: [
            {
              ecosystem: "npm",
              name: "left-pad",
              version: "1.3.0",
              path: "",
              size_bytes: 1024,
              cached_at: "2026-09-01T00:00:00Z",
              last_accessed_at: "2026-09-02T00:00:00Z",
              download_count: 3,
            },
          ],
          meta: { has_more: true, next_cursor: "abc" },
        }),
      ),
    );

    renderWithProviders(<PackageBrowser />);

    await waitFor(() => {
      expect(screen.getByText("Load more")).toBeInTheDocument();
    });
  });
});
