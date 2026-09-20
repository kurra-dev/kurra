import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor } from "@testing-library/react";

import { Usage } from "@/screens/usage";
import { renderWithProviders, mockMe } from "@/test/render";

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

describe("Usage", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("shows the real active-token count — the stat dashboard.tsx used to own before it was retired", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((url: string) => {
        if (url.includes("/tokens")) {
          return Promise.resolve(
            jsonResponse({ data: [{ id: "t1" }, { id: "t2" }] }),
          );
        }
        return Promise.resolve(jsonResponse({ data: [] }));
      }),
    );

    renderWithProviders(<Usage />);

    await waitFor(() => {
      expect(screen.getByText("2 active")).toBeInTheDocument();
    });
  });

  it("shows the real org tenant count against the entitlement's max_tenants cap", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((url: string) => {
        if (url.includes("/entitlements")) {
          return Promise.resolve(
            jsonResponse({
              max_tenants: 10,
              max_upstreams: 0,
              sso: false,
              advanced_rbac: false,
              artifact_governance: false,
            }),
          );
        }
        if (url.endsWith(`/organizations/${mockMe.organization.id}/tenants`)) {
          return Promise.resolve(
            jsonResponse({
              data: [
                { id: "t1", organization_id: mockMe.organization.id, name: "Production", slug: "production", max_upstreams: 10, created_at: "2026-01-01T00:00:00Z" },
                { id: "t2", organization_id: mockMe.organization.id, name: "Staging", slug: "staging", max_upstreams: 10, created_at: "2026-01-01T00:00:00Z" },
              ],
            }),
          );
        }
        return Promise.resolve(jsonResponse({ data: [] }));
      }),
    );

    renderWithProviders(<Usage />);

    await waitFor(() => {
      expect(screen.getByText("2 of 10 used")).toBeInTheDocument();
    });
  });
});
