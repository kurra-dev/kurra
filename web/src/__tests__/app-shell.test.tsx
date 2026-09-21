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
    // No real RouterProvider in this test tree (Link is mocked away
    // above instead) — AppShell's own active-nav-highlighting logic only
    // needs a pathname to compare against, not real router state.
    // mockPathname is set per-test (see "stays highlighted on tab 2+"
    // below) rather than hardcoded, so that test can actually exercise
    // the bug it's regression-testing.
    useRouterState: () => mockPathname,
    // GlobalSearch (in the header) calls this — no test here interacts
    // with it, but a real useNavigate() warns without a RouterProvider.
    useNavigate: () => vi.fn(),
  };
});

let mockPathname = "/packages";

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
    mockPathname = "/packages";
  });

  it("hides Compliance for a principal with no governance:read, and points Organization at its one always-visible tab (Usage)", () => {
    stubMatchMedia();

    renderWithProviders(<AppShell>content</AppShell>, {
      me: { ...mockMe, permissions: [] },
    });

    expect(screen.queryByText("Compliance")).not.toBeInTheDocument();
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

  it("shows Compliance, pointed at Governance, for governance:read alone — covers auditor, which the old role-name check excluded", () => {
    stubMatchMedia();

    renderWithProviders(<AppShell>content</AppShell>, {
      me: { ...mockMe, role: "auditor", permissions: ["governance:read"] },
    });

    expect(screen.getByText("Compliance").closest("a")).toHaveAttribute(
      "href",
      "/compliance/governance",
    );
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
    expect(screen.queryByText("Compliance")).not.toBeInTheDocument();
  });

  it("shows Compliance and points Organization at Org settings for a principal with every permission (e.g. admin)", () => {
    stubMatchMedia();

    renderWithProviders(<AppShell>content</AppShell>, { me: mockMe });

    expect(screen.getByText("Compliance").closest("a")).toHaveAttribute(
      "href",
      "/compliance/governance",
    );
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

  it("keeps Access/Organization highlighted on tab 2+, not just the first tab's own path", () => {
    stubMatchMedia();
    mockPathname = "/access/tokens";

    renderWithProviders(<AppShell>content</AppShell>, { me: mockMe });

    expect(screen.getByText("Access").closest("a")).toHaveClass(
      "font-semibold",
    );
    // Sibling sections stay inactive — this isn't just "everything lit up".
    expect(screen.getByText("Registry").closest("a")).not.toHaveClass(
      "font-semibold",
    );
  });

  // The avatar is now a Radix DropdownMenu trigger (profile
  // settings/theme toggle/sign out live inside it) rather than a plain
  // link — same "not worth it" posture as org-switcher.test.tsx's own
  // comment: opening it for real needs pointer-capture support jsdom
  // doesn't have, so this only covers the always-rendered trigger;
  // the menu's actual contents are Playwright-verified against the real
  // dev backend instead.
  it("renders the avatar as a profile dropdown trigger, reached regardless of role — not a plain link to /account anymore", () => {
    stubMatchMedia();

    renderWithProviders(<AppShell>content</AppShell>, { me: mockMe });

    const trigger = screen.getByLabelText("Account");
    expect(trigger.tagName).toBe("BUTTON");
    expect(trigger).toHaveAttribute("aria-haspopup", "menu");
  });

  it("retires the sidebar's own theme toggle button — it moved into the profile dropdown", () => {
    stubMatchMedia();

    renderWithProviders(<AppShell>content</AppShell>, { me: mockMe });

    expect(
      screen.queryByLabelText(/Switch to (dark|light) mode/),
    ).not.toBeInTheDocument();
  });
});
