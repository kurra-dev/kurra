import { describe, expect, it } from "vitest";

import { pagedCount } from "./shell";

describe("pagedCount", () => {
  it("is the row count when the list fits on one page", () => {
    expect(pagedCount({ data: [1, 2, 3], meta: { has_more: false } })).toBe(3);
    expect(pagedCount({ data: [], meta: { has_more: false } })).toBe(0);
  });
  it("is unknown (null) when there are more pages", () => {
    expect(
      pagedCount({ data: [1, 2], meta: { has_more: true, next_cursor: "c" } }),
    ).toBeNull();
  });
});
