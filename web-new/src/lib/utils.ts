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
            "small-strong-tabular",
            "body-medium",
            "count",
          ],
        },
      ],
      px: [
        {
          pad: ["chip", "count-glyph", "pill-glyph", "pill-header"],
        },
      ],
      gap: [{ gap: ["count-glyph", "pill", "pill-header"] }],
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
