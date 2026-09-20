import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, within, waitFor, fireEvent } from "@testing-library/react";

import { CustomRoles } from "@/screens/custom-roles";
import { renderWithProviders, mockMe } from "@/test/render";

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("sonner", () => ({ toast }));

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
      <a href={to.replace("$roleId", params?.roleId ?? "")} {...rest}>
        {children}
      </a>
    ),
  };
});

const roles = [
  {
    id: "admin",
    name: "admin",
    description: "Full access to every tenant-scoped permission.",
    is_system: true,
    permissions: Array.from({ length: 34 }, (_, i) => `perm:${i}`),
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
  },
  {
    id: "custom-1",
    tenant_id: "t1",
    name: "Deploy Bot",
    description: "CI identity.",
    is_system: false,
    permissions: ["oci:push", "npm:publish"],
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
  },
];

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

function stubFetch(customRolesLicensed: boolean, deleteStatus = 204) {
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
            advanced_rbac: false,
            artifact_governance: false,
            sbom: false,
            custom_roles: customRolesLicensed,
          }),
        );
      }
      if (url.includes("/roles/") && init?.method === "DELETE") {
        if (deleteStatus === 204) {
          return Promise.resolve(new Response(null, { status: 204 }));
        }
        return Promise.resolve(
          jsonResponse(
            {
              error: {
                code: "conflict",
                message: "role is still assigned to a membership or token",
              },
            },
            409,
          ),
        );
      }
      if (url.endsWith("/roles")) {
        return Promise.resolve(jsonResponse({ data: roles }));
      }
      return Promise.resolve(jsonResponse({}));
    }),
  );
}

describe("CustomRoles", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    toast.success.mockClear();
    toast.error.mockClear();
  });

  it("shows the upsell state when custom_roles isn't entitled", async () => {
    stubFetch(false);

    renderWithProviders(<CustomRoles />);

    await waitFor(() => {
      expect(
        screen.getByText(/Not included in your current plan/),
      ).toBeInTheDocument();
    });
    expect(screen.queryByText("Deploy Bot")).not.toBeInTheDocument();
  });

  it("lists every system role plus the tenant's own custom roles", async () => {
    stubFetch(true);

    renderWithProviders(<CustomRoles />);

    await waitFor(() => {
      expect(screen.getByText("Deploy Bot")).toBeInTheDocument();
    });
    expect(screen.getByText("admin")).toBeInTheDocument();
    expect(screen.getByText("System")).toBeInTheDocument();
    // System roles carry no Edit/Delete actions.
    expect(screen.queryByLabelText("Edit admin")).not.toBeInTheDocument();
    expect(screen.getByLabelText("Edit Deploy Bot")).toBeInTheDocument();
  });

  it("hides Create/Edit/Delete when the caller lacks roles:write", async () => {
    stubFetch(true);

    renderWithProviders(<CustomRoles />, {
      me: {
        ...mockMe,
        permissions: mockMe.permissions.filter((p) => p !== "roles:write"),
      },
    });

    await waitFor(() => {
      expect(screen.getByText("Deploy Bot")).toBeInTheDocument();
    });
    expect(
      screen.queryByRole("link", { name: "+ Create role" }),
    ).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Edit Deploy Bot")).not.toBeInTheDocument();
    expect(
      screen.queryByLabelText("Delete Deploy Bot"),
    ).not.toBeInTheDocument();
  });

  it("deletes a custom role after confirmation", async () => {
    stubFetch(true);

    renderWithProviders(<CustomRoles />);
    await waitFor(() => {
      expect(screen.getByText("Deploy Bot")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByLabelText("Delete Deploy Bot"));
    const dialog = screen.getByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith("Deleted Deploy Bot");
    });
  });

  it("surfaces the real 409 when deleting a role still in use", async () => {
    stubFetch(true, 409);

    renderWithProviders(<CustomRoles />);
    await waitFor(() => {
      expect(screen.getByText("Deploy Bot")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByLabelText("Delete Deploy Bot"));
    const dialog = screen.getByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith(
        "Couldn't delete Deploy Bot: role is still assigned to a membership or token",
      );
    });
  });
});
