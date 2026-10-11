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

  // Every custom size, width and spacing utility of styles.css merges with its stock siblings (last wins).
  const custom: [string, string][] = [
    ["max-w-form", "max-w-field-compact"],
    ["max-w-field-compact", "max-w-form"],
    ["max-w-form", "max-w-full"],
    ["max-w-full", "max-w-form"],
    ["max-w-form", "max-w-sm"],
    ["max-w-detail-sidebar", "max-w-affix"],
    ["max-w-search-max", "max-w-full"],
    ["max-w-affix", "max-w-form"],
    ["max-w-settings-control", "max-w-form"],
    ["max-w-toolbar-search", "max-w-form"],
    ["max-w-toolbar-filter", "max-w-form"],
    ["min-w-field", "min-w-0"],
    ["min-w-0", "min-w-field"],
    ["min-w-btn", "min-w-0"],
    ["min-w-count", "min-w-0"],
    ["min-w-search", "min-w-0"],
    ["min-w-popover", "min-w-0"],
    ["min-w-panel", "min-w-0"],
    ["min-w-settings-control", "min-w-0"],
    ["min-w-toolbar-search", "min-w-0"],
    ["min-w-toolbar-filter", "min-w-0"],
    ["w-rail", "w-full"],
    ["w-log-ts", "w-full"],
    ["w-switch", "w-4"],
    ["w-wizard-steps", "w-4"],
    ["size-control", "size-4"],
    ["size-stepper-node", "size-4"],
    ["size-switch-thumb", "size-4"],
    ["size-slider-thumb", "size-slider-thumb-drag"],
    ["h-count", "h-4"],
    ["h-kbd", "h-kbd-lg"],
    ["h-menu-link", "h-4"],
    ["h-head", "h-4"],
    ["h-switch", "h-4"],
    ["min-h-panel-header", "min-h-0"],
    ["min-h-card", "min-h-0"],
    ["min-h-dropzone", "min-h-0"],
    ["min-h-overlay", "min-h-0"],
    ["min-h-slider-hit", "min-h-0"],
    ["min-h-menu-link", "min-h-0"],
    ["min-h-row-desc", "min-h-0"],
    ["min-h-panel-footer", "min-h-0"],
    ["gap-detail", "gap-4"],
    ["gap-pill", "gap-2"],
    ["grid-cols-detail", "grid-cols-2"],
    ["max-h-sticky-cap", "max-h-4"],
    ["top-sticky", "top-0"],
    ["px-pad", "px-2"],
    ["pad-chip", "px-2"],
    ["px-safe", "px-2"],
    ["max-w-popover", "max-w-full"],
    ["max-w-tooltip", "max-w-full"],
    ["max-w-toast", "max-w-full"],
    ["max-w-content", "max-w-full"],
    ["max-w-dialog-sm", "max-w-full"],
  ];
  it.each(custom)(
    "merges custom utility %s then %s to the last",
    (first, last) => {
      expect(cn(first, last)).toBe(last);
    },
  );

  it("keeps the mono type styles next to color and replaces another type style", () => {
    expect(cn("text-page-mono", "text-fg-muted")).toBe(
      "text-page-mono text-fg-muted",
    );
    expect(cn("text-small-strong-mono", "text-body")).toBe("text-body");
  });
});
