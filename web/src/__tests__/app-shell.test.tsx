import { describe, expect, it, vi, afterEach } from "vitest";
import { screen } from "@testing-library/react";

import { AppShell } from "@/components/app-shell";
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

// AppShell's nav renders unconditionally regardless of matchMedia (see
// lib/theme.ts's useTheme), but jsdom doesn't implement it at all —
// every test here needs the stub, not just ones that touch the toggle.
function stubMatchMedia() {
  vi.stubGlobal(
    "matchMedia",
    vi.fn().mockImplementation((query: string) => ({
      matches: false,
      media: query,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    })),
  );
}

describe("AppShell nav", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("hides Governance and Security advisories for a principal with neither permission, and points Organization at its one always-visible tab (Usage)", () => {
    stubMatchMedia();

    renderWithProviders(<AppShell>content</AppShell>, {
      me: { ...mockMe, permissions: [] },
    });

    expect(screen.queryByText("Governance")).not.toBeInTheDocument();
    expect(screen.queryByText("Security advisories")).not.toBeInTheDocument();
    expect(screen.getByText("Organization").closest("a")).toHaveAttribute(
      "href",
      "/organization/usage",
    );
  });

  it("points Organization at Tenants for org_tenants:read alone", () => {
    stubMatchMedia();

    renderWithProviders(<AppShell>content</AppShell>, {
      me: { ...mockMe, role: "read_only", permissions: ["org_tenants:read"] },
    });

    expect(screen.getByText("Organization").closest("a")).toHaveAttribute(
      "href",
      "/organization/tenants",
    );
  });

  it("shows Governance and Security advisories for governance:read alone — covers auditor, which the old role-name check excluded", () => {
    stubMatchMedia();

    renderWithProviders(<AppShell>content</AppShell>, {
      me: { ...mockMe, role: "auditor", permissions: ["governance:read"] },
    });

    expect(screen.getByText("Governance")).toBeInTheDocument();
    expect(screen.getByText("Security advisories")).toBeInTheDocument();
  });

  it("points Organization at Org settings for a custom role bundling org_memberships:write — takes priority over the always-available Tenants/Usage tabs", () => {
    stubMatchMedia();

    renderWithProviders(<AppShell>content</AppShell>, {
      me: {
        ...mockMe,
        role: "Deploy Bot",
        permissions: ["org_memberships:write"],
      },
    });

    expect(screen.getByText("Organization").closest("a")).toHaveAttribute(
      "href",
      "/organization/settings",
    );
    expect(screen.queryByText("Governance")).not.toBeInTheDocument();
  });

  it("shows Governance/Security advisories and points Organization at Org settings for a principal with every permission (e.g. admin)", () => {
    stubMatchMedia();

    renderWithProviders(<AppShell>content</AppShell>, { me: mockMe });

    expect(screen.getByText("Governance")).toBeInTheDocument();
    expect(screen.getByText("Security advisories")).toBeInTheDocument();
    expect(screen.getByText("Organization").closest("a")).toHaveAttribute(
      "href",
      "/organization/settings",
    );
  });

  it("Registry and Access are always one flat link each, to their first tab", () => {
    stubMatchMedia();

    renderWithProviders(<AppShell>content</AppShell>, {
      me: { ...mockMe, permissions: [] },
    });

    expect(screen.getByText("Registry").closest("a")).toHaveAttribute(
      "href",
      "/registry/upstreams",
    );
    expect(screen.getByText("Access").closest("a")).toHaveAttribute(
      "href",
      "/access/users",
    );
  });

  it("links the avatar to /account — reached from the avatar, not the sidebar, regardless of role", () => {
    stubMatchMedia();

    renderWithProviders(<AppShell>content</AppShell>, { me: mockMe });

    expect(screen.getByLabelText("Account")).toHaveAttribute(
      "href",
      "/account",
    );
  });
});
