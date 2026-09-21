import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor, fireEvent } from "@testing-library/react";

import { TenantSettings } from "@/screens/tenant-settings";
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

const otherTenant = {
  id: "t2",
  organization_id: mockMe.organization.id,
  name: "Data Team",
  slug: "data-team",
  max_upstreams: 10,
  settings: { disabled_ecosystems: ["npm"], npm_upstream_url: "https://registry.acme.internal" },
  created_at: "2026-01-01T00:00:00Z",
};

const ownTenant = {
  id: mockMe.tenant.id,
  organization_id: mockMe.organization.id,
  name: mockMe.tenant.name,
  slug: mockMe.tenant.slug,
  max_upstreams: 10,
  settings: {},
  created_at: "2026-01-01T00:00:00Z",
};

function stubFetch(
  overrides: {
    tenants?: unknown[];
    onPutSettings?: (tenantID: string, body: Record<string, unknown>) => void;
    onDelete?: (tenantID: string) => void;
  } = {},
) {
  const tenants = overrides.tenants ?? [ownTenant, otherTenant];
  vi.stubGlobal(
    "fetch",
    vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      if (url.endsWith(`/organizations/${mockMe.organization.id}/tenants`) && method === "GET") {
        return Promise.resolve(jsonResponse({ data: tenants }));
      }
      if (url.endsWith(`/organizations/${mockMe.organization.id}/members`)) {
        return Promise.resolve(jsonResponse({ data: [] }));
      }
      if (url.includes("/settings") && method === "PUT") {
        const body = JSON.parse(init?.body as string).settings;
        const tenantID = url.match(/\/tenants\/([^/]+)\/settings/)?.[1] ?? "";
        overrides.onPutSettings?.(tenantID, body);
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      if (url.match(/\/tenants\/[^/]+$/) && method === "PUT") {
        const body = JSON.parse(init?.body as string);
        return Promise.resolve(
          jsonResponse({ ...ownTenant, id: url.split("/").pop(), name: body.name }),
        );
      }
      if (url.includes(`/organizations/${mockMe.organization.id}/tenants/`) && method === "DELETE") {
        const tenantID = url.split("/").pop() ?? "";
        overrides.onDelete?.(tenantID);
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      if (url.endsWith("/bucket") && method === "GET") {
        return Promise.resolve(
          jsonResponse({ error: { code: "not_found", message: "not configured" } }, 404),
        );
      }
      if (url.includes("/api/v1/storage")) {
        return Promise.resolve(jsonResponse({ kind: "s3", bucket: "kurra-dev", region: "us-east-1" }));
      }
      return Promise.resolve(jsonResponse({ data: [] }));
    }),
  );
}

describe("TenantSettings", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    toast.success.mockClear();
    toast.error.mockClear();
  });

  it("shows a not-found state for a tenant id that doesn't belong to this org", async () => {
    stubFetch({ tenants: [ownTenant] });

    renderWithProviders(<TenantSettings tenantID="does-not-exist" />);

    await waitFor(() => {
      expect(screen.getByText("Tenant not found")).toBeInTheDocument();
    });
  });

  it("renders every section fully interactive for the caller's own current tenant", async () => {
    stubFetch({ tenants: [ownTenant] });

    renderWithProviders(<TenantSettings tenantID={ownTenant.id} />);

    await waitFor(() => {
      expect(screen.getByRole("heading", { name: ownTenant.name })).toBeInTheDocument();
    });
    // No "viewing from elsewhere" banner for your own tenant.
    expect(screen.queryByText(/You're viewing this tenant from/)).not.toBeInTheDocument();
    // Ecosystem switches aren't disabled.
    const npmSwitch = screen.getByRole("switch", { name: "npm enabled" });
    expect(npmSwitch).not.toBeDisabled();
    // Bucket section renders the real embedded form, not a placeholder.
    expect(screen.getByLabelText(/^Bucket/)).toBeInTheDocument();
  });

  it("renames a tenant — works for any tenant in the org, not just your own", async () => {
    stubFetch({ tenants: [otherTenant] });

    renderWithProviders(<TenantSettings tenantID={otherTenant.id} />);

    await waitFor(() => {
      expect(screen.getByRole("heading", { name: otherTenant.name })).toBeInTheDocument();
    });

    const nameInput = screen.getByLabelText("Name");
    fireEvent.change(nameInput, { target: { value: "Data Team (renamed)" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith("Tenant renamed");
    });
  });

  it("shows a switch-tenant prompt and read-only settings/bucket for a tenant other than the caller's own", async () => {
    stubFetch({ tenants: [otherTenant] });

    renderWithProviders(<TenantSettings tenantID={otherTenant.id} />);

    await waitFor(() => {
      expect(screen.getByText(/You're viewing this tenant from/)).toBeInTheDocument();
    });
    expect(
      screen.getByRole("button", { name: `Switch to ${otherTenant.name}` }),
    ).toBeInTheDocument();

    // Ecosystem toggle reflects the real (already-disabled) value, but
    // can't be flipped from here.
    const npmSwitch = screen.getByRole("switch", { name: "npm disabled" });
    expect(npmSwitch).toBeDisabled();
    expect(npmSwitch).toHaveAttribute("aria-checked", "false");

    // Bucket section is a placeholder, not the real form — no bucket
    // read/write endpoint exists for a tenant you're not signed into.
    expect(screen.queryByLabelText(/^Bucket/)).not.toBeInTheDocument();
    expect(screen.getByText(/Only viewable while signed into Data Team/)).toBeInTheDocument();
  });

  it("toggles an ecosystem's enabled state for the caller's own tenant, merging into the existing settings object", async () => {
    let saved: Record<string, unknown> | undefined;
    stubFetch({
      tenants: [{ ...ownTenant, settings: { npm_upstream_url: "https://registry.acme.internal" } }],
      onPutSettings: (_id, body) => {
        saved = body;
      },
    });

    renderWithProviders(<TenantSettings tenantID={ownTenant.id} />);

    const npmSwitch = await screen.findByRole("switch", { name: "npm enabled" });
    fireEvent.click(npmSwitch);

    await waitFor(() => {
      expect(saved).toEqual({
        npm_upstream_url: "https://registry.acme.internal",
        disabled_ecosystems: ["npm"],
      });
    });
  });

  it("deletes a tenant other than the caller's own without signing out", async () => {
    let deletedID: string | undefined;
    stubFetch({
      tenants: [otherTenant],
      onDelete: (id) => {
        deletedID = id;
      },
    });

    renderWithProviders(<TenantSettings tenantID={otherTenant.id} />);

    await waitFor(() => {
      expect(screen.getByRole("heading", { name: otherTenant.name })).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("button", { name: "Delete tenant" }));
    const dialog = await screen.findByRole("alertdialog");
    const input = dialog.querySelector(`input[placeholder="${otherTenant.name}"]`) as HTMLInputElement;
    fireEvent.change(input, { target: { value: otherTenant.name } });
    fireEvent.click(screen.getByRole("button", { name: "Delete tenant", hidden: false }));

    await waitFor(() => {
      expect(deletedID).toBe(otherTenant.id);
    });
    expect(toast.success).toHaveBeenCalledWith(`Deleted ${otherTenant.name}`);
  });
});
