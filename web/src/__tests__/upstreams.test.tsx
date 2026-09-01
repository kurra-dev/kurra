import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor } from "@testing-library/react";

import { Upstreams } from "@/screens/upstreams";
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

describe("Upstreams", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders the empty state when the tenant has none configured", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(JSON.stringify({ data: [] }), {
          status: 200,
          headers: { "content-type": "application/json" },
        }),
      ),
    );

    renderWithProviders(<Upstreams />);

    await waitFor(() => {
      expect(
        screen.getByText("No upstreams configured yet"),
      ).toBeInTheDocument();
    });
  });

  it("renders a row per configured upstream", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(
          JSON.stringify({
            data: [
              {
                id: "up1",
                tenant_id: "t1",
                name: "Docker Hub",
                hostname: "mirror.acme.internal",
                upstream_host: "registry-1.docker.io",
                ecosystem: "docker",
                created_at: "2026-08-01T00:00:00Z",
              },
            ],
          }),
          { status: 200, headers: { "content-type": "application/json" } },
        ),
      ),
    );

    renderWithProviders(<Upstreams />);

    await waitFor(() => {
      expect(screen.getByText("mirror.acme.internal")).toBeInTheDocument();
    });
  });
});
