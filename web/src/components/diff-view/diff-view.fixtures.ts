import type { DiffChange, DiffLine } from "./diff-view.types";

const ctx = (n: number, text: string, section?: string): DiffLine => ({
  id: `c${n}`,
  kind: "context",
  oldNumber: n,
  newNumber: n,
  text,
  ...(section ? { section } : {}),
});
const del = (
  n: number,
  text: string,
  words: [number, number],
  extra: Partial<DiffLine> = {},
): DiffLine => ({
  id: `d${n}`,
  kind: "remove",
  oldNumber: n,
  newNumber: null,
  text,
  words: [{ start: words[0], end: words[1] }],
  ...extra,
});
const add = (
  n: number,
  text: string,
  words: [number, number],
  extra: Partial<DiffLine> = {},
): DiffLine => ({
  id: `a${n}`,
  kind: "add",
  oldNumber: null,
  newNumber: n,
  text,
  words: [{ start: words[0], end: words[1] }],
  ...extra,
});

/** The specimen's package.json diff: 24 unchanged lines hide between the second and third change. */
export const packageLines: readonly DiffLine[] = [
  {
    ...ctx(1, '  "name": "lodash-es",', "lodash-es"),
    header: "@@ -1,8 +1,8 @@ lodash-es",
  },
  del(2, '  "version": "4.17.21",', [19, 21]),
  add(2, '  "version": "4.17.22",', [19, 21]),
  ctx(3, '  "license": "MIT",'),
  del(4, '  "tslib": "2.6.2"', [12, 17]),
  add(4, '  "tslib": "2.6.3"', [12, 17]),
  ...Array.from({ length: 24 }, (_, i) =>
    ctx(5 + i, `  "field${5 + i}": ${i},`),
  ),
  del(29, '  "sideEffects": true', [17, 21]),
  add(29, '  "sideEffects": false', [17, 22]),
];

/** The specimen's unified box: the same file, cut after the second change. */
export const packageLinesUnified: readonly DiffLine[] = [
  ...packageLines.slice(0, 6),
  ...packageLines.slice(6, 30),
];

/** A long unchanged run between two changes. */
export const longRunLines: readonly DiffLine[] = [
  del(1, "first: old", [7, 10]),
  add(1, "first: new", [7, 10]),
  ...Array.from({ length: 200 }, (_, i) => ctx(2 + i, `line ${2 + i}`)),
  del(202, "last: old", [6, 9]),
  add(202, "last: new", [6, 9]),
];

/** Twenty-one lines, 12 added and 4 removed (DIF-10). */
export const statLines = (total: number): readonly DiffLine[] => {
  const out: DiffLine[] = [];
  for (let i = 0; i < 4; i++)
    out.push({
      id: `r${i}`,
      kind: "remove",
      oldNumber: i + 1,
      newNumber: null,
      text: `removed ${i}`,
    });
  for (let i = 0; i < 12; i++)
    out.push({
      id: `n${i}`,
      kind: "add",
      oldNumber: null,
      newNumber: i + 1,
      text: `added ${i}`,
    });
  while (out.length < total)
    out.push({
      id: `x${out.length}`,
      kind: "context",
      oldNumber: 100 + out.length,
      newNumber: 100 + out.length,
      text: `same ${out.length}`,
    });
  return out.slice(0, total);
};

export const identicalLines: readonly DiffLine[] = [
  ctx(1, "same"),
  ctx(2, "same too"),
];

export const longLine: readonly DiffLine[] = [
  ctx(1, "short"),
  del(2, `"integrity": "sha512-${"A1b2C3d4".repeat(40)}"`, [15, 30]),
  add(2, `"integrity": "sha512-${"Z9y8X7w6".repeat(40)}"`, [15, 30]),
];

/** Three separate change groups (keyboard hunk navigation). */
export const hunkLines: readonly DiffLine[] = [
  del(1, "alpha: 1", [7, 8], { section: "alpha" }),
  add(1, "alpha: 2", [7, 8], { section: "alpha" }),
  ...Array.from({ length: 12 }, (_, i) => ctx(2 + i, `filler ${i}`)),
  del(14, "beta: 1", [6, 7], { section: "beta" }),
  add(14, "beta: 2", [6, 7], { section: "beta" }),
  ...Array.from({ length: 12 }, (_, i) => ctx(15 + i, `filler ${i}`)),
  del(27, "gamma: 1", [7, 8], { section: "gamma" }),
  add(27, "gamma: 2", [7, 8], { section: "gamma" }),
];

export const settingsLines: readonly DiffLine[] = [
  ctx(1, '  "retention": {', "retention"),
  del(2, '    "days": 30,', [12, 14]),
  add(2, '    "days": 90,', [12, 14]),
  ctx(3, '    "unit": "day"'),
];

export const changes: readonly DiffChange[] = [
  { id: "1", name: "tslib", from: "2.6.2", to: "2.6.3", added: 1, removed: 1 },
  {
    id: "2",
    name: "lodash",
    from: "4.17.20",
    to: "4.17.21",
    added: 1,
    removed: 1,
  },
  { id: "3", name: "ms", from: null, to: "2.1.3", added: 5, removed: 0 },
];
