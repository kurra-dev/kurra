import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor } from "@testing-library/react";

import { Dashboard } from "@/screens/dashboard";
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

describe("Dashboard", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders stat tiles from real query data, not placeholder text", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((url: string) => {
        const body = url.includes("/usage")
          ? {
              data: [
                {
                  ecosystem: "npm",
                  request_count: 42,
                  cache_hit_count: 40,
                  bytes_served: 100,
                },
              ],
            }
          : { data: [] };
        return Promise.resolve(
          new Response(JSON.stringify(body), {
            status: 200,
            headers: { "content-type": "application/json" },
          }),
        );
      }),
    );

    renderWithProviders(<Dashboard />);

    expect(
      screen.getByText("Overview for the Production tenant."),
    ).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByText("42")).toBeInTheDocument();
    });
  });
});
