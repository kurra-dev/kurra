import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor, fireEvent } from "@testing-library/react";

import { SwitcherDialog } from "@/components/switcher-dialog";
import { renderWithProviders, mockMe } from "@/test/render";

// Regression coverage for replacing switcher-dialog.tsx's mockOrgs
// placeholder with real data from GET /api/v1/organizations (member-
// scoped — see internal/api's listMyOrganizationsHandler).
const organizations = [
  {
    id: mockMe.organization.id,
    name: mockMe.organization.name,
    slug: "acme",
    max_tenants: 1,
    created_at: "2026-01-01T00:00:00Z",
  },
  {
    id: "org2",
    name: "Globex",
    slug: "globex",
    max_tenants: 1,
    created_at: "2026-01-01T00:00:00Z",
  },
];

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
      if (url.includes("/api/v1/organizations")) {
        return Promise.resolve(jsonResponse({ data: organizations }));
      }
      return Promise.resolve(jsonResponse({}));
    }),
  );
}

describe("SwitcherDialog", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders every organization from the real {data: [...]} envelope", async () => {
    stubFetch();

    renderWithProviders(<SwitcherDialog open={true} onOpenChange={vi.fn()} />);

    await waitFor(() => {
      expect(screen.getByText("Globex")).toBeInTheDocument();
    });
    expect(screen.getByText(mockMe.organization.name)).toBeInTheDocument();
  });

  it("only lets the current organization be selected — others are disabled", async () => {
    stubFetch();
    const onOpenChange = vi.fn();

    renderWithProviders(
      <SwitcherDialog open={true} onOpenChange={onOpenChange} />,
    );

    await waitFor(() => {
      expect(screen.getByText("Globex")).toBeInTheDocument();
    });

    const otherOrgButton = screen.getByText("Globex").closest("button")!;
    expect(otherOrgButton).toBeDisabled();

    const currentOrgButton = screen
      .getByText(mockMe.organization.name)
      .closest("button")!;
    expect(currentOrgButton).not.toBeDisabled();

    fireEvent.click(currentOrgButton);
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });
});
