import { describe, expect, it, vi, afterEach, beforeEach } from "vitest";
import { screen, waitFor, fireEvent } from "@testing-library/react";

import { SwitcherDialog } from "@/components/switcher-dialog";
import { renderWithProviders, mockMe } from "@/test/render";

// Regression coverage for replacing switcher-dialog.tsx's cross-org
// listing with the real, in-scope feature: switching between tenants of
// the caller's own organization, via GET
// /api/v1/organizations/{org_id}/tenants/mine and POST
// /api/v1/tenants/{tenant_id}/sessions.
const tenants = [
  { id: mockMe.tenant.id, name: mockMe.tenant.name, slug: "production", organization_id: mockMe.organization.id, max_upstreams: 10, created_at: "2026-01-01T00:00:00Z" },
  { id: "t2", name: "Data Team", slug: "data-team", organization_id: mockMe.organization.id, max_upstreams: 10, created_at: "2026-01-01T00:00:00Z" },
];

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

describe("SwitcherDialog", () => {
  let locationSetter: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    locationSetter = vi.fn();
    // jsdom doesn't implement navigation — replace window.location with
    // a stand-in so the "switch succeeded" hard-navigation is observable.
    vi.stubGlobal("location", {
      get href() {
        return "";
      },
      set href(value: string) {
        locationSetter(value);
      },
    });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders every tenant of my org from the real {data: [...]} envelope", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL) => {
        const url = String(input);
        if (url.includes("/tenants/mine")) {
          return Promise.resolve(jsonResponse({ data: tenants }));
        }
        return Promise.resolve(jsonResponse({}));
      }),
    );

    renderWithProviders(<SwitcherDialog open={true} onOpenChange={vi.fn()} />);

    await waitFor(() => {
      expect(screen.getByText("Data Team")).toBeInTheDocument();
    });
    expect(screen.getByText(mockMe.tenant.name)).toBeInTheDocument();
    expect(screen.getByText(mockMe.organization.name)).toBeInTheDocument();
  });

  it("switches into a sibling tenant and hard-navigates on success", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.includes("/tenants/mine")) {
          return Promise.resolve(jsonResponse({ data: tenants }));
        }
        if (url.endsWith("/api/v1/tenants/t2/sessions") && method === "POST") {
          return Promise.resolve(
            jsonResponse({ tenant_id: "t2", expires_at: "2026-01-02T00:00:00Z" }),
          );
        }
        return Promise.resolve(jsonResponse({}));
      }),
    );

    renderWithProviders(<SwitcherDialog open={true} onOpenChange={vi.fn()} />);

    await waitFor(() => {
      expect(screen.getByText("Data Team")).toBeInTheDocument();
    });

    const currentButton = screen.getByText(mockMe.tenant.name).closest("button")!;
    expect(currentButton).toBeDisabled();

    fireEvent.click(screen.getByText("Data Team").closest("button")!);

    await waitFor(() => {
      expect(locationSetter).toHaveBeenCalledWith("/dashboard/");
    });
  });

  it("shows an error and does not navigate when switching fails", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.includes("/tenants/mine")) {
          return Promise.resolve(jsonResponse({ data: tenants }));
        }
        if (url.endsWith("/api/v1/tenants/t2/sessions") && method === "POST") {
          return Promise.resolve(
            new Response(
              JSON.stringify({
                error: { code: "forbidden", message: "you don't have an account in this tenant" },
              }),
              { status: 403, headers: { "content-type": "application/json" } },
            ),
          );
        }
        return Promise.resolve(jsonResponse({}));
      }),
    );

    renderWithProviders(<SwitcherDialog open={true} onOpenChange={vi.fn()} />);

    await waitFor(() => {
      expect(screen.getByText("Data Team")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByText("Data Team").closest("button")!);

    await waitFor(() => {
      expect(
        screen.getByText("you don't have an account in this tenant"),
      ).toBeInTheDocument();
    });
    expect(locationSetter).not.toHaveBeenCalled();
  });
});
