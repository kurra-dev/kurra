/* eslint-disable kurra/type-style-alone -- these strings ARE the merge pairs under test */
import { describe, expect, it } from "vitest";
import { twMerge as defaultMerge } from "tailwind-merge";

import { cn } from "./utils";

// The 19 pairs verified in the Tailwind token map section 15, plus a few more.
// Each row: [input classes, expected output].
const pairs: [string, string][] = [
  ["text-body text-fg-muted", "text-body text-fg-muted"],
  ["text-body text-small", "text-small"],
  ["rounded-md rounded-control", "rounded-control"],
  ["rounded-control rounded-panel", "rounded-panel"],
  ["h-control h-8", "h-8"],
  ["h-control h-row", "h-row"],
  ["min-h-control min-h-row", "min-h-row"],
  ["duration-base duration-fast", "duration-fast"],
  ["bg-bg-surface bg-bg-subtle", "bg-bg-subtle"],
  ["z-menu z-dialog", "z-dialog"],
  ["shadow-menu shadow-dialog", "shadow-dialog"],
  ["text-fg-default text-fg-muted", "text-fg-muted"],
  ["border-border-default border-border-strong", "border-border-strong"],
  ["text-body text-verdict-block", "text-body text-verdict-block"],
  ["text-body text-syn-keyword", "text-body text-syn-keyword"],
  ["text-body text-on-brand", "text-body text-on-brand"],
  ["text-body text-danger-solid", "text-body text-danger-solid"],
  ["text-body text-log-err", "text-body text-log-err"],
  ["text-body text-brand", "text-body text-brand"],
  // Directional: a type style removes an EARLIER font-* utility, not a later one.
  ["font-semibold text-body", "text-body"],
  ["text-body font-semibold", "text-body font-semibold"],
];

describe("cn", () => {
  it("has at least 19 verified merge pairs", () => {
    expect(pairs.length).toBeGreaterThanOrEqual(19);
  });

  it.each(pairs)("merges %s -> %s", (input, expected) => {
    expect(cn(input)).toBe(expected);
  });

  it("confirms the hazard the extended config fixes (default drops text-body)", () => {
    expect(defaultMerge("text-body text-fg-muted")).toBe("text-fg-muted");
  });

  it("handles clsx inputs and lets the last className win (CC-13)", () => {
    expect(
      cn(
        "px-pad",
        undefined,
        { "bg-bg-surface": true },
        ["text-small"],
        "bg-bg-subtle",
      ),
    ).toBe("px-pad text-small bg-bg-subtle");
  });

  it("keeps the coordinator type, padding and gap utilities next to color and overrides", () => {
    expect(cn("text-small-strong", "text-fg-muted")).toBe(
      "text-small-strong text-fg-muted",
    );
    expect(cn("text-count", "text-fg-muted")).toBe("text-count text-fg-muted");
    expect(cn("pad-chip", "px-2")).toBe("px-2");
    expect(cn("gap-pill", "gap-1")).toBe("gap-1");
  });
});
