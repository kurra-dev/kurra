import { describe, expect, it, vi, afterEach } from "vitest";
import { screen } from "@testing-library/react";

import { AppShell } from "@/components/app-shell";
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

  it("hides Governance and Org settings for a principal with neither permission", () => {
    stubMatchMedia();

    renderWithProviders(<AppShell>content</AppShell>, {
      me: { ...mockMe, permissions: [] },
    });

    expect(screen.queryByText("Governance")).not.toBeInTheDocument();
    expect(screen.queryByText("Org settings")).not.toBeInTheDocument();
  });

  it("shows Governance for governance:read alone — covers auditor, which the old role-name check excluded", () => {
    stubMatchMedia();

    renderWithProviders(<AppShell>content</AppShell>, {
      me: { ...mockMe, role: "auditor", permissions: ["governance:read"] },
    });

    expect(screen.getByText("Governance")).toBeInTheDocument();
    expect(screen.queryByText("Org settings")).not.toBeInTheDocument();
  });

  it("shows Org settings for a custom role bundling org_memberships:write", () => {
    stubMatchMedia();

    renderWithProviders(<AppShell>content</AppShell>, {
      me: {
        ...mockMe,
        role: "Deploy Bot",
        permissions: ["org_memberships:write"],
      },
    });

    expect(screen.getByText("Org settings")).toBeInTheDocument();
    expect(screen.queryByText("Governance")).not.toBeInTheDocument();
  });

  it("shows both for a principal with every permission (e.g. admin)", () => {
    stubMatchMedia();

    renderWithProviders(<AppShell>content</AppShell>, { me: mockMe });

    expect(screen.getByText("Governance")).toBeInTheDocument();
    expect(screen.getByText("Org settings")).toBeInTheDocument();
  });
});
