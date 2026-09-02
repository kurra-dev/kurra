import { describe, expect, it, beforeEach } from "vitest";
import { render, screen, fireEvent } from "@testing-library/react";

import { SignIn } from "@/screens/sign-in";

describe("SignIn", () => {
  beforeEach(() => {
    // jsdom throws on a real navigation assignment — stub it out so the
    // click handler can run without crashing the test.
    Object.defineProperty(window, "location", {
      value: { href: "" },
      writable: true,
    });
  });

  it("renders the brand mark", () => {
    render(<SignIn />);
    expect(screen.getByText("kurra")).toBeInTheDocument();
  });

  it("sends the browser to the real GitHub OAuth login route", () => {
    render(<SignIn />);
    fireEvent.click(
      screen.getByRole("button", { name: /continue with github/i }),
    );
    expect(window.location.href).toBe("/oauth/github/login");
  });

  it("forwards ?next= to the login route when given one", () => {
    // e.g. routes/index.tsx forwarding internal/api/terraform_oauth.go's
    // bounce, so a signed-out `terraform login` lands back on the CLI
    // authorization confirm page instead of the dashboard.
    render(<SignIn next="/oauth/terraform/authz?state=xyz" />);
    fireEvent.click(
      screen.getByRole("button", { name: /continue with github/i }),
    );
    expect(window.location.href).toBe(
      "/oauth/github/login?next=%2Foauth%2Fterraform%2Fauthz%3Fstate%3Dxyz",
    );
  });
});
