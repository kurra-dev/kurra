import { describe, expect, it, vi, beforeEach, afterEach } from "vitest";
import { render, screen, fireEvent, waitFor } from "@testing-library/react";

import { TerraformAuthorize } from "@/screens/terraform-authorize";
import { mockMe } from "@/test/render";

const search = {
  redirect_uri: "http://localhost:10000/callback",
  state: "xyz-state",
  client_id: "kurra-terraform-cli",
  code_challenge: "abc",
  code_challenge_method: "S256",
};

describe("TerraformAuthorize", () => {
  beforeEach(() => {
    // jsdom throws on a real navigation assignment — stub it out so the
    // click handler can run without crashing the test. See sign-in.test.tsx.
    Object.defineProperty(window, "location", {
      value: { href: "", pathname: "/dashboard/terraform-authorize" },
      writable: true,
    });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("shows the requesting client and the signed-in tenant", () => {
    render(<TerraformAuthorize me={mockMe} search={search} />);
    expect(screen.getByText(/kurra-terraform-cli/)).toBeInTheDocument();
    expect(screen.getByText("Acme Corp / Production")).toBeInTheDocument();
  });

  it("posts the request and navigates the browser to the returned redirect_uri", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(
          JSON.stringify({
            redirect_uri:
              "http://localhost:10000/callback?code=abc&state=xyz-state",
          }),
          { status: 200, headers: { "content-type": "application/json" } },
        ),
      ),
    );

    render(<TerraformAuthorize me={mockMe} search={search} />);
    fireEvent.click(screen.getByRole("button", { name: /authorize/i }));

    await waitFor(() => {
      expect(window.location.href).toBe(
        "http://localhost:10000/callback?code=abc&state=xyz-state",
      );
    });
  });

  it("shows a friendly error and no Authorize button when required parameters are missing", () => {
    render(
      <TerraformAuthorize me={mockMe} search={{ ...search, state: "" }} />,
    );
    expect(
      screen.getByText(/missing required parameters/i),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: /authorize/i }),
    ).not.toBeInTheDocument();
  });

  it("surfaces an API error inline without navigating away", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(
          JSON.stringify({
            error: { code: "bad_request", message: "invalid login request" },
          }),
          { status: 400, headers: { "content-type": "application/json" } },
        ),
      ),
    );

    render(<TerraformAuthorize me={mockMe} search={search} />);
    fireEvent.click(screen.getByRole("button", { name: /authorize/i }));

    await waitFor(() => {
      expect(screen.getByText("invalid login request")).toBeInTheDocument();
    });
    expect(window.location.href).toBe("");
  });
});
