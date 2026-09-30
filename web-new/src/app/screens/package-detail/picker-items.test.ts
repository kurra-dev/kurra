import { describe, expect, it } from "vitest";

import { visibleItems } from "./picker-items";

const items = Array.from({ length: 120 }, (_, i) => ({
  key: `k${i}`,
  label: `1.${i}.0`,
}));

describe("visibleItems", () => {
  it("shows at most 50 and reports the total", () => {
    const r = visibleItems(items, "", "k0");
    expect(r.shown).toHaveLength(50);
    expect(r.total).toBe(120);
  });
  it("keeps the selected item present even when it is past the cut", () => {
    const r = visibleItems(items, "", "k100");
    expect(r.shown[0]?.key).toBe("k100");
    expect(r.shown).toHaveLength(51);
  });
  it("filters by label, case-insensitively, and does not force the selection in", () => {
    const r = visibleItems(items, "1.11", "k5");
    expect(r.shown.map((i) => i.label)).toEqual(["1.11.0", "1.110.0", "1.111.0", "1.112.0", "1.113.0", "1.114.0", "1.115.0", "1.116.0", "1.117.0", "1.118.0", "1.119.0"]);
    expect(r.total).toBe(11);
  });
});
