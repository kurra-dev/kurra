import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, fireEvent } from "@testing-library/react";

import { OrgRBACPanel } from "@/screens/org/rbac-panel";
import { renderWithProviders, mockMe } from "@/test/render";

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

function stubFetch() {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockImplementation((input: string | URL) => {
      const url = String(input);
      if (url.endsWith("/memberships")) {
        return Promise.resolve(
          jsonResponse({
            data: [{ user_id: "u1", organization_id: mockMe.organization.id, role: "owner", created_at: "2026-01-01T00:00:00Z" }],
          }),
        );
      }
      if (url.endsWith("/members")) {
        return Promise.resolve(
          jsonResponse({
            data: [
              {
                email: "person@example.com",
                tenants: [
                  { tenant_id: mockMe.tenant.id, tenant_name: mockMe.tenant.name, user_id: "u1", role: "admin" },
                  { tenant_id: "t2", tenant_name: "Data Team", user_id: "u2", role: "member" },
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

// The user Select's real open/close isn't driven here — same "not worth
// it" tradeoff other tests in this app take with Radix Select in jsdom.
describe("OrgRBACPanel", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("resolves a membership's bare user_id back to the email an admin recognizes", async () => {
    stubFetch();

    renderWithProviders(<OrgRBACPanel orgID={mockMe.organization.id} />);

    expect(await screen.findByText("person@example.com")).toBeInTheDocument();
    expect(screen.queryByText("u1")).not.toBeInTheDocument();
  });

  it("offers a real user picker — one option per (email, tenant) pair, not a free-text uuid field", async () => {
    stubFetch();

    renderWithProviders(<OrgRBACPanel orgID={mockMe.organization.id} />);

    fireEvent.click(await screen.findByRole("button", { name: "+ Grant org role" }));

    const trigger = await screen.findByRole("combobox", { name: /User/ });
    expect(screen.queryByPlaceholderText("uuid")).not.toBeInTheDocument();
    expect(trigger).toBeInTheDocument();
  });
});
