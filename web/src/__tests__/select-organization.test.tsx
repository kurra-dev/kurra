import { describe, expect, it, vi, afterEach } from "vitest";
import { render, screen, fireEvent, waitFor } from "@testing-library/react";

import { SelectOrganization } from "@/screens/select-organization";

function jsonResponse(status: number, body: unknown) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

describe("SelectOrganization", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("lists every organization returned by the info call", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        jsonResponse(200, {
          login: "octocat",
          name: "",
          avatar_url: "",
          organizations: [
            { id: "org-1", name: "Acme Corp", role: "Owner", tenant_count: 3 },
            { id: "org-2", name: "Widget Co", role: "Member", tenant_count: 1 },
          ],
        }),
      ),
    );

    render(<SelectOrganization token="tok" />);

    expect(await screen.findByText("Acme Corp")).toBeInTheDocument();
    expect(screen.getByText("Widget Co")).toBeInTheDocument();
    expect(screen.getByText("Owner")).toBeInTheDocument();
    expect(screen.getByText("3 tenants")).toBeInTheDocument();
    expect(screen.getByText("1 tenant")).toBeInTheDocument();
  });

  it("clicking an organization posts organization_id and navigates on success", async () => {
    Object.defineProperty(window, "location", {
      value: { href: "" },
      writable: true,
    });

    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        jsonResponse(200, {
          login: "octocat",
          name: "",
          avatar_url: "",
          organizations: [{ id: "org-1", name: "Acme Corp", role: "Owner", tenant_count: 3 }],
        }),
      )
      .mockResolvedValueOnce(jsonResponse(200, { ok: true }));
    vi.stubGlobal("fetch", fetchMock);

    render(<SelectOrganization token="tok" />);

    fireEvent.click(await screen.findByText("Acme Corp"));

    await waitFor(() => {
      expect(window.location.href).toBe("/dashboard/packages");
    });

    const postCall = fetchMock.mock.calls[1]!;
    expect(postCall[0]).toBe("/oauth/github/select-organization");
    expect(JSON.parse(postCall[1].body)).toEqual({
      token: "tok",
      organization_id: "org-1",
    });
  });

  it("+ Create a new organization navigates to onboarding with the returned token", async () => {
    Object.defineProperty(window, "location", {
      value: { href: "" },
      writable: true,
    });

    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        jsonResponse(200, { login: "octocat", name: "", avatar_url: "", organizations: [] }),
      )
      .mockResolvedValueOnce(jsonResponse(200, { onboarding_token: "fresh-token" }));
    vi.stubGlobal("fetch", fetchMock);

    render(<SelectOrganization token="tok" />);

    fireEvent.click(await screen.findByRole("button", { name: /create a new organization/i }));

    await waitFor(() => {
      expect(window.location.href).toBe(
        "/dashboard/onboarding?token=fresh-token",
      );
    });
  });
});
