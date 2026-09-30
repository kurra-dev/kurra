import { clsx, type ClassValue } from "clsx";
import { extendTailwindMerge } from "tailwind-merge";

// Extended so the design-system token utilities merge correctly. The default
// instance drops `text-body` next to `text-fg-muted` (it reads every `text-*`
// as one color group). Source: design-system the Tailwind token map section 9;
// the frontend stack notes decision 6.
export const twMerge = extendTailwindMerge({
  extend: {
    theme: {
      radius: ["control", "panel", "dialog", "pill", "sm", "sheet"],
      shadow: ["menu", "dialog", "sticky"],
      // Every color token prefix from the token map, section 2.
      color: [
        (v: string) =>
          /^(bg|border|fg|brand|on-|verdict|diff|danger|scrim|tooltip|skeleton|syn|match|chart|log)/.test(
            v,
          ),
      ],
    },
    classGroups: {
      "font-style": [
        {
          text: [
            "page",
            "section",
            "sub",
            "body",
            "body-strong",
            "small",
            "overline",
            "mono",
            "mono-small",
            "kbd",
            "kbd-lg",
            "crumb",
            "input",
            "input-lg",
            "body-tabular",
            "small-strong",
            "small-tabular",
            "small-strong-tabular",
            "body-medium",
            "count",
            "page-mono",
            "small-strong-mono",
            "input-mono",
            "body-strong-tabular",
          ],
        },
      ],
      ps: [{ pad: ["tag-invalid"] }],
      px: [
        {
          pad: ["chip", "count-glyph", "pill-glyph", "pill-header"],
          px: ["pad", "safe"],
        },
      ],
      "max-w": [
        {
          "max-w": [
            "form",
            "field-compact",
            "detail-sidebar",
            "search-max",
            "affix",
            "settings-control",
            "toolbar-search",
            "toolbar-filter",
            "drawer",
            "drawer-sm",
            "dialog-sm",
            "dialog-md",
            "dialog-lg",
            "content",
            "toast",
            "popover",
            "tooltip",
            "anchor",
            "master",
            "split",
          ],
        },
      ],
      "min-w": [
        {
          "min-w": [
            "field",
            "btn",
            "count",
            "search",
            "popover",
            "panel",
            "settings-control",
            "toolbar-search",
            "toolbar-filter",
          ],
        },
      ],
      w: [{ w: ["rail", "log-ts", "switch", "wizard-steps", "stepper"] }],
      size: [
        {
          size: [
            "control",
            "stepper-node",
            "switch-thumb",
            "slider-thumb",
            "slider-thumb-drag",
          ],
        },
      ],
      "grid-cols": [{ "grid-cols": ["detail"] }],
      "max-h": [{ "max-h": ["sticky-cap"] }],
      top: [{ top: ["sticky"] }],
      gap: [{ gap: ["count-glyph", "pill", "pill-header", "tag", "detail"] }],
      h: [
        {
          h: [
            "control",
            "row",
            "topbar",
            "tabbar",
            "meter",
            "head",
            "count",
            "kbd",
            "kbd-lg",
            "menu-link",
            "switch",
            "slider-track",
          ],
        },
      ],
      "min-h": [
        {
          "min-h": [
            "control",
            "row",
            "row2",
            "panel-header",
            "panel-footer",
            "card",
            "row-desc",
            "dropzone",
            "menu-link",
            "overlay",
            "slider-hit",
          ],
        },
      ],
      duration: [
        {
          duration: [
            "fast",
            "base",
            "slow",
            "flash",
            "collapse",
            "spin",
            "indeterminate",
          ],
        },
      ],
      z: [
        {
          z: [
            "base",
            "raise",
            "sticky",
            "topbar",
            "sidebar",
            "menu",
            "scrim",
            "drawer",
            "dialog",
            "dialog-menu",
            "toast",
            "tooltip",
          ],
        },
      ],
    },
    conflictingClassGroups: {
      "font-style": ["font-size", "leading", "font-weight"],
    },
  },
});

/** Merge class names: clsx for conditionals, the extended twMerge for conflicts. `className` goes last (CC-13). */
export function cn(...inputs: ClassValue[]): string {
  return twMerge(clsx(inputs));
}
