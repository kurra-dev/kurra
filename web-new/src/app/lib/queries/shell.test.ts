import { describe, expect, it, vi } from "vitest";

import { countPages } from "./shell";

const page = (n: number, next?: string) => ({
  data: Array.from({ length: n }, (_, i) => ({ id: String(i) })),
  meta: next ? { has_more: true, next_cursor: next } : { has_more: false },
});

describe("countPages", () => {
  it("is the row count when the list fits on one page", async () => {
    expect(await countPages(async () => page(3))).toBe(3);
    expect(await countPages(async () => page(0))).toBe(0);
  });

  it("follows next_cursor and sums every page (the multi-page case)", async () => {
    const fetchPage = vi
      .fn()
      .mockResolvedValueOnce(page(200, "c1"))
      .mockResolvedValueOnce(page(200, "c2"))
      .mockResolvedValueOnce(page(7));
    expect(await countPages(fetchPage)).toBe(407);
    expect(fetchPage.mock.calls.map((c) => c[0])).toEqual([
      undefined,
      "c1",
      "c2",
    ]);
  });

  it("is unknown (null) for an implausibly long list, never a wrong number", async () => {
    expect(await countPages(async () => page(200, "more"))).toBeNull();
  });
});
