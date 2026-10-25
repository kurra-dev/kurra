import { describe, expect, it } from "vitest";

import { hostedQuota } from "./hosted-model";

describe("hostedQuota", () => {
  it("reports the use against the limit and whether it is reached", () => {
    expect(hostedQuota(2, 3)).toEqual({ used: 2, max: 3, full: false });
    expect(hostedQuota(3, 3)).toEqual({ used: 3, max: 3, full: true });
    expect(hostedQuota(4, 3)).toEqual({ used: 4, max: 3, full: true });
    expect(hostedQuota(0, 1)).toEqual({ used: 0, max: 1, full: false });
  });

  it("is null when the count is unknown or the limit is zero or missing", () => {
    expect(hostedQuota(undefined, 3)).toBeNull();
    expect(hostedQuota(2, undefined)).toBeNull();
    expect(hostedQuota(2, 0)).toBeNull();
    expect(hostedQuota(2, -1)).toBeNull();
  });
});
