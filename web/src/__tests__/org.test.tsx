import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, within, waitFor, fireEvent } from "@testing-library/react";

import { Org } from "@/screens/org";
import { renderWithProviders, mockMe } from "@/test/render";

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("sonner", () => ({ toast }));

// Org now renders a real <Link> (EntitlementsPanel's "View plans"), same
// reason usage.test.tsx already stubs this — useLinkProps throws outside
// a RouterProvider, which renderWithProviders doesn't supply (see its
// own doc: QueryClientProvider + AuthProvider only).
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
      if (url.endsWith("/tenants")) {
        return Promise.resolve(jsonResponse({ data: [] }));
      }
      // EntitlementsPanel's own queries (upstreams for this tenant, org
      // members for the delete-org impact list) — neither is under test
      // here, so an empty envelope is enough to keep react-query from
      // warning about undefined data.
      return Promise.resolve(jsonResponse({ data: [] }));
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

  it("renames the organization from the identity panel", async () => {
    const orgPath = `/api/v1/organizations/${mockMe.organization.id}`;
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.endsWith(orgPath) && method === "GET") {
          return Promise.resolve(
            jsonResponse({
              id: mockMe.organization.id,
              name: mockMe.organization.name,
              slug: "acme",
              max_tenants: 1,
              created_at: "2026-01-01T00:00:00Z",
            }),
          );
        }
        if (url.endsWith(orgPath) && method === "PUT") {
          const body = JSON.parse(init?.body as string);
          return Promise.resolve(
            jsonResponse({
              id: mockMe.organization.id,
              name: body.name,
              slug: "acme",
              max_tenants: 1,
              created_at: "2026-01-01T00:00:00Z",
            }),
          );
        }
        if (url.includes("/entitlements")) {
          return Promise.resolve(
            jsonResponse({
              max_tenants: 0,
              max_upstreams: 0,
              sso: false,
              advanced_rbac: false,
              artifact_governance: false,
            }),
          );
        }
        return Promise.resolve(jsonResponse({ data: [] }));
      }),
    );

    renderWithProviders(<Org />);

    const nameInput = await screen.findByLabelText("Organization name");
    expect(nameInput).toHaveValue(mockMe.organization.name);

    fireEvent.change(nameInput, { target: { value: "Acme Renamed" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith("Organization renamed");
    });
  });

  it("requires typing the exact org name before Delete organization enables, then deletes", async () => {
    const orgPath = `/api/v1/organizations/${mockMe.organization.id}`;
    let deleted = false;
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.endsWith(orgPath) && method === "GET") {
          return Promise.resolve(
            jsonResponse({
              id: mockMe.organization.id,
              name: mockMe.organization.name,
              slug: "acme",
              max_tenants: 3,
              created_at: "2026-01-01T00:00:00Z",
            }),
          );
        }
        if (url.endsWith(orgPath) && method === "DELETE") {
          deleted = true;
          return Promise.resolve(new Response(null, { status: 204 }));
        }
        if (url.endsWith(`${orgPath}/tenants`)) {
          return Promise.resolve(
            jsonResponse({
              data: [
                { id: "t1", name: "Production", slug: "production", organization_id: mockMe.organization.id, created_at: "2026-01-01T00:00:00Z" },
                { id: "t2", name: "Staging", slug: "staging", organization_id: mockMe.organization.id, created_at: "2026-01-01T00:00:00Z" },
              ],
            }),
          );
        }
        if (url.endsWith("/oauth/logout")) {
          return Promise.resolve(new Response(null, { status: 204 }));
        }
        if (url.includes("/entitlements")) {
          return Promise.resolve(
            jsonResponse({
              max_tenants: 0,
              max_upstreams: 0,
              sso: false,
              advanced_rbac: false,
              artifact_governance: false,
            }),
          );
        }
        return Promise.resolve(jsonResponse({ data: [] }));
      }),
    );

    renderWithProviders(<Org />);

    await screen.findByLabelText("Organization name");
    fireEvent.click(screen.getByRole("button", { name: "Delete organization" }));

    const dialog = await screen.findByRole("alertdialog");
    await waitFor(() => {
      expect(
        within(dialog).getByText("Production, Staging", { exact: false }),
      ).toBeInTheDocument();
    });

    const confirmButton = within(dialog).getByRole("button", {
      name: "Delete organization",
    });
    expect(confirmButton).toBeDisabled();

    const input = within(dialog).getByPlaceholderText(
      mockMe.organization.name,
    );
    fireEvent.change(input, { target: { value: "wrong name" } });
    expect(confirmButton).toBeDisabled();

    fireEvent.change(input, { target: { value: mockMe.organization.name } });
    expect(confirmButton).not.toBeDisabled();

    fireEvent.click(confirmButton);

    await waitFor(() => {
      expect(deleted).toBe(true);
    });
  });

  it("hides Save/Delete organization when the caller lacks organizations:write", async () => {
    stubFetch();

    renderWithProviders(<Org />, {
      me: {
        ...mockMe,
        permissions: mockMe.permissions.filter(
          (p) => p !== "organizations:write",
        ),
      },
    });

    await screen.findByLabelText("Organization name");
    expect(screen.getByLabelText("Organization name")).toBeDisabled();
    expect(
      screen.queryByRole("button", { name: "Save" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Delete organization" }),
    ).not.toBeInTheDocument();
  });
});
