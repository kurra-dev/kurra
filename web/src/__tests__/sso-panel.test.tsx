import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor, fireEvent } from "@testing-library/react";

import { SSOPanel } from "@/screens/org/sso-panel";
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
      if (url.endsWith("/sso-connections")) {
        return Promise.resolve(jsonResponse({ data: [] }));
      }
      if (url.endsWith("/entitlements")) {
        return Promise.resolve(
          jsonResponse({
            max_tenants: 0,
            max_upstreams: 0,
            sso: true,
            advanced_rbac: false,
            custom_roles: false,
          }),
        );
      }
      if (url.endsWith("/tenants")) {
        return Promise.resolve(
          jsonResponse({
            data: [
              { id: mockMe.tenant.id, organization_id: mockMe.organization.id, name: mockMe.tenant.name, slug: mockMe.tenant.slug, max_upstreams: 10, created_at: "2026-01-01T00:00:00Z" },
              { id: "t2", organization_id: mockMe.organization.id, name: "Data Team", slug: "data-team", max_upstreams: 10, created_at: "2026-01-01T00:00:00Z" },
            ],
          }),
        );
      }
      return Promise.resolve(jsonResponse({ data: [] }));
    }),
  );
}

// The Select components themselves aren't driven open here — same
// "not worth it" tradeoff other tests in this app take with Radix
// Select/DropdownMenu in jsdom (see package-detail.test.tsx/
// org-switcher.test.tsx's own comments): opening one for real needs
// jsdom shims (scrollIntoView, pointer capture) beyond what's worth
// wiring up. This instead proves the regression fix at the DOM level:
// both fields are real <button role="combobox"> Select triggers now,
// not the plain text <input>s they used to be.
describe("SSOPanel", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders Default tenant and Default role as real Selects, not free-text inputs", async () => {
    stubFetch();

    renderWithProviders(<SSOPanel orgID={mockMe.organization.id} />);

    fireEvent.click(screen.getByRole("button", { name: "+ Add connection" }));

    // findByRole("combobox", ...) itself is the regression check: the
    // old field was a plain text <input>, with no combobox role at all.
    await screen.findByRole("combobox", { name: /Default tenant/ });
    expect(screen.queryByPlaceholderText("uuid")).not.toBeInTheDocument();

    screen.getByRole("combobox", { name: /Default role/ });
    // The old free-text field let you type any string; a real Select
    // shows its current value as text content, not an editable input.
    expect(screen.queryByRole("textbox", { name: /Default role/ })).not.toBeInTheDocument();

    await waitFor(() => {
      expect(fetch).toHaveBeenCalledWith(
        expect.stringContaining(`/organizations/${mockMe.organization.id}/tenants`),
        expect.anything(),
      );
    });
  });
});
