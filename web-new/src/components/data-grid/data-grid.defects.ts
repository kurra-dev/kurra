/* eslint-disable lingui/no-unlocalized-strings -- gallery diagnostics, never shown to people using the console */
import type { KnownSpecDefect } from "@/gallery/types";

// Ceilings are the measured diff plus 5 percent (see the handoff notes, Known spec defects).
export const DEFECTS: Record<string, KnownSpecDefect> = {
  "matrix-grid": {
    pixels: 77860,
    allowSizeMismatch: true,
    pixelsByCase: {
      light: { 840: 76346, 1280: 77860 },
      dark: { 840: 76149, 1280: 77650 },
    },
    reason:
      "The specimen draws this grid in a 396 to 406 px cell; GRD-07 makes the real component render the table form below 720, so a grid picture is compared with a table. The grid form is compared in matrix-grid-wide.",
    specSelector: ".x-data1-grid in a .state narrower than 720",
  },
  "selection-grid": {
    pixels: 77997,
    allowSizeMismatch: true,
    pixelsByCase: {
      light: { 840: 76373, 1280: 77997 },
      dark: { 840: 75671, 1280: 77284 },
    },
    reason:
      "The specimen draws this grid in a 396 to 406 px cell; GRD-07 makes the real component render the table form below 720. The grid form is compared in selection-grid-wide.",
    specSelector: ".x-data1-grid in a .state narrower than 720",
  },
  "editing-cell": {
    pixels: 12803,
    allowSizeMismatch: true,
    pixelsByCase: {
      light: { 840: 12530, 1280: 12803 },
      dark: { 840: 12506, 1280: 12767 },
    },
    reason:
      "The specimen draws this grid in a 396 to 406 px cell; GRD-07 makes the real component render the table form below 720. The grid form is compared in editing-cell-wide.",
    specSelector: ".x-data1-grid in a .state narrower than 720",
  },
  "matrix-grid-wide": {
    pixels: 68,
    pixelsByCase: { light: { 840: 68, 1280: 68 }, dark: { 840: 65, 1280: 65 } },
    reason:
      "A disabled matrix control: the specimen edge uses --fg-disabled dashed, the real Checkbox uses --border-disabled dashed (unavailable).",
    specSelector: ".x-data1-mx[aria-disabled=true]",
  },
  "selection-grid-only-wide": {
    pixels: 5436,
    pixelsByCase: {
      light: { 840: 5436, 1280: 5436 },
      dark: { 840: 5218, 1280: 5223 },
    },
    reason:
      "Specimen against the real parts: Timestamp cells are 14px k-mono (the real mono cell is 13px text-mono, as Table); the Action header is sr-only in the specimen and visible in the grid; select and row checkboxes use --border-strong in the specimen and --border-strong-subtle in the real selection Checkbox; the header checkbox is unchecked in the specimen and indeterminate with one row selected; the status strip text is annotation in the specimen and the real statusStrip copy.",
    specSelector:
      ".x-data1-grid .x-data1-cb, .k-mono, .x-data1-gstat, .x-data1-th",
  },
  "selection-grid-wide": {
    pixels: 33132,
    allowSizeMismatch: true,
    pixelsByCase: {
      light: { 840: 25740, 1280: 33132 },
      dark: { 840: 25566, 1280: 32948 },
    },
    reason:
      "As selection-grid-only-wide plus the chooser: the specimen .x-data1-pop is a hand-drawn box (8px padding, 28px rows, hr) and the real Popover surface has 16px padding and 24px checkbox rows; the size difference counts as differing area.",
    specSelector: ".x-data1-pop",
  },
  "chooser-wide": {
    pixels: 27725,
    allowSizeMismatch: true,
    pixelsByCase: {
      light: { 840: 20310, 1280: 27695 },
      dark: { 840: 20333, 1280: 27725 },
    },
    reason:
      "The specimen .x-data1-pop is a hand-drawn box (8px padding, 28px rows, native disabled checkboxes) and the real Popover surface has 16px padding, 24px checkbox rows and a dashed unavailable Checkbox.",
    specSelector: ".x-data1-pop",
  },
  "editing-cell-wide": {
    pixels: 99521,
    allowSizeMismatch: true,
    pixelsByCase: {
      light: { 840: 64123, 1280: 99521 },
      dark: { 840: 63725, 1280: 99492 },
    },
    reason:
      "The specimen editing state has no header row (the contract requires columnheaders) and a hand-drawn .k-input; the real cell is InlineEdit with Save and Cancel and the input takes focus. The extra header row counts as differing area.",
    specSelector: ".x-data1-grid (no columnheader), .k-input",
  },
};
