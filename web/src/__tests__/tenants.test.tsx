import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor, fireEvent } from "@testing-library/react";

import { Tenants } from "@/screens/tenants";
import { renderWithProviders, mockMe } from "@/test/render";

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("sonner", () => ({ toast }));

// The row's "Settings" action is now a real Link (to a per-tenant
// settings page, screens/tenant-settings.tsx — see its own test file for
// rename/delete/members/bucket/ecosystem coverage), not a Dialog trigger
// — needs the same router mock other screens' tests already use, since
// there's no real RouterProvider in this test tree.
vi.mock("@tanstack/react-router", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("@tanstack/react-router")>();
  return {
    ...actual,
    Link: ({
      to,
      params,
      children,
      ...rest
    }: {
      to: string;
      params?: Record<string, string>;
      children: React.ReactNode;
    }) => (
      <a href={to.replace(/\$(\w+)/g, (_, key) => params?.[key] ?? "")} {...rest}>
        {children}
      </a>
    ),
  };
});

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

const tenantsPath = `/api/v1/organizations/${mockMe.organization.id}/tenants`;

describe("Tenants", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    toast.success.mockClear();
    toast.error.mockClear();
  });

  it("renders the empty state when the organization has none", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(jsonResponse({ data: [] })));

    renderWithProviders(<Tenants />);

    await waitFor(() => {
      expect(screen.getByText("No tenants yet")).toBeInTheDocument();
    });
  });

  it("renders a row per tenant from the real {data: [...]} envelope, marking the caller's own current tenant, and links Settings to its own page", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        jsonResponse({
          data: [
            {
              id: mockMe.tenant.id,
              organization_id: mockMe.organization.id,
              name: mockMe.tenant.name,
              slug: mockMe.tenant.slug,
              max_upstreams: 10,
              created_at: "2026-01-01T00:00:00Z",
            },
            {
              id: "t2",
              organization_id: mockMe.organization.id,
              name: "Data Team",
              slug: "data-team",
              max_upstreams: 10,
              created_at: "2026-01-01T00:00:00Z",
            },
          ],
        }),
      ),
    );

    renderWithProviders(<Tenants />);

    await waitFor(() => {
      expect(screen.getByText("Data Team")).toBeInTheDocument();
    });
    expect(screen.getByText(mockMe.tenant.name)).toBeInTheDocument();
    expect(screen.getByText("Current")).toBeInTheDocument();

    const settingsLinks = screen.getAllByRole("link", { name: "Settings" });
    expect(settingsLinks[0]).toHaveAttribute(
      "href",
      `/organization/tenants/${mockMe.tenant.id}`,
    );
    expect(settingsLinks[1]).toHaveAttribute("href", "/organization/tenants/t2");
  });

  it("creates a tenant from the dialog, deriving the slug client-side", async () => {
    let postedBody: { name: string; slug: string } | undefined;
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.endsWith(tenantsPath) && method === "POST") {
          postedBody = JSON.parse(init?.body as string);
          return Promise.resolve(
            jsonResponse({
              id: "new-tenant",
              organization_id: mockMe.organization.id,
              name: postedBody!.name,
              slug: postedBody!.slug,
              max_upstreams: 0,
              created_at: "2026-01-01T00:00:00Z",
            }),
          );
        }
        return Promise.resolve(jsonResponse({ data: [] }));
      }),
    );

    renderWithProviders(<Tenants />);

    await waitFor(() => {
      expect(screen.getByText("No tenants yet")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("button", { name: "+ New tenant" }));
    // No Slug field at all — CreateTenant.dc.html is deliberately
    // name-only, matching deriveSlug's real backend counterpart
    // (deriveTenantSlug), used the same way for self-signup.
    expect(screen.queryByLabelText(/^Slug/)).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText(/^Tenant name/), {
      target: { value: "Data Team" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Create tenant" }));

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith("Created Data Team");
    });
    expect(postedBody?.name).toBe("Data Team");
    expect(postedBody?.slug).toMatch(/^data-team-[0-9a-f]{8}$/);
  });

  // The role <Select> itself isn't driven open here — same "not worth
  // it" tradeoff package-detail.test.tsx/rbac.test.tsx already took:
  // Radix's real open/close needs jsdom shims (scrollIntoView,
  // ResizeObserver, layout measurement) beyond what's worth wiring up
  // for this. This covers everything around it instead: the dialog
  // transition, the candidate list (including the "already has access
  // elsewhere" hint and excluding anyone already in this tenant), the
  // no-role-picked guard, and closing back out.
  it("offers to add existing org members right after creating a tenant", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.endsWith(tenantsPath) && method === "POST") {
          const body = JSON.parse(init?.body as string);
          return Promise.resolve(
            jsonResponse({
              id: "new-tenant",
              organization_id: mockMe.organization.id,
              name: body.name,
              slug: body.slug,
              max_upstreams: 0,
              created_at: "2026-01-01T00:00:00Z",
            }),
          );
        }
        if (url.endsWith(`/organizations/${mockMe.organization.id}/members`) && method === "GET") {
          return Promise.resolve(
            jsonResponse({
              data: [
                {
                  email: "other@example.com",
                  tenants: [
                    { tenant_id: mockMe.tenant.id, tenant_name: mockMe.tenant.name, user_id: "u1", role: "admin" },
                  ],
                },
                // Already has access to the tenant being managed — must
                // be filtered out of the "add" candidates entirely.
                {
                  email: "already-in@example.com",
                  tenants: [{ tenant_id: "new-tenant", tenant_name: "Data Team", user_id: "u2", role: "member" }],
                },
              ],
            }),
          );
        }
        return Promise.resolve(jsonResponse({ data: [] }));
      }),
    );

    renderWithProviders(<Tenants />);
    await waitFor(() => {
      expect(screen.getByText("No tenants yet")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("button", { name: "+ New tenant" }));
    fireEvent.change(screen.getByLabelText(/^Tenant name/), {
      target: { value: "Data Team" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Create tenant" }));

    await waitFor(() => {
      expect(screen.getByText("Add members to Data Team?")).toBeInTheDocument();
    });
    await waitFor(() => {
      expect(screen.getByText("other@example.com")).toBeInTheDocument();
    });
    expect(screen.getByText(/Already in: Production \(admin\)/)).toBeInTheDocument();
    expect(screen.queryByText("already-in@example.com")).not.toBeInTheDocument();

    // No role picked yet — clicking Add surfaces the guard, not a request.
    fireEvent.click(screen.getByRole("button", { name: "Add" }));
    await waitFor(() => {
      expect(screen.getByText("Pick a role for other@example.com first.")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("button", { name: "Skip for now" }));
    await waitFor(() => {
      expect(screen.queryByText("Add members to Data Team?")).not.toBeInTheDocument();
    });
  });
});
