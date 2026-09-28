import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";

import { WorkloadIdentityPanel } from "@/screens/org/workload-identity-panel";
import { renderWithProviders, mockMe } from "@/test/render";

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

function stubFetch(policies: unknown[] = []) {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockImplementation((input: string | URL) => {
      const url = String(input);
      if (url.endsWith("/workload-identity/trust-policies")) {
        return Promise.resolve(jsonResponse({ data: policies }));
      }
      if (url.endsWith("/tenants")) {
        return Promise.resolve(
          jsonResponse({
            data: [
              {
                id: mockMe.tenant.id,
                organization_id: mockMe.organization.id,
                name: mockMe.tenant.name,
                slug: mockMe.tenant.slug,
                max_upstreams: 10,
                created_at: "2026-01-01T00:00:00Z",
              },
            ],
          }),
        );
      }
      if (url.endsWith("/members")) {
        return Promise.resolve(
          jsonResponse({
            data: [
              {
                email: "alice@example.com",
                tenants: [
                  {
                    tenant_id: mockMe.tenant.id,
                    tenant_name: mockMe.tenant.name,
                    user_id: "u2",
                    role: "admin",
                  },
                ],
              },
            ],
          }),
        );
      }
      return Promise.resolve(jsonResponse({ data: [] }));
    }),
  );
}

// Selects aren't driven open here for the same "not worth jsdom's Radix
// shims" reason sso-panel.test.tsx documents — this proves the fields
// are real <button role="combobox"> Selects and that the list/empty
// state render correctly from a stubbed API response.
describe("WorkloadIdentityPanel", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("shows the empty state with no trust policies configured", async () => {
    stubFetch([]);
    renderWithProviders(
      <WorkloadIdentityPanel orgID={mockMe.organization.id} />,
    );

    await screen.findByText("No trust policies configured");
    expect(
      screen.getByRole("combobox", { name: /Provider/ }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("combobox", { name: /Tenant/ }),
    ).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: /Role/ })).toBeInTheDocument();
  });

  it("lists policies from both providers with their own ref shape", async () => {
    stubFetch([
      {
        id: "p1",
        organization_id: mockMe.organization.id,
        provider: "github_actions",
        repository: "kurra-dev/terraform-kurra",
        ref: "refs/heads/main",
        environment: "",
        tenant_id: mockMe.tenant.id,
        role: "member",
        created_by: "u1",
        created_at: "2026-01-01T00:00:00Z",
      },
      {
        id: "p2",
        organization_id: mockMe.organization.id,
        provider: "gitlab_ci",
        repository: "kurra-dev/terraform-kurra",
        ref: "main",
        environment: "prod",
        tenant_id: mockMe.tenant.id,
        role: "admin",
        created_by: "u2",
        created_at: "2026-01-01T00:00:00Z",
      },
    ]);
    renderWithProviders(
      <WorkloadIdentityPanel orgID={mockMe.organization.id} />,
    );

    await screen.findByRole("table");
    const table = within(screen.getByRole("table"));
    expect(table.getByText("GitHub Actions")).toBeInTheDocument();
    expect(table.getByText("GitLab CI/CD")).toBeInTheDocument();
    expect(table.getByText("refs/heads/main")).toBeInTheDocument();
    // GitLab's own bare-ref shape, distinct from GitHub's
    // "refs/heads/"-prefixed one — proves both render as given, not
    // normalized to a shared shape.
    expect(table.getByText("main")).toBeInTheDocument();
    // Tenant name resolved from the id via useOrgTenants, not shown
    // verbatim — the Select's own (closed) option list renders the same
    // text elsewhere in the DOM, so this is scoped to the table.
    expect(table.getAllByText(mockMe.tenant.name)).toHaveLength(2);
    // Created by: resolved to a display name/email, never the raw
    // user_id — "You" for the signed-in caller's own id (p1, created_by
    // "u1" === mockMe.user_id), the org member list's email for anyone
    // else (p2, created_by "u2" — a different org member).
    expect(table.getByText("You")).toBeInTheDocument();
    expect(table.getByText("alice@example.com")).toBeInTheDocument();
    expect(table.queryByText("u1")).not.toBeInTheDocument();
    expect(table.queryByText("u2")).not.toBeInTheDocument();

    await waitFor(() => {
      expect(fetch).toHaveBeenCalledWith(
        expect.stringContaining(
          `/organizations/${mockMe.organization.id}/workload-identity/trust-policies`,
        ),
        expect.anything(),
      );
    });
  });
});
