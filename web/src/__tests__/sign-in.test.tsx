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
});
