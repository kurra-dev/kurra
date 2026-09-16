import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor } from "@testing-library/react";

import { SecurityAdvisories } from "@/screens/security-advisories";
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

describe("SecurityAdvisories", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders the empty state when nothing has a known advisory", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(jsonResponse({ data: [], meta: { has_more: false } })),
    );

    renderWithProviders(<SecurityAdvisories />);

    await waitFor(() => {
      expect(screen.getByText("No known advisories")).toBeInTheDocument();
    });
  });

  it("renders a row with worst severity, advisory count, and links to the package detail page", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        jsonResponse({
          data: [
            {
              ecosystem: "npm",
              name: "left-pad",
              version: "1.3.0",
              worst_severity: "critical",
              advisory_count: 2,
              checked_at: "2026-09-02T00:00:00Z",
            },
          ],
          meta: { has_more: false },
        }),
      ),
    );

    renderWithProviders(<SecurityAdvisories />);

    await waitFor(() => {
      expect(screen.getByText("left-pad@1.3.0")).toBeInTheDocument();
    });
    expect(screen.getByText("critical")).toBeInTheDocument();
    expect(screen.getByText("2")).toBeInTheDocument();
    expect(screen.getByText("Not evaluated")).toBeInTheDocument();
    const link = screen.getByText("left-pad@1.3.0").closest("a");
    expect(link?.getAttribute("href")).toBe("/packages/detail");
  });

  it("renders a real Decision badge when the row carries one", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        jsonResponse({
          data: [
            {
              ecosystem: "npm",
              name: "left-pad",
              version: "1.3.0",
              worst_severity: "high",
              advisory_count: 1,
              checked_at: "2026-09-02T00:00:00Z",
              decision: "quarantine",
            },
          ],
          meta: { has_more: false },
        }),
      ),
    );

    renderWithProviders(<SecurityAdvisories />);

    await waitFor(() => {
      expect(screen.getByText("quarantine")).toBeInTheDocument();
    });
    expect(screen.queryByText("Not evaluated")).not.toBeInTheDocument();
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
              worst_severity: "moderate",
              advisory_count: 1,
              checked_at: "2026-09-02T00:00:00Z",
            },
          ],
          meta: { has_more: true, next_cursor: "abc" },
        }),
      ),
    );

    renderWithProviders(<SecurityAdvisories />);

    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Load more" })).toBeInTheDocument();
    });
  });

  it("shows a failure state when the request errors", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response("boom", { status: 500 })));

    renderWithProviders(<SecurityAdvisories />);

    await waitFor(() => {
      expect(screen.getByText("Couldn't load advisories")).toBeInTheDocument();
    });
  });
});
