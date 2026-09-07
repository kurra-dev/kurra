import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor } from "@testing-library/react";

import { Org } from "@/screens/org";
import { renderWithProviders } from "@/test/render";

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("sonner", () => ({ toast }));

// Regression coverage for the shape bug fixed in 4.6: enterprise/orgrbac
// and enterprise/sso's list routes were migrated to snake_case fields +
// the {"data": [...]} envelope (enterprise commit f3291f0), but the web
// console kept expecting the pre-migration shape (bare array, PascalCase
// fields) until this fix — silently rendering neither panel's empty state
// nor its rows, since `.data.length` was `undefined` on the real
// `{"data": [...]}` object. These tests exercise the real response shape.
const memberships = [
  {
    user_id: "u1",
    organization_id: "org1",
    role: "owner",
    created_at: "2026-01-01T00:00:00Z",
  },
];

const connections = [
  {
    id: "conn1",
    organization_id: "org1",
    protocol: "oidc",
    default_tenant_id: "t1",
    default_role: "member",
    oidc_issuer: "https://idp.example.com",
    created_at: "2026-01-01T00:00:00Z",
  },
];

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

function stubFetch() {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockImplementation((input: string | URL) => {
      const url = String(input);
      if (url.includes("/entitlements")) {
        return Promise.resolve(
          jsonResponse({
            max_tenants: 0,
            max_upstreams: 0,
            sso: true,
            advanced_rbac: true,
            artifact_governance: false,
          }),
        );
      }
      if (url.includes("/memberships")) {
        return Promise.resolve(jsonResponse({ data: memberships }));
      }
      if (url.includes("/sso-connections")) {
        return Promise.resolve(jsonResponse({ data: connections }));
      }
      return Promise.resolve(jsonResponse({}));
    }),
  );
}

describe("Org", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    toast.success.mockClear();
    toast.error.mockClear();
  });

  it("renders org-level roles from the real {data: [...]} envelope, snake_case fields", async () => {
    stubFetch();

    renderWithProviders(<Org />);

    await waitFor(() => {
      expect(screen.getByText("u1")).toBeInTheDocument();
    });
    expect(screen.getByText("owner")).toBeInTheDocument();
  });

  it("renders SSO connections from the real {data: [...]} envelope, snake_case fields", async () => {
    stubFetch();

    renderWithProviders(<Org />);

    await waitFor(() => {
      expect(screen.getByText("oidc")).toBeInTheDocument();
    });
    expect(screen.getByText("member")).toBeInTheDocument();
  });
});
