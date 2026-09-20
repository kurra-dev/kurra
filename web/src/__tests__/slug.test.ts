import { describe, expect, it } from "vitest";

import { deriveSlug } from "@/lib/slug";

describe("deriveSlug", () => {
  it("lowercases and hyphenates non-alphanumeric runs", () => {
    expect(deriveSlug("QA")).toMatch(/^qa-[0-9a-f]{8}$/);
    expect(deriveSlug("Platform Team!")).toMatch(
      /^platform-team-[0-9a-f]{8}$/,
    );
  });

  it("trims leading/trailing hyphens produced by punctuation", () => {
    expect(deriveSlug("--Staging--")).toMatch(/^staging-[0-9a-f]{8}$/);
  });

  it("falls back to a fixed word when the name has no alphanumerics", () => {
    expect(deriveSlug("★★★")).toMatch(/^tenant-[0-9a-f]{8}$/);
  });

  it("never returns the same suffix twice in a row", () => {
    expect(deriveSlug("Data Team")).not.toBe(deriveSlug("Data Team"));
  });
});
