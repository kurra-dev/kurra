import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";

import { NotFound } from "@/screens/not-found";

vi.mock("@tanstack/react-router", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("@tanstack/react-router")>();
  return {
    ...actual,
    Link: ({ to, children }: { to: string; children: React.ReactNode }) => (
      <a href={to}>{children}</a>
    ),
  };
});

describe("NotFound", () => {
  it("renders a branded 404 with a way back", () => {
    render(<NotFound />);
    expect(screen.getByText("kurra")).toBeInTheDocument();
    expect(screen.getByText("404")).toBeInTheDocument();
    expect(screen.getByText("Page not found")).toBeInTheDocument();
    const link = screen.getByRole("link", { name: /back to kurra/i });
    expect(link).toHaveAttribute("href", "/");
  });
});
