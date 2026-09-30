import { describe, expect, it } from "vitest";

import { ELLIPSIS, truncateDigest, truncateMiddle } from "./truncate";

describe("truncateMiddle (G-41)", () => {
  it("returns short values unchanged", () => {
    expect(truncateMiddle("lodash", 10)).toBe("lodash");
    expect(truncateMiddle("lodash", 6)).toBe("lodash");
  });

  it("removes the middle and never exceeds max", () => {
    const out = truncateMiddle("@babel/plugin-transform-runtime", 16);
    expect(Array.from(out)).toHaveLength(16);
    expect(out).toContain(ELLIPSIS);
    expect(out.startsWith("@babel/")).toBe(true);
    expect(out.endsWith("runtime")).toBe(true);
  });

  it("keeps a custom tail (a path's file name)", () => {
    expect(
      truncateMiddle("/var/lib/kurra/cache/blobs/index.json", 20, { tail: 10 }),
    ).toBe(`/var/lib/${ELLIPSIS}index.json`);
  });

  it("counts code points, not UTF-16 units", () => {
    const out = truncateMiddle("a\u{1F600}b\u{1F600}c\u{1F600}d", 5);
    expect(Array.from(out)).toHaveLength(5);
  });

  it("handles degenerate max", () => {
    expect(truncateMiddle("abcdef", 0)).toBe("");
    expect(truncateMiddle("abcdef", 1)).toBe(ELLIPSIS);
  });
});

describe("truncateDigest", () => {
  it("matches the G-41 example", () => {
    const d =
      "sha256:9f2c41d0a3b7c5e8f10293847566778899aabbccddeeff00112233445566e41a";
    expect(truncateDigest(d)).toBe(`sha256:9f2c41${ELLIPSIS}e41a`);
  });

  it("leaves short digests and prefix-less hashes alone or shortens them", () => {
    expect(truncateDigest("sha256:abcd")).toBe("sha256:abcd");
    expect(truncateDigest("0123456789abcdef0123")).toBe(
      `012345${ELLIPSIS}0123`,
    );
  });
});
