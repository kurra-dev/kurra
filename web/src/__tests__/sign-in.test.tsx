import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";

import { SignIn } from "@/screens/sign-in";

describe("SignIn", () => {
  it("renders the brand mark", () => {
    render(<SignIn />);
    expect(screen.getByText("kurra")).toBeInTheDocument();
  });
});
