import { describe, expect, it } from "vitest";

import { looksLikeCidr } from "./cidr";

describe("looksLikeCidr", () => {
  it("recognises a CIDR range", () => {
    for (const ok of [
      "10.0.0.0/8",
      "192.168.1.0/24",
      "2001:db8::/32",
      " 10.0.0.1/32 ",
    ])
      expect(looksLikeCidr(ok), ok).toBe(true);
    for (const bad of [
      "",
      "10.0.0.0",
      "10.0.0.0/33",
      "300.0.0.0/8",
      "10.0.0/8",
      "x/8",
      "::1/129",
    ])
      expect(looksLikeCidr(bad), bad).toBe(false);
  });
});
