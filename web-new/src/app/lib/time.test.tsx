import { i18n } from "@lingui/core";
import { screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { axe, renderWithProviders } from "@/test/render";

import {
  browserTimeZone,
  formatInstant,
  formatLocalTimestamp,
  formatUtcLabel,
} from "./time";
import { Timestamp } from "./timestamp";

describe("formatInstant", () => {
  const iso = "2026-09-29T12:34:56Z";
  const nz = { timeZone: "Pacific/Auckland" };

  it("draws the presets", () => {
    expect(formatInstant(iso, nz)).toBe("2026-09-30 01:34:56 GMT+13");
    expect(formatInstant(iso, { ...nz, format: "datetime-short" })).toBe(
      "2026-09-30 01:34 GMT+13",
    );
    expect(formatInstant(iso, { ...nz, format: "date" })).toBe("2026-09-30");
    expect(formatInstant(iso, { ...nz, format: "date-long" })).toBe(
      "30 Sep 2026",
    );
    expect(formatInstant(iso, { ...nz, format: "time" })).toBe(
      "01:34:56 GMT+13",
    );
    expect(formatInstant(iso, { ...nz, format: "time-short" })).toBe(
      "01:34 GMT+13",
    );
  });

  it("draws a custom pattern, in the zone's own calendar day", () => {
    expect(formatInstant(iso, { ...nz, format: "yyyy-MM-dd" })).toBe(
      "2026-09-30",
    );
    expect(formatInstant(iso, { ...nz, format: "HH:mm:ss" })).toBe("01:34:56");
    expect(formatInstant(iso, { ...nz, format: "hh:mm a" })).toBe("01:34 AM");
    expect(
      formatInstant("2026-09-29T00:05:00Z", {
        timeZone: "UTC",
        format: "hh:mm a",
      }),
    ).toBe("12:05 AM");
    expect(
      formatInstant("2026-09-29T15:05:00Z", {
        timeZone: "UTC",
        format: "hh:mm a",
      }),
    ).toBe("03:05 PM");
    expect(formatInstant(iso, { ...nz, format: "dd/MM/yy" })).toBe("30/09/26");
  });

  it("copies literal text in brackets and leaves other characters alone", () => {
    expect(
      formatInstant(iso, { timeZone: "UTC", format: "[at] HH:mm, dd MMM" }),
    ).toBe("at 12:34, 29 Sep");
  });

  it("draws the month name and the day period in the active locale", () => {
    try {
      i18n.loadAndActivate({ locale: "fr", messages: {} });
      expect(
        formatInstant(iso, { timeZone: "UTC", format: "dd MMM yyyy" }),
      ).toBe("29 sept. 2026");
      i18n.loadAndActivate({ locale: "de", messages: {} });
      expect(
        formatInstant("2026-09-29T15:05:00Z", {
          timeZone: "UTC",
          format: "hh:mm a",
        }),
      ).toBe("03:05 PM");
    } finally {
      i18n.loadAndActivate({ locale: "en", messages: {} });
    }
    expect(formatInstant(iso, { timeZone: "UTC", format: "dd MMM yyyy" })).toBe(
      "29 Sep 2026",
    );
  });

  it("gives the en dash for an unparseable instant", () => {
    expect(formatInstant("nope", { format: "date" })).toBe("\u2013");
  });
});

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

describe("Timestamp format", () => {
  it("draws the requested shape and still describes the full UTC instant", async () => {
    renderWithProviders(
      <Timestamp
        iso="2026-09-29T12:34:56Z"
        timeZone="Pacific/Auckland"
        format="date"
      />,
    );
    const el = await screen.findByText("2026-09-30");
    expect(el).toHaveAttribute("datetime", "2026-09-29T12:34:56Z");
  });
});
