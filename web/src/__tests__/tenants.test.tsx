import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, within, waitFor, fireEvent } from "@testing-library/react";

import { Tenants } from "@/screens/tenants";
import { renderWithProviders, mockMe } from "@/test/render";

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("sonner", () => ({ toast }));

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

  it("renders a row per tenant from the real {data: [...]} envelope, marking the caller's own current tenant", async () => {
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
    // (deriveOrgSlug), used the same way for self-signup.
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

  it("renames a tenant from its row dialog", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.endsWith(`${tenantsPath}/t2`) && method === "PUT") {
          const body = JSON.parse(init?.body as string);
          return Promise.resolve(
            jsonResponse({
              id: "t2",
              organization_id: mockMe.organization.id,
              name: body.name,
              slug: "data-team",
              max_upstreams: 10,
              created_at: "2026-01-01T00:00:00Z",
            }),
          );
        }
        if (url.endsWith(tenantsPath) && method === "GET") {
          return Promise.resolve(
            jsonResponse({
              data: [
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
          );
        }
        return Promise.resolve(jsonResponse({ data: [] }));
      }),
    );

    renderWithProviders(<Tenants />);

    await waitFor(() => {
      expect(screen.getByText("Data Team")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("button", { name: "Rename Data Team" }));
    const nameInput = await screen.findByLabelText(/^Name/);
    fireEvent.change(nameInput, { target: { value: "Data Team (renamed)" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith("Tenant renamed");
    });
  });

  it("requires typing the exact tenant name before Delete enables, then deletes a non-current tenant", async () => {
    let deleted = false;
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.endsWith(`${tenantsPath}/t2`) && method === "DELETE") {
          deleted = true;
          return Promise.resolve(new Response(null, { status: 204 }));
        }
        if (url.endsWith(tenantsPath) && method === "GET") {
          return Promise.resolve(
            jsonResponse({
              data: [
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
          );
        }
        return Promise.resolve(jsonResponse({ data: [] }));
      }),
    );

    renderWithProviders(<Tenants />);
    await waitFor(() => {
      expect(screen.getByText("Data Team")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("button", { name: "Delete Data Team" }));

    const dialog = await screen.findByRole("alertdialog");
    const confirmButton = within(dialog).getByRole("button", {
      name: "Delete tenant",
    });
    expect(confirmButton).toBeDisabled();

    const input = within(dialog).getByPlaceholderText("Data Team");
    fireEvent.change(input, { target: { value: "wrong" } });
    expect(confirmButton).toBeDisabled();

    fireEvent.change(input, { target: { value: "Data Team" } });
    expect(confirmButton).not.toBeDisabled();

    fireEvent.click(confirmButton);

    await waitFor(() => {
      expect(deleted).toBe(true);
    });
    expect(toast.success).toHaveBeenCalledWith("Deleted Data Team");
  });
});
