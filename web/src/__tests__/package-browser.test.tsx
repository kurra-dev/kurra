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

  it("renders a row per package (grouped, not per version) with its version count, and links to its detail page", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        jsonResponse({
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
        }),
      ),
    );

    renderWithProviders(<PackageBrowser />);

    await waitFor(() => {
      expect(screen.getByText("left-pad")).toBeInTheDocument();
    });
    expect(screen.getByText("12 versions")).toBeInTheDocument();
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
              version_count: 1,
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

  it("does not search until Enter is pressed, then translates key:value qualifiers into request query params", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValue(jsonResponse({ data: [], meta: { has_more: false } }));
    vi.stubGlobal("fetch", fetchMock);

    renderWithProviders(<PackageBrowser />);
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));

    const input = screen.getByPlaceholderText(/Search packages/);
    fireEvent.change(input, {
      target: { value: "left ecosystem:npm -ecosystem:docker size:>10mb" },
    });

    // Typing alone must not trigger a re-fetch — only Enter does.
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(fetchMock).toHaveBeenCalledTimes(1);

    fireEvent.keyDown(input, { key: "Enter" });

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
    const lastCall = fetchMock.mock.calls.at(-1)?.[0] as string;
    expect(lastCall).toContain("name=left");
    expect(lastCall).toContain("ecosystem=npm");
    expect(lastCall).toContain("not_ecosystem=docker");
    expect(lastCall).toContain("min_size_bytes=10485760");
  });

  it("highlights a recognized qualifier as a chip, distinct from plain text", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(jsonResponse({ data: [], meta: { has_more: false } })),
    );

    renderWithProviders(<PackageBrowser />);

    const input = screen.getByPlaceholderText(/Search packages/);
    fireEvent.change(input, { target: { value: "left ecosystem:npm" } });

    await waitFor(() => {
      const chip = screen.getByText("ecosystem:npm");
      expect(chip.tagName).toBe("SPAN");
      expect(chip.className).toContain("bg-accent/15");
    });
  });
});
