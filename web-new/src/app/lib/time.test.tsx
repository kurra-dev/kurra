import { screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { axe, renderWithProviders } from "@/test/render";

import { browserTimeZone, formatLocalTimestamp, formatUtcLabel } from "./time";
import { Timestamp } from "./timestamp";

describe("formatLocalTimestamp", () => {
  it("draws the instant on the zone's wall clock with the zone's short name", () => {
    expect(
      formatLocalTimestamp("2026-09-29T12:00:07Z", "Pacific/Auckland"),
    ).toBe("2026-09-30 01:00:07 GMT+13");
    expect(
      formatLocalTimestamp("2026-01-15T05:06:07Z", "America/New_York"),
    ).toBe("2026-01-15 00:06:07 EST");
    expect(formatLocalTimestamp("2026-09-29T12:00:07Z", "UTC")).toBe(
      "2026-09-29 12:00:07 UTC",
    );
  });

  it("reads midnight as 00, never 24", () => {
    expect(formatLocalTimestamp("2026-09-29T00:00:00Z", "UTC")).toContain(
      " 00:00:00 ",
    );
  });

  it("defaults to the browser's zone, and an unknown zone falls back to UTC", () => {
    expect(formatLocalTimestamp("2026-09-29T12:00:07Z")).toBe(
      formatLocalTimestamp("2026-09-29T12:00:07Z", browserTimeZone()),
    );
    expect(formatLocalTimestamp("2026-09-29T12:00:07Z", "Nope/Zone")).toBe(
      "2026-09-29 12:00:07 UTC",
    );
  });

  it("gives the en dash for input that is not an instant", () => {
    expect(formatLocalTimestamp("yesterday")).toBe("–");
  });
});

describe("formatUtcLabel", () => {
  it("labels the UTC time", () => {
    expect(formatUtcLabel("2026-09-29T12:00:07.512Z")).toBe(
      "2026-09-29 12:00:07 UTC",
    );
    expect(formatUtcLabel("x")).toBe("–");
  });
});

describe("Timestamp", () => {
  it("shows the local time in a time element and the UTC time on focus, also as its description", async () => {
    const { user } = renderWithProviders(
      <Timestamp iso="2026-09-29T12:00:07Z" timeZone="Pacific/Auckland" />,
    );
    const el = screen.getByText("2026-09-30 01:00:07 GMT+13");
    expect(el.tagName).toBe("TIME");
    expect(el).toHaveAttribute("datetime", "2026-09-29T12:00:07Z");
    await user.tab();
    expect(el).toHaveFocus();
    await waitFor(() =>
      expect(
        screen.getAllByText("2026-09-29 12:00:07 UTC").length,
      ).toBeGreaterThan(0),
    );
    expect(el).toHaveAccessibleDescription("2026-09-29 12:00:07 UTC");
  });

  it("shows an en dash without an instant", () => {
    renderWithProviders(<Timestamp iso={undefined} />);
    expect(screen.getByText("–")).toBeInTheDocument();
  });

  it("has no axe violations", async () => {
    const { container } = renderWithProviders(
      <Timestamp iso="2026-09-29T12:00:07Z" />,
    );
    expect(await axe(container)).toHaveNoViolations();
  });
});
