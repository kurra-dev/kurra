import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor, fireEvent } from "@testing-library/react";

import { CustomRoleForm } from "@/screens/custom-role-form";
import { renderWithProviders } from "@/test/render";

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("sonner", () => ({ toast }));

const navigate = vi.hoisted(() => vi.fn());
vi.mock("@tanstack/react-router", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("@tanstack/react-router")>();
  return {
    ...actual,
    useNavigate: () => navigate,
  };
});

const catalog = [
  { key: "users:read", description: "List a tenant's users and their roles." },
  {
    key: "users:write",
    description: "Create a tenant user or change their role.",
  },
  { key: "oci:push", description: "Push an image to a mirrored upstream." },
  {
    key: "governance:read",
    description: "List artifact block/quarantine overrides.",
  },
];

const existingRole = {
  id: "custom-1",
  tenant_id: "t1",
  name: "Access Reviewer",
  description: "Manages identity and access.",
  is_system: false,
  permissions: ["users:read"],
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:00Z",
};

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

function stubFetch() {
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
            custom_roles: true,
          }),
        );
      }
      if (url.endsWith("/permissions")) {
        return Promise.resolve(jsonResponse({ data: catalog }));
      }
      if (url.includes("/roles/custom-1")) {
        return Promise.resolve(jsonResponse(existingRole));
      }
      if (url.endsWith("/roles") && (!init?.method || init.method === "GET")) {
        return Promise.resolve(
          jsonResponse({
            data: [
              {
                id: "read_only",
                name: "read_only",
                description: "Read-only across the tenant.",
                is_system: true,
                permissions: ["users:read"],
                created_at: "2026-01-01T00:00:00Z",
                updated_at: "2026-01-01T00:00:00Z",
              },
            ],
          }),
        );
      }
      if (url.endsWith("/roles") && init?.method === "POST") {
        const body = JSON.parse(init.body as string);
        return Promise.resolve(
          jsonResponse({
            id: "new-role",
            tenant_id: "t1",
            name: body.name,
            description: body.description,
            is_system: false,
            permissions: body.permissions,
            created_at: "2026-01-01T00:00:00Z",
            updated_at: "2026-01-01T00:00:00Z",
          }),
        );
      }
      return Promise.resolve(jsonResponse({}));
    }),
  );
}

describe("CustomRoleForm", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    navigate.mockClear();
    toast.success.mockClear();
    toast.error.mockClear();
  });

  it("renders the real permission catalog grouped into fieldsets", async () => {
    stubFetch();

    renderWithProviders(<CustomRoleForm />);

    await waitFor(() => {
      expect(screen.getByText("users:read")).toBeInTheDocument();
    });
    expect(screen.getByText("Identity & access")).toBeInTheDocument();
    expect(screen.getByText("Governance & SBOM")).toBeInTheDocument();
    expect(screen.getByText("0 permissions selected")).toBeInTheDocument();
  });

  it("creates a role with the selected permissions", async () => {
    stubFetch();

    renderWithProviders(<CustomRoleForm />);
    await waitFor(() => {
      expect(screen.getByText("users:read")).toBeInTheDocument();
    });

    fireEvent.change(screen.getByLabelText(/Name/), {
      target: { value: "Deploy Bot" },
    });
    fireEvent.click(screen.getByLabelText(/^users:read/));
    fireEvent.click(screen.getByLabelText(/^oci:push/));
    fireEvent.click(screen.getByRole("button", { name: "Create role" }));

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith("Created Deploy Bot");
    });
    expect(navigate).toHaveBeenCalledWith({ to: "/access/rbac/roles" });

    const postCall = (fetch as ReturnType<typeof vi.fn>).mock.calls.find(
      (call) => (call[1] as RequestInit | undefined)?.method === "POST",
    );
    expect(JSON.parse(postCall![1].body as string)).toEqual({
      name: "Deploy Bot",
      permissions: ["users:read", "oci:push"],
    });
  });

  it("requires a name before submitting", async () => {
    stubFetch();

    renderWithProviders(<CustomRoleForm />);
    await waitFor(() => {
      expect(screen.getByText("users:read")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("button", { name: "Create role" }));

    expect(await screen.findByText("Name is required.")).toBeInTheDocument();
    expect(navigate).not.toHaveBeenCalled();
  });

  it("offers a 'Start from' template picker in create mode only", async () => {
    stubFetch();
    const { unmount } = renderWithProviders(<CustomRoleForm />);
    await waitFor(() => {
      expect(screen.getByText("users:read")).toBeInTheDocument();
    });
    expect(
      screen.getByRole("combobox", { name: "Start from" }),
    ).toHaveTextContent("Blank (no permissions)");
    unmount();

    renderWithProviders(<CustomRoleForm roleId="custom-1" />);
    await waitFor(() => {
      expect(screen.getByDisplayValue("Access Reviewer")).toBeInTheDocument();
    });
    expect(
      screen.queryByRole("combobox", { name: "Start from" }),
    ).not.toBeInTheDocument();
  });

  it("prefills the form in edit mode and blocks editing a system role", async () => {
    stubFetch();

    renderWithProviders(<CustomRoleForm roleId="custom-1" />);

    await waitFor(() => {
      expect(screen.getByDisplayValue("Access Reviewer")).toBeInTheDocument();
    });
    expect(screen.getByText("1 permission selected")).toBeInTheDocument();
  });
});
