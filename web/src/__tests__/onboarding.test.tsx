import { describe, expect, it, vi, afterEach } from "vitest";
import { render, screen, fireEvent, waitFor } from "@testing-library/react";

import { Onboarding } from "@/screens/onboarding";

function mockFetchOnce(status: number, body: unknown) {
  return vi.fn().mockResolvedValue(
    new Response(JSON.stringify(body), {
      status,
      headers: { "content-type": "application/json" },
    }),
  );
}

describe("Onboarding", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders the identity and fresh-signup copy once the token decodes", async () => {
    vi.stubGlobal(
      "fetch",
      mockFetchOnce(200, {
        login: "octocat",
        name: "The Octocat",
        avatar_url: "",
        has_existing_membership: false,
      }),
    );

    render(<Onboarding token="tok" />);

    expect(await screen.findByText("Signed in as octocat")).toBeInTheDocument();
    expect(screen.getByText("Create your organization")).toBeInTheDocument();
    expect(screen.getByText(/Joining an existing org instead/)).toBeInTheDocument();
  });

  it("renders additional-org copy and hides the invite note when has_existing_membership is true", async () => {
    vi.stubGlobal(
      "fetch",
      mockFetchOnce(200, {
        login: "octocat",
        name: "",
        avatar_url: "",
        has_existing_membership: true,
      }),
    );

    render(<Onboarding token="tok" />);

    expect(await screen.findByText("Create a new organization")).toBeInTheDocument();
    expect(screen.queryByText(/Joining an existing org instead/)).not.toBeInTheDocument();
  });

  it("shows a friendly error when the token fails to decode", async () => {
    vi.stubGlobal(
      "fetch",
      mockFetchOnce(400, { error: { code: "bad_request", message: "invalid or expired token" } }),
    );

    render(<Onboarding token="bad" />);

    expect(await screen.findByText("invalid or expired token")).toBeInTheDocument();
  });

  it("submits org_name/tenant_name and navigates on success", async () => {
    Object.defineProperty(window, "location", {
      value: { href: "" },
      writable: true,
    });

    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({ login: "octocat", name: "", avatar_url: "", has_existing_membership: false }),
          { status: 200, headers: { "content-type": "application/json" } },
        ),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ ok: true }), {
          status: 200,
          headers: { "content-type": "application/json" },
        }),
      );
    vi.stubGlobal("fetch", fetchMock);

    render(<Onboarding token="tok" />);

    await screen.findByText("Create your organization");
    fireEvent.change(screen.getByLabelText("Organization name"), {
      target: { value: "Acme Corp" },
    });
    fireEvent.click(screen.getByRole("button", { name: /create organization/i }));

    await waitFor(() => {
      expect(window.location.href).toBe("/dashboard/packages");
    });

    const postCall = fetchMock.mock.calls[1]!;
    expect(postCall[0]).toBe("/oauth/github/onboarding");
    expect(JSON.parse(postCall[1].body)).toEqual({
      token: "tok",
      org_name: "Acme Corp",
      tenant_name: "Production",
    });
  });
});
