import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, within, waitFor, fireEvent } from "@testing-library/react";

import { Governance } from "@/screens/governance";
import { renderWithProviders, mockMe } from "@/test/render";

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("sonner", () => ({ toast }));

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

const overrides = [
  {
    ecosystem: "npm",
    name: "left-pad",
    version: "1.3.0",
    decision: "quarantine",
    reason: "flagged for review",
    set_by: "u1",
    set_at: "2026-09-01T00:00:00Z",
  },
  {
    ecosystem: "npm",
    name: "event-stream",
    version: "3.3.6",
    decision: "quarantine",
    reason: "flagged for review",
    set_by: "u1",
    set_at: "2026-09-01T00:00:00Z",
  },
  {
    ecosystem: "pypi",
    name: "evil-pkg",
    decision: "block",
    reason: "known malicious",
    set_by: "u2",
    set_at: "2026-08-01T00:00:00Z",
  },
  {
    ecosystem: "npm",
    name: "osv-flagged-pkg",
    decision: "block",
    reason: "GHSA-xxxx-xxxx-xxxx",
    set_by: "",
    set_at: "2026-08-15T00:00:00Z",
  },
];

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

function stubFetch(entitlements: Record<string, unknown>, data = overrides) {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.includes("/entitlements"))
        return Promise.resolve(jsonResponse(entitlements));
      if (url.includes("/artifacts/governance")) {
        if (init?.method === "DELETE" || init?.method === "POST") {
          return Promise.resolve(jsonResponse({}));
        }
        return Promise.resolve(jsonResponse({ data }));
      }
      return Promise.resolve(jsonResponse({}));
    }),
  );
}

describe("Governance", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    toast.success.mockClear();
    toast.error.mockClear();
  });

  it("locks the panel when artifact_governance isn't entitled", async () => {
    stubFetch({
      max_tenants: 0,
      max_upstreams: 0,
      sso: false,
      advanced_rbac: false,
      artifact_governance: false,
    });

    renderWithProviders(<Governance />);

    await waitFor(() => {
      expect(
        screen.getByText(/Not included in your current plan/),
      ).toBeInTheDocument();
    });
  });

  it("defaults to the Isolated tab and lists quarantined artifacts", async () => {
    stubFetch({
      max_tenants: 0,
      max_upstreams: 0,
      sso: false,
      advanced_rbac: false,
      artifact_governance: true,
    });

    renderWithProviders(<Governance />);

    await waitFor(() => {
      expect(screen.getByText("left-pad")).toBeInTheDocument();
    });
    expect(screen.getByText("event-stream")).toBeInTheDocument();
    expect(screen.queryByText("evil-pkg")).not.toBeInTheDocument();
    expect(screen.getAllByText("Escalate")).toHaveLength(2);
  });

  it("switches to the Denylisted tab", async () => {
    stubFetch({
      max_tenants: 0,
      max_upstreams: 0,
      sso: false,
      advanced_rbac: false,
      artifact_governance: true,
    });

    renderWithProviders(<Governance />);
    await waitFor(() => {
      expect(screen.getByText("left-pad")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("tab", { name: /Denylisted/ }));

    await waitFor(() => {
      expect(screen.getByText("evil-pkg")).toBeInTheDocument();
    });
    expect(screen.queryByText("left-pad")).not.toBeInTheDocument();
    // Denylisted rows have no Escalate action — Block is already permanent.
    expect(screen.queryByText("Escalate")).not.toBeInTheDocument();
  });

  it("shows the empty state for a tab with nothing in it", async () => {
    stubFetch(
      {
        max_tenants: 0,
        max_upstreams: 0,
        sso: false,
        advanced_rbac: false,
        artifact_governance: true,
      },
      [],
    );

    renderWithProviders(<Governance />);

    await waitFor(() => {
      expect(screen.getByText("Nothing isolated")).toBeInTheDocument();
    });
  });

  it("Escalate re-sets the override to block", async () => {
    stubFetch({
      max_tenants: 0,
      max_upstreams: 0,
      sso: false,
      advanced_rbac: false,
      artifact_governance: true,
    });

    renderWithProviders(<Governance />);
    await waitFor(() => {
      expect(screen.getByText("left-pad")).toBeInTheDocument();
    });

    const row = screen.getByText("left-pad").closest("tr")!;
    fireEvent.click(within(row).getByText("Escalate"));

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith(
        "left-pad escalated to denylist",
      );
    });
    const postCall = (fetch as ReturnType<typeof vi.fn>).mock.calls.find(
      (call) => (call[1] as RequestInit | undefined)?.method === "POST",
    );
    expect(postCall).toBeTruthy();
    expect(JSON.parse(postCall![1].body as string)).toMatchObject({
      ecosystem: "npm",
      name: "left-pad",
      decision: "block",
    });
  });

  it("Release clears the override after confirmation", async () => {
    stubFetch({
      max_tenants: 0,
      max_upstreams: 0,
      sso: false,
      advanced_rbac: false,
      artifact_governance: true,
    });

    renderWithProviders(<Governance />);
    await waitFor(() => {
      expect(screen.getByText("left-pad")).toBeInTheDocument();
    });

    const row = screen.getByText("left-pad").closest("tr")!;
    fireEvent.click(within(row).getByRole("button", { name: "Release" }));
    const dialog = screen.getByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Release" }));

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith(
        "left-pad released back to allow",
      );
    });
  });

  it("hides checkboxes and Escalate/Release when the caller lacks governance:write", async () => {
    stubFetch({
      max_tenants: 0,
      max_upstreams: 0,
      sso: false,
      advanced_rbac: false,
      artifact_governance: true,
    });

    renderWithProviders(<Governance />, {
      me: {
        ...mockMe,
        permissions: mockMe.permissions.filter(
          (p) => p !== "governance:write",
        ),
      },
    });

    await waitFor(() => {
      expect(screen.getByText("left-pad")).toBeInTheDocument();
    });
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    expect(screen.queryByText("Escalate")).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Release" }),
    ).not.toBeInTheDocument();
  });

  it("bulk-releases every selected isolated artifact", async () => {
    stubFetch({
      max_tenants: 0,
      max_upstreams: 0,
      sso: false,
      advanced_rbac: false,
      artifact_governance: true,
    });

    renderWithProviders(<Governance />);
    await waitFor(() => {
      expect(screen.getByText("left-pad")).toBeInTheDocument();
    });

    fireEvent.click(
      screen.getByRole("checkbox", { name: "Select all isolated artifacts" }),
    );
    expect(screen.getByText("2 selected")).toBeInTheDocument();

    // The bulk-action bar's Release button is the first in DOM order,
    // ahead of the per-row ones.
    fireEvent.click(screen.getAllByRole("button", { name: "Release" })[0]!);
    const dialog = screen.getByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Release" }));

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith(
        "Released 2 artifacts back to allow",
      );
    });
  });

  it("shows 'No manual override to clear' for an automated denylist row, with no checkbox", async () => {
    stubFetch({
      max_tenants: 0,
      max_upstreams: 0,
      sso: false,
      advanced_rbac: false,
      artifact_governance: true,
    });

    renderWithProviders(<Governance />);
    await waitFor(() => {
      expect(screen.getByText("left-pad")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("tab", { name: /Denylisted/ }));

    await waitFor(() => {
      expect(screen.getByText("osv-flagged-pkg")).toBeInTheDocument();
    });
    expect(
      screen.getByText("No manual override to clear"),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("checkbox", { name: "Select osv-flagged-pkg" }),
    ).not.toBeInTheDocument();
    expect(
      screen.getByRole("checkbox", { name: "Select evil-pkg" }),
    ).toBeInTheDocument();
  });
});
