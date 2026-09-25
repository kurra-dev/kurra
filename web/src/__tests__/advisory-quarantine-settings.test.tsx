import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor, fireEvent, within } from "@testing-library/react";

import { TenantSettings } from "@/screens/tenant-settings";
import { Org } from "@/screens/org";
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

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

const baseEntitlements = {
  advisory_quarantine: true,
  advanced_rbac: false,
  sso: false,
  max_tenants: 0,
  max_upstreams: 0,
};

function stubFetch(opts: {
  tenantSettings?: Record<string, unknown>;
  orgSettings?: Record<string, unknown>;
  licensed?: boolean;
  onPutTenantSettings?: (body: Record<string, unknown>) => void;
  onPutOrgSettings?: (body: Record<string, unknown>) => void;
}) {
  const ownTenant = {
    id: mockMe.tenant.id,
    organization_id: mockMe.organization.id,
    name: mockMe.tenant.name,
    slug: mockMe.tenant.slug,
    max_upstreams: 10,
    settings: opts.tenantSettings ?? {},
    created_at: "2026-01-01T00:00:00Z",
  };

  vi.stubGlobal(
    "fetch",
    vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";

      if (url.endsWith("/entitlements")) {
        return Promise.resolve(
          jsonResponse({
            ...baseEntitlements,
            advisory_quarantine: opts.licensed ?? true,
          }),
        );
      }
      if (url.match(/\/organizations\/[^/]+\/settings$/) && method === "GET") {
        return Promise.resolve(jsonResponse(opts.orgSettings ?? {}));
      }
      if (url.match(/\/organizations\/[^/]+\/settings$/) && method === "PUT") {
        const body = JSON.parse(init?.body as string).settings;
        opts.onPutOrgSettings?.(body);
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      if (url.endsWith(`/organizations/${mockMe.organization.id}/tenants`)) {
        return Promise.resolve(jsonResponse({ data: [ownTenant] }));
      }
      if (url.endsWith(`/organizations/${mockMe.organization.id}/members`)) {
        return Promise.resolve(jsonResponse({ data: [] }));
      }
      if (
        url.includes("/tenants/") &&
        url.includes("/settings") &&
        method === "PUT"
      ) {
        const body = JSON.parse(init?.body as string).settings;
        opts.onPutTenantSettings?.(body);
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      if (url.endsWith("/bucket") && method === "GET") {
        return Promise.resolve(
          jsonResponse(
            { error: { code: "not_found", message: "not configured" } },
            404,
          ),
        );
      }
      return Promise.resolve(jsonResponse({ data: [] }));
    }),
  );
}

describe("AdvisoryQuarantineSection (Tenant Settings)", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    toast.error.mockClear();
  });

  it("shows the locked Enterprise state when unlicensed", async () => {
    stubFetch({ licensed: false });
    renderWithProviders(<TenantSettings tenantID={mockMe.tenant.id} />);

    await waitFor(() => {
      expect(screen.getByText("Vulnerability enforcement")).toBeInTheDocument();
    });
    // Locked content is aria-disabled, per EnterprisePanel's own pattern.
    expect(
      screen.getByText("Vulnerability enforcement").closest(".relative"),
    ).toBeTruthy();
    expect(
      screen.queryByRole("switch", { name: "NPM advisories enabled" }),
    ).not.toBeInTheDocument();
  });

  it("licensed and disabled by default: shows the switch off, no threshold controls", async () => {
    stubFetch({ licensed: true, tenantSettings: {} });
    renderWithProviders(<TenantSettings tenantID={mockMe.tenant.id} />);

    const npmSwitch = await screen.findByRole("switch", {
      name: "NPM advisories disabled",
    });
    expect(npmSwitch).not.toBeChecked();
    expect(screen.queryByText("Quarantine at")).not.toBeInTheDocument();
  });

  it("turning Enabled on saves default thresholds merged with existing settings", async () => {
    const onPut = vi.fn();
    stubFetch({
      licensed: true,
      tenantSettings: { disabled_ecosystems: ["cargo"] },
      onPutTenantSettings: onPut,
    });
    renderWithProviders(<TenantSettings tenantID={mockMe.tenant.id} />);

    const npmSwitch = await screen.findByRole("switch", {
      name: "NPM advisories disabled",
    });
    fireEvent.click(npmSwitch);

    await waitFor(() => {
      expect(onPut).toHaveBeenCalledWith(
        expect.objectContaining({
          disabled_ecosystems: ["cargo"],
          npm_advisory_quarantine_enabled: true,
          npm_advisory_quarantine_severity: "high",
          npm_advisory_block_severity: "critical",
        }),
      );
    });
  });

  it("shows the live preview strip once enabled, reflecting the configured thresholds", async () => {
    stubFetch({
      licensed: true,
      tenantSettings: {
        npm_advisory_quarantine_enabled: true,
        npm_advisory_quarantine_severity: "high",
        npm_advisory_block_severity: "critical",
      },
    });
    renderWithProviders(<TenantSettings tenantID={mockMe.tenant.id} />);

    await screen.findByText("Quarantine at");
    const strips = screen.getAllByText("What this does right now");
    const npmStrip = strips[0]!.closest("div")?.parentElement as HTMLElement;
    // low and moderate both allow at these thresholds (quarantine at
    // high, block at critical) — two "allow" segments, one each of
    // "quarantine"/"block".
    expect(within(npmStrip).getAllByText("allow")).toHaveLength(2);
    expect(within(npmStrip).getByText("quarantine")).toBeInTheDocument();
    expect(within(npmStrip).getByText("block")).toBeInTheDocument();
  });

  it("shows the organization's floor as a caption when one is set for this key", async () => {
    stubFetch({
      licensed: true,
      tenantSettings: {
        osv_quarantine_enabled: true,
        osv_quarantine_severity: "high",
        osv_block_severity: "high",
      },
      orgSettings: { osv_block_severity: "critical" },
    });
    renderWithProviders(<TenantSettings tenantID={mockMe.tenant.id} />);

    await waitFor(() => {
      expect(
        screen.getByText("Your organization requires at least critical"),
      ).toBeInTheDocument();
    });
  });
});

describe("OrgVulnerabilityFloorSection (Organization Settings)", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    toast.error.mockClear();
  });

  it("licensed and unset by default: floor switches off, no Select shown", async () => {
    stubFetch({ licensed: true, orgSettings: {} });
    renderWithProviders(<Org />);

    const switches = await screen.findAllByRole("switch", {
      name: "Block at — set org-wide",
    });
    expect(switches).toHaveLength(2); // npm and OSV, each independently toggleable
    for (const s of switches) {
      expect(s).not.toBeChecked();
    }
  });

  it("turning a floor on saves the default value under that key alone", async () => {
    const onPut = vi.fn();
    stubFetch({ licensed: true, orgSettings: {}, onPutOrgSettings: onPut });
    renderWithProviders(<Org />);

    const switches = await screen.findAllByRole("switch", {
      name: "Block at — set org-wide",
    });
    fireEvent.click(switches[0]!); // npm's Block-at floor

    await waitFor(() => {
      expect(onPut).toHaveBeenCalledWith(
        expect.objectContaining({ npm_advisory_block_severity: "high" }),
      );
    });
  });

  it("shows the live preview strip once at least one floor is set", async () => {
    stubFetch({
      licensed: true,
      orgSettings: {
        osv_quarantine_severity: "high",
        osv_block_severity: "critical",
      },
    });
    renderWithProviders(<Org />);

    await screen.findByText("OSV.dev");
    const strips = screen.getAllByText("What this does right now");
    expect(strips).toHaveLength(1); // only OSV has a floor set, npm doesn't
    const osvStrip = strips[0]!.closest("div")?.parentElement as HTMLElement;
    expect(within(osvStrip).getAllByText("allow")).toHaveLength(2);
    expect(within(osvStrip).getByText("quarantine")).toBeInTheDocument();
    expect(within(osvStrip).getByText("block")).toBeInTheDocument();
  });

  it("turning an active floor back off clears the key", async () => {
    const onPut = vi.fn();
    stubFetch({
      licensed: true,
      orgSettings: { osv_block_severity: "critical" },
      onPutOrgSettings: onPut,
    });
    renderWithProviders(<Org />);

    const switches = await screen.findAllByRole("switch", {
      name: "Block at — set org-wide",
    });
    fireEvent.click(switches[1]!); // OSV's Block-at floor, already on

    await waitFor(() => {
      expect(onPut).toHaveBeenCalled();
    });
    const saved = onPut.mock.calls[0]![0] as Record<string, unknown>;
    expect(
      "osv_block_severity" in saved && saved.osv_block_severity !== undefined,
    ).toBe(false);
  });
});
