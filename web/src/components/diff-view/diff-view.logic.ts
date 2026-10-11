import type { DiffLine } from "./diff-view.types";

export const REVEAL = 20;

export type Row =
  | { type: "hunk"; key: string; text: string }
  | { type: "line"; key: string; line: DiffLine; hunkStart: boolean }
  | { type: "fold"; key: string; gap: string; hidden: number; step: number };

/** Squares of the diffstat: exact counts up to five lines, else proportional with a floor of one. */
export function squares(added: number, removed: number): ("a" | "r" | "n")[] {
  const total = added + removed;
  let a = added;
  let r = removed;
  if (total > 5) {
    a = added > 0 ? Math.max(1, Math.floor((5 * added) / total)) : 0;
    r = removed > 0 ? Math.max(1, Math.floor((5 * removed) / total)) : 0;
  }
  return Array.from({ length: 5 }, (_, i) =>
    i < a ? "a" : i < a + r ? "r" : "n",
  );
}

export function countChanges(lines: readonly DiffLine[]) {
  let added = 0;
  let removed = 0;
  for (const l of lines) {
    if (l.kind === "add") added += 1;
    else if (l.kind === "remove") removed += 1;
  }
  return { added, removed };
}

function range(lines: readonly DiffLine[]): string {
  const olds = lines.map((l) => l.oldNumber).filter((n) => n !== null);
  const news = lines.map((l) => l.newNumber).filter((n) => n !== null);
  const part = (nums: number[]) =>
    `${nums.length ? Math.min(...nums) : 0},${nums.length}`;
  return `@@ -${part(olds)} +${part(news)} @@`;
}

/**
 * Hunks with `context` lines around each change; longer unchanged runs collapse into a fold that
 * reveals `REVEAL` lines per click. `revealed` counts lines already shown per gap (keyed by the
 * first line id of the gap). A run that would hide one line is shown instead.
 */
export function buildRows(
  lines: readonly DiffLine[],
  context: number,
  revealed: Readonly<Record<string, number>>,
): Row[] {
  const n = lines.length;
  const visible = new Array<boolean>(n).fill(false);
  lines.forEach((l, i) => {
    if (l.kind === "context") return;
    for (
      let k = Math.max(0, i - context);
      k <= Math.min(n - 1, i + context);
      k++
    )
      visible[k] = true;
  });

  const folds = new Map<
    number,
    { gap: string; hidden: number; step: number }
  >();
  let i = 0;
  while (i < n) {
    if (visible[i]) {
      i += 1;
      continue;
    }
    let j = i;
    while (j < n && !visible[j]) j += 1;
    const gapId = lines[i]?.id ?? "";
    const length = j - i;
    const shown = Math.min(length, revealed[gapId] ?? 0);
    let hidden = length - shown;
    if (hidden === 1) hidden = 0;
    const leading = i === 0;
    const revealCount = length - hidden;
    if (leading) for (let k = j - revealCount; k < j; k++) visible[k] = true;
    else for (let k = i; k < i + revealCount; k++) visible[k] = true;
    if (hidden > 0) {
      const at = leading ? i : i + revealCount;
      folds.set(at, { gap: gapId, hidden, step: Math.min(REVEAL, hidden) });
    }
    i = j;
  }

  const rows: Row[] = [];
  let hunk: DiffLine[] = [];
  let headerAt = -1;
  let lastSection: string | undefined;
  const flush = () => {
    if (headerAt < 0) return;
    const first = hunk[0];
    const sec = hunk.find((l) => l.section !== undefined)?.section;
    const text = first?.header ?? `${range(hunk)}${sec ? ` ${sec}` : ""}`;
    const row = rows[headerAt];
    if (row?.type === "hunk") row.text = text;
    hunk = [];
  };
  let previousChanged = false;
  let pending: DiffLine[] = [];
  let afterFold = false;
  for (let k = 0; k < n; k++) {
    const fold = folds.get(k);
    if (fold) {
      rows.push({ type: "fold", key: `fold-${fold.gap}`, ...fold });
      previousChanged = false;
      pending = lines.slice(k, k + fold.hidden);
      afterFold = true;
    }
    const line = lines[k];
    if (!line || !visible[k]) continue;
    let ahead: DiffLine | undefined = line;
    for (let m = k; m < n && visible[m] && ahead?.section === undefined; m++)
      ahead = lines[m + 1] && visible[m + 1] ? lines[m + 1] : undefined;
    const section = line.section ?? ahead?.section;
    const newHunk =
      headerAt < 0 ||
      (afterFold &&
        (line.header !== undefined ||
          (section !== undefined && section !== lastSection)));
    if (newHunk) {
      flush();
      headerAt = rows.length;
      rows.push({ type: "hunk", key: `hunk-${line.id}`, text: "" });
    } else if (pending.length) hunk.push(...pending);
    pending = [];
    afterFold = false;
    if (section !== undefined) lastSection = section;
    const changed = line.kind !== "context";
    rows.push({
      type: "line",
      key: line.id,
      line,
      hunkStart: changed && !previousChanged,
    });
    hunk.push(line);
    previousChanged = changed;
  }
  flush();
  return rows;
}
