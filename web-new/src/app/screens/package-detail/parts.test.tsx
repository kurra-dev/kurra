import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderWithProviders } from "@/test/render";

import { Time } from "./parts";

const DAY_MS = 24 * 60 * 60 * 1000;
const ago = (days: number) =>
  new Date(Date.now() - days * DAY_MS - 1000).toISOString();

describe("Time", () => {
  it("reads as a relative time up to the ceiling", async () => {
    renderWithProviders(<Time iso={ago(30)} maxRelativeDays={30} />);
    expect(await screen.findByText("30 days ago")).toBeInTheDocument();
  });

  it("reads as a calendar date past the ceiling, keeping the exact instant as the tooltip", async () => {
    const iso = ago(31);
    renderWithProviders(<Time iso={iso} maxRelativeDays={30} />);
    const time = await screen.findByRole("time");
    expect(time).toHaveTextContent(/^[A-Z][a-z]{2} \d{1,2}, \d{4}$/);
    expect(time).not.toHaveTextContent("ago");
    expect(time).toHaveAttribute("dateTime", iso);
    expect(time).toHaveAttribute("title");
  });

  it("stays relative at any age without a ceiling", async () => {
    renderWithProviders(<Time iso={ago(400)} />);
    expect(await screen.findByText("400 days ago")).toBeInTheDocument();
  });
});
