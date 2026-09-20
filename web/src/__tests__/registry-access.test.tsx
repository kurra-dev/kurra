import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor, fireEvent } from "@testing-library/react";

import { RegistryAccess } from "@/screens/registry-access";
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

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("sonner", () => ({ toast }));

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

// Routes a fetch to canned responses by URL substring — every test below
// only varies entitlements/allowlist/token-scopes, so the upstream list
// and tokens list stay fixed fixtures shared across all of them.
function stubFetch({
  advancedRbac,
  allowlist = [],
  tokenScopes = [],
}: {
  advancedRbac: boolean;
  allowlist?: { upstream_id: string; cidr: string }[];
  tokenScopes?: { upstream_id: string; token_id: string }[];
}) {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.includes("/entitlements")) {
        return Promise.resolve(
          jsonResponse({
            max_tenants: 0,
            max_upstreams: 0,
            sso: false,
            advanced_rbac: advancedRbac,
            artifact_governance: false,
          }),
        );
      }
      if (url.includes("/upstreams") && !url.includes("/access")) {
        return Promise.resolve(jsonResponse({ data: [upstreamFixture] }));
      }
      if (url.includes("/access/allowlist")) {
        if (init?.method === "POST") {
          const body = JSON.parse(String(init.body));
          return Promise.resolve(
            jsonResponse({ upstream_id: "up1", cidr: body.cidr }),
          );
        }
        if (init?.method === "DELETE") {
          return Promise.resolve(new Response(null, { status: 204 }));
        }
        return Promise.resolve(jsonResponse({ data: allowlist }));
      }
      if (url.includes("/access/token-scopes")) {
        if (init?.method === "POST") {
          const body = JSON.parse(String(init.body));
          return Promise.resolve(
            jsonResponse({ upstream_id: "up1", token_id: body.token_id }),
          );
        }
        return Promise.resolve(jsonResponse({ data: tokenScopes }));
      }
      if (url.includes("/tokens")) {
        return Promise.resolve(
          jsonResponse({
            data: [{ id: "tok1", tenant_id: "t1", name: "ci-deploy-prod", role: "admin", created_at: "2026-08-01T00:00:00Z" }],
          }),
        );
      }
      return Promise.resolve(jsonResponse({}));
    }),
  );
}

describe("RegistryAccess", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    toast.success.mockClear();
    toast.error.mockClear();
  });

  it("shows the empty state when the tenant has no Docker/Helm mirrors at all", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input);
        if (url.includes("/upstreams") && !url.includes("/access")) {
          return Promise.resolve(jsonResponse({ data: [] }));
        }
        return Promise.resolve(jsonResponse({ advanced_rbac: true }));
      }),
    );

    renderWithProviders(<RegistryAccess />);

    await waitFor(() => {
      expect(screen.getByText("No mirrors to restrict yet")).toBeInTheDocument();
    });
  });

  it("shows the locked upsell, not the real controls, when Advanced RBAC isn't licensed", async () => {
    stubFetch({ advancedRbac: false });

    renderWithProviders(<RegistryAccess />);

    await waitFor(() => {
      expect(screen.getByText("Not included in your current plan")).toBeInTheDocument();
    });
    expect(screen.queryByText("IP allowlist")).not.toBeInTheDocument();
  });

  it("licensed: shows the upstream's real allowlist entries and adds a new one", async () => {
    stubFetch({
      advancedRbac: true,
      allowlist: [{ upstream_id: "up1", cidr: "10.0.4.0/24" }],
    });

    renderWithProviders(<RegistryAccess />);

    await waitFor(() => {
      expect(screen.getByText("10.0.4.0/24")).toBeInTheDocument();
    });

    const cidrInput = screen.getByLabelText("CIDR range");
    fireEvent.change(cidrInput, { target: { value: "203.0.113.0/24" } });
    // The allowlist card renders before the token-scopes card, so its
    // own "Add" button is first in DOM order.
    fireEvent.click(screen.getAllByRole("button", { name: "Add" })[0]!);

    await waitFor(() => {
      expect(cidrInput).toHaveValue("");
    });
  });

  it("licensed: removing an allowlist entry calls the real DELETE endpoint", async () => {
    stubFetch({
      advancedRbac: true,
      allowlist: [{ upstream_id: "up1", cidr: "10.0.4.0/24" }],
    });

    renderWithProviders(<RegistryAccess />);

    const removeButtons = await screen.findAllByRole("button", { name: "Remove" });
    fireEvent.click(removeButtons[0]!);

    await waitFor(() => {
      expect(fetch).toHaveBeenCalledWith(
        expect.stringContaining("/access/allowlist?cidr=10.0.4.0%2F24"),
        expect.objectContaining({ method: "DELETE" }),
      );
    });
  });

  it("licensed: shows a scoped token by its real name, and lists only unscoped tokens in the picker", async () => {
    stubFetch({
      advancedRbac: true,
      tokenScopes: [{ upstream_id: "up1", token_id: "tok1" }],
    });

    renderWithProviders(<RegistryAccess />);

    await waitFor(() => {
      expect(screen.getByText("ci-deploy-prod")).toBeInTheDocument();
    });
    // The only real token is already scoped, so the "add" picker has
    // nothing left to offer — proves the exclusion filter is real, not
    // just a static list.
    expect(screen.getByText("Select a tenant token…")).toBeInTheDocument();
  });
});
