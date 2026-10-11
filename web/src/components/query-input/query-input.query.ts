// Pure parsing for query-input: the value is one string; chips and runs are views over it.

export type QueryQualifier = {
  /** Lower-case key as typed before the colon (`ecosystem`). */
  key: string;
  /** Human name used in messages (`Ecosystem`). */
  label: string;
  /** `-key:value` is allowed. Default false. */
  negatable?: boolean;
  /** Checks the unquoted value. Default: any non-empty value. */
  isValid?: (value: string) => boolean;
};

export type InvalidReason = "unknown" | "negation" | "value";

export type QueryToken = {
  start: number;
  end: number;
  raw: string;
  kind: "text" | "qualifier" | "invalid";
  /** Lower-case key, for qualifier and invalid tokens. */
  key?: string;
  negated?: boolean;
  /** The chip's emphasized start: `-ecosystem:`. */
  lead?: string;
  reason?: InvalidReason;
  label?: string;
};

export type Run = { kind: "run"; ordinal: number; start: number; end: number };
/** A chip owns its token and the one whitespace character after it, so the run after a chip starts at the next word. */
export type Chip = {
  kind: "chip";
  ordinal: number;
  token: QueryToken;
  start: number;
  end: number;
};
export type Segment = Run | Chip;

const KEY_RE = /^([a-zA-Z][a-zA-Z0-9-]*):(.*)$/s;

type Raw = { start: number; end: number; raw: string; complete: boolean };

/** Whitespace-separated tokens; a double-quoted span is one unit, and an unclosed quote runs to the end. */
export function tokenize(value: string): Raw[] {
  const out: Raw[] = [];
  let start = -1;
  let quoted = false;
  for (let i = 0; i <= value.length; i++) {
    const ch = value[i];
    const end = i === value.length;
    if (!end && ch === '"') quoted = !quoted;
    const space = !end && !quoted && /\s/.test(ch as string);
    if (end || space) {
      if (start >= 0) {
        out.push({
          start,
          end: i,
          raw: value.slice(start, i),
          complete: !quoted,
        });
        start = -1;
      }
    } else if (start < 0) start = i;
  }
  return out;
}

const unquote = (v: string) =>
  v.length >= 2 && v.startsWith('"') && v.endsWith('"') ? v.slice(1, -1) : v;

function classify(t: Raw, qualifiers: readonly QueryQualifier[]): QueryToken {
  const text: QueryToken = { ...t, kind: "text" };
  if (!t.complete) return text;
  const negated = t.raw.length > 1 && t.raw.startsWith("-");
  const m = KEY_RE.exec(negated ? t.raw.slice(1) : t.raw);
  if (!m) return text;
  const key = (m[1] as string).toLowerCase();
  const rest = m[2] as string;
  const value = unquote(rest);
  if (value === "") return text;
  const lead = t.raw.slice(0, t.raw.indexOf(":") + 1);
  const base = { ...t, key, negated, lead };
  const def = qualifiers.find((q) => q.key.toLowerCase() === key);
  if (!def) {
    // `https://x` and the like are plain words, not a mistyped filter.
    return rest.startsWith("/")
      ? text
      : { ...base, kind: "invalid", reason: "unknown" };
  }
  const withLabel = { ...base, label: def.label };
  if (negated && !def.negatable) {
    return { ...withLabel, kind: "invalid", reason: "negation" };
  }
  if (def.isValid && !def.isValid(value)) {
    return { ...withLabel, kind: "invalid", reason: "value" };
  }
  return { ...withLabel, kind: "qualifier" };
}

export function parseTokens(
  value: string,
  qualifiers: readonly QueryQualifier[],
): QueryToken[] {
  return tokenize(value).map((t) => classify(t, qualifiers));
}

/**
 * Alternating runs and chips, n chips and n + 1 runs that tile the string. A chip is a complete qualifier (or a
 * recognizable but wrong one) that is not the token under `editing`; everything between chips is a run.
 */
export function segment(
  value: string,
  tokens: readonly QueryToken[],
  editing: QueryToken | null,
): Segment[] {
  const out: Segment[] = [];
  let at = 0;
  let ordinal = 0;
  for (const token of tokens) {
    if (token.kind === "text" || token === editing) continue;
    const end = token.end + (/\s/.test(value[token.end] ?? "") ? 1 : 0);
    out.push({ kind: "run", ordinal, start: at, end: token.start });
    out.push({ kind: "chip", ordinal, token, start: token.start, end });
    at = end;
    ordinal += 1;
  }
  out.push({ kind: "run", ordinal, start: at, end: value.length });
  return out;
}

export const runs = (segments: readonly Segment[]) =>
  segments.filter((s): s is Run => s.kind === "run");
export const chips = (segments: readonly Segment[]) =>
  segments.filter((s): s is Chip => s.kind === "chip");

/** The run holding `offset` (runs never touch, so exactly one does). */
export function runAt(all: readonly Run[], offset: number): Run {
  return (
    all.find((r) => r.start <= offset && offset <= r.end) ??
    (all[all.length - 1] as Run)
  );
}

/** The token containing `offset`, ends included: the word being typed. */
export const tokenAt = (tokens: readonly QueryToken[], offset: number) =>
  tokens.find((t) => t.start <= offset && offset <= t.end) ?? null;

/** Removes a chip's range and the gap after it; the last chip takes the gap before it instead, so no double space is left. */
export function removeToken(
  value: string,
  token: { start: number; end: number },
): { value: string; caret: number } {
  let { start, end } = token;
  end += /^\s*/.exec(value.slice(end))?.[0].length ?? 0;
  if (end >= value.length) {
    start -= /\s*$/.exec(value.slice(0, start))?.[0].length ?? 0;
  }
  return { value: value.slice(0, start) + value.slice(end), caret: start };
}
