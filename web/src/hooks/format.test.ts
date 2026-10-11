import { describe, expect, it } from "vitest";

import { EMPTY_VALUE, formatUtcTimestamp } from "./format";

describe("formatUtcTimestamp (G-43)", () => {
  it("formats an ISO string as UTC to the second", () => {
    expect(formatUtcTimestamp("2026-09-29T10:14:07.512Z")).toBe(
      "2026-09-29 10:14:07Z",
    );
  });

  it("converts offsets to UTC", () => {
    expect(formatUtcTimestamp("2026-09-29T12:14:07+02:00")).toBe(
      "2026-09-29 10:14:07Z",
    );
  });

  it("accepts Date and epoch ms", () => {
    expect(formatUtcTimestamp(new Date(Date.UTC(2026, 0, 2, 3, 4, 5)))).toBe(
      "2026-01-02 03:04:05Z",
    );
    expect(formatUtcTimestamp(Date.UTC(2026, 0, 2, 3, 4, 5))).toBe(
      "2026-01-02 03:04:05Z",
    );
  });

  it("returns the empty-value en dash for unparseable input (G-44)", () => {
    expect(formatUtcTimestamp("not a date")).toBe(EMPTY_VALUE);
    expect(EMPTY_VALUE).toBe("–");
  });
});
