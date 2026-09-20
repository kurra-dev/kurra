import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor } from "@testing-library/react";

import { RBAC } from "@/screens/rbac";
import { renderWithProviders, mockMe } from "@/test/render";

vi.mock("@tanstack/react-router", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("@tanstack/react-router")>();
  return {
    ...actual,
    Link: ({
      to,
      children,
      ...rest
    }: {
      to: string;
      children: React.ReactNode;
    }) => (
      <a href={to} {...rest}>
        {children}
      </a>
    ),
  };
});

const users = [
  {
    id: "u1",
    tenant_id: "t1",
    email: "alice@example.com",
    created_at: "2026-01-01T00:00:00Z",
    role: "admin",
  },
  {
    id: "u2",
    tenant_id: "t1",
    email: "bob@example.com",
    created_at: "2026-01-01T00:00:00Z",
    role: "",
  },
];

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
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
            sso: false,
            advanced_rbac: false,
            artifact_governance: false,
            sbom: false,
            custom_roles: false,
          }),
        );
      }
      if (url.endsWith("/users")) {
        return Promise.resolve(jsonResponse({ data: users }));
      }
      return Promise.resolve(jsonResponse({}));
    }),
  );
}

describe("RBAC", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("lets a caller with users:write assign roles via a Select", async () => {
    stubFetch();

    renderWithProviders(<RBAC />);

    await waitFor(() => {
      expect(screen.getByText("alice@example.com")).toBeInTheDocument();
    });
    expect(
      screen.getByRole("combobox", { name: "Role for alice@example.com" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("combobox", { name: "Role for bob@example.com" }),
    ).toBeInTheDocument();
  });

  it("shows a read-only role badge when the caller lacks users:write", async () => {
    stubFetch();

    renderWithProviders(<RBAC />, {
      me: {
        ...mockMe,
        permissions: mockMe.permissions.filter((p) => p !== "users:write"),
      },
    });

    await waitFor(() => {
      expect(screen.getByText("alice@example.com")).toBeInTheDocument();
    });
    expect(
      screen.queryByRole("combobox", { name: "Role for alice@example.com" }),
    ).not.toBeInTheDocument();
    expect(screen.getAllByText("admin")).toHaveLength(2); // badge + role-scope card
    expect(screen.getByText("No role")).toBeInTheDocument();
  });
});
