import type { LogLine } from "./log-viewer.types";

/** Default client-side masks: the kurra token prefix and bearer credentials (LOG-06, G-54). */
export const DEFAULT_LOG_REDACTION: readonly RegExp[] = [
  /\bkur_[A-Za-z0-9_-]+/g,
  /\bBearer\s+[A-Za-z0-9._~+/=-]+/gi,
];

export type Item =
  | { kind: "day"; key: string; date: string }
  | { kind: "line"; key: string; line: LogLine; index: number };

export type Range = { start: number; end: number };
export type Display = {
  text: string;
  masked: Range[];
  matches: Range[];
};

const ISO = /^(\d{4}-\d{2}-\d{2})T(\d{2}:\d{2}:\d{2})(?:\.(\d{1,9}))?/;

/** UTC date, `HH:MM:SS` and `.mmmZ` of a line time (LOG-02). */
export function splitTime(time: string): {
  date: string;
  clock: string;
  ms: string;
} {
  const m = ISO.exec(time);
  if (m) {
    const [, date = "", clock = "", frac = ""] = m;
    return { date, clock, ms: `.${frac.padEnd(3, "0").slice(0, 3)}Z` };
  }
  const parsed = new Date(time);
  if (Number.isNaN(parsed.getTime())) return { date: "", clock: time, ms: "" };
  const iso = parsed.toISOString();
  return {
    date: iso.slice(0, 10),
    clock: iso.slice(11, 19),
    ms: `${iso.slice(19, 23)}Z`,
  };
}

/** Lines in order, with a day separator before the first line and at each UTC date change. */
export function buildItems(lines: readonly LogLine[]): Item[] {
  const items: Item[] = [];
  let day = "";
  lines.forEach((line, index) => {
    const { date } = splitTime(line.time);
    if (date !== day) {
      day = date;
      if (date)
        items.push({ kind: "day", key: `day:${date}:${line.id}`, date });
    }
    items.push({ kind: "line", key: line.id, line, index });
  });
  return items;
}

const globalOf = (re: RegExp) =>
  re.global
    ? new RegExp(re.source, re.flags)
    : new RegExp(re.source, `${re.flags}g`);

/** Mask secrets, then find search matches in the masked text (a secret is never searchable). */
export function displayOf(
  message: string,
  patterns: readonly RegExp[],
  mask: string,
  query: string,
): Display {
  const found: Range[] = [];
  for (const pattern of patterns) {
    const re = globalOf(pattern);
    for (const m of message.matchAll(re)) {
      if (m[0] === "") continue;
      found.push({ start: m.index, end: m.index + m[0].length });
    }
  }
  found.sort((a, b) => a.start - b.start);
  const merged: Range[] = [];
  for (const r of found) {
    const last = merged[merged.length - 1];
    if (last && r.start <= last.end) last.end = Math.max(last.end, r.end);
    else merged.push({ ...r });
  }
  let text = "";
  let at = 0;
  const masked: Range[] = [];
  for (const r of merged) {
    text += message.slice(at, r.start);
    masked.push({ start: text.length, end: text.length + mask.length });
    text += mask;
    at = r.end;
  }
  text += message.slice(at);
  const matches: Range[] = [];
  const needle = query.trim().toLowerCase();
  if (needle) {
    const hay = text.toLowerCase();
    let from = hay.indexOf(needle);
    while (from !== -1) {
      const end = from + needle.length;
      if (!masked.some((r) => from < r.end && end > r.start))
        matches.push({ start: from, end });
      from = hay.indexOf(needle, end);
    }
  }
  return { text, masked, matches };
}
