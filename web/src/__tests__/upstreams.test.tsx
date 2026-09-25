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

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

const upstreamFixture = {
  id: "up1",
  tenant_id: "t1",
  name: "Docker Hub",
  hostname: "mirror.acme.internal",
  upstream_host: "registry-1.docker.io",
  ecosystem: "docker",
  created_at: "2026-08-01T00:00:00Z",
};

describe("Upstreams", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders the empty state when the tenant has none configured", async () => {
    // A fresh Response per call, not a shared singleton — this screen
    // now fires two concurrent fetches (OCI upstreams + apt upstreams),
    // and a Response body can only ever be read once.
    vi.stubGlobal(
      "fetch",
      vi
        .fn()
        .mockImplementation(() => Promise.resolve(jsonResponse({ data: [] }))),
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
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input);
        if (url.endsWith("/upstreams")) {
          return Promise.resolve(jsonResponse({ data: [upstreamFixture] }));
        }
        return Promise.resolve(jsonResponse({ data: [] }));
      }),
    );

    renderWithProviders(<Upstreams />);

    await waitFor(() => {
      expect(screen.getByText("mirror.acme.internal")).toBeInTheDocument();
    });
  });

  it("links to Credentials when a mirror upstream has none configured yet", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input);
        if (url.endsWith("/upstreams")) {
          return Promise.resolve(jsonResponse({ data: [upstreamFixture] }));
        }
        if (url.endsWith("/credentials")) {
          return Promise.resolve(jsonResponse({ data: [] }));
        }
        return Promise.resolve(jsonResponse({ data: [] }));
      }),
    );

    renderWithProviders(<Upstreams />);

    await waitFor(() => {
      expect(screen.getByText("None, add one")).toBeInTheDocument();
    });
  });

  it("shows the attached credential's scheme when one is configured", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input);
        if (url.endsWith("/upstreams")) {
          return Promise.resolve(jsonResponse({ data: [upstreamFixture] }));
        }
        if (url.endsWith("/credentials")) {
          return Promise.resolve(
            jsonResponse({
              data: [
                {
                  id: "cred1",
                  tenant_id: "t1",
                  ecosystem: "docker",
                  upstream_id: "up1",
                  scheme: "basic",
                  username: "svc-account",
                  created_at: "2026-08-01T00:00:00Z",
                },
              ],
            }),
          );
        }
        return Promise.resolve(jsonResponse({ data: [] }));
      }),
    );

    renderWithProviders(<Upstreams />);

    await waitFor(() => {
      expect(screen.getByText("basic, svc-account")).toBeInTheDocument();
    });
  });

  it.each([
    ["ok", "Healthy"],
    ["degraded", "Degraded"],
    ["down", "Down"],
  ] as const)("renders a %s health status as %s", async (status, label) => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input);
        if (url.endsWith("/upstreams")) {
          return Promise.resolve(
            jsonResponse({
              data: [
                {
                  ...upstreamFixture,
                  health: {
                    status,
                    successes: 8,
                    failures: 2,
                    window_secs: 3600,
                  },
                },
              ],
            }),
          );
        }
        return Promise.resolve(jsonResponse({ data: [] }));
      }),
    );

    renderWithProviders(<Upstreams />);

    await waitFor(() => {
      expect(screen.getByText(label)).toBeInTheDocument();
    });
  });

  it("renders 'Not enough traffic yet' when health is unknown or absent", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input);
        if (url.endsWith("/upstreams")) {
          return Promise.resolve(jsonResponse({ data: [upstreamFixture] }));
        }
        return Promise.resolve(jsonResponse({ data: [] }));
      }),
    );

    renderWithProviders(<Upstreams />);

    await waitFor(() => {
      expect(screen.getByText("Not enough traffic yet")).toBeInTheDocument();
    });
  });

  it("renders a separate apt upstreams table, with its own empty state and credential link", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input);
        if (url.endsWith("/apt-upstreams")) {
          return Promise.resolve(
            jsonResponse({
              data: [
                {
                  id: "apt1",
                  tenant_id: "t1",
                  name: "Debian bookworm",
                  slug: "debian",
                  upstream_base: "https://deb.debian.org/debian",
                  created_at: "2026-08-01T00:00:00Z",
                },
              ],
            }),
          );
        }
        return Promise.resolve(jsonResponse({ data: [] }));
      }),
    );

    renderWithProviders(<Upstreams />);

    await waitFor(() => {
      expect(screen.getByText("debian")).toBeInTheDocument();
    });
    expect(
      screen.getByText("https://deb.debian.org/debian"),
    ).toBeInTheDocument();
    expect(screen.getByText("None, add one")).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "+ Add APT upstream" }),
    ).toHaveAttribute("href", "/registry/upstreams/new-apt");
  });
});
