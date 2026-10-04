import type { ReactNode } from "react";
import { screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";
import { untranslatedText } from "@/test/pseudo";

import { NotFound } from "./not-found";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ to, children, ...rest }: { to: string; children: ReactNode }) => (
    <a href={to} {...rest}>
      {children}
    </a>
  ),
}));

describe("NotFound", () => {
  it("names the problem and links to Search", () => {
    renderWithProviders(<NotFound />);
    expect(
      screen.getByRole("heading", { level: 1, name: "Page not found" }),
    ).toBeInTheDocument();
    expect(
      screen.getByText("The address may be wrong, or the page may have moved."),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to Search" })).toHaveAttribute(
      "href",
      "/",
    );
  });

  it("every word comes from the catalog", async () => {
    const { container } = renderWithProviders(<NotFound />, {
      locale: "en-XA",
    });
    await screen.findByRole("heading", { level: 1 });
    expect(untranslatedText(container)).toEqual([]);
  });
});
