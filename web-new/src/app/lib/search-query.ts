// search-query.ts parses the package browser's GitHub-style search box -
// bare words plus "key:value"/"-key:value" qualifiers - into
// PackageSearchParams, the plain snake_case query params
// internal/api/artifacts.go's packageQueryFilter reads. The syntax lives
// entirely here, client-side: contributing/api.md §9 rules out a raw
// opaque query-string param on the wire, so the backend only ever sees
// discrete fields.
//
// Grammar:
//   - A bare word (no ":") is free text - every bare word in the query is
//     joined back into one phrase and matched as a `name` substring, the
//     same behavior the plain search box always had. The exception is a
//     standalone "AND"/"OR" (case-insensitive): juxtaposition already
//     means AND, and there's no OR across different qualifiers, so both
//     are dropped as no-op connectives rather than polluting the name
//     substring - "ecosystem:terraform AND size:<6mb" is the same as
//     "ecosystem:terraform size:<6mb", not an accidental name:AND filter.
//     Quote one to search for it literally instead: "AND" (quotes
//     included) is a real name-substring word, not a connective -
//     segmentQueryForDisplay gives an unquoted and/or its own chip style
//     precisely so it's visually obvious which reading a bare "and"/"or"
//     in the box is getting.
//   - "key:value" sets a qualifier. Quote a value with spaces:
//     path:"com/example widget".
//   - Repeating a qualifier ORs it: "ecosystem:npm ecosystem:pypi" matches
//     either - encoded on the wire as one comma-joined "npm,pypi".
//   - A leading "-" on a qualifier excludes it: "-ecosystem:docker".
//     Only supported for the text-ish qualifiers (ecosystem/name/version/
//     platform/path/upstream) - negating a size/date range or an exact
//     digest isn't supported.
//   - size:/downloads: take a bare number (exact), ">n"/"<n" (>=/<=, not
//     strictly greater/less - good enough for a search box), or "a..b"
//     (range). size: accepts a unit suffix (b/kb/mb/gb, default b).
//   - cached:/accessed: take an absolute date/timestamp with the same
//     bare/comparator/range forms as size:/downloads:. cached-after:/
//     cached-before:/accessed-after:/accessed-before: set one side
//     directly, unquoted comparator prefix not needed.
//   - stale:<duration> ("90d", "2w", "6mo", "1y") is sugar for
//     accessed-before:<now minus duration> - "not accessed in at least
//     that long".
import { PACKAGE_SEARCH_ECOSYSTEMS } from "./types-packages";
import type { PackageSearchParams } from "./types-packages";

type CSVField = keyof Pick<
  PackageSearchParams,
  | "ecosystem"
  | "not_ecosystem"
  | "name"
  | "not_name"
  | "version"
  | "not_version"
  | "platform"
  | "not_platform"
  | "path"
  | "not_path"
  | "upstream"
  | "not_upstream"
>;

// CSV_FIELD_KEYS maps a qualifier key (and its aliases) to the
// include/exclude PackageSearchParams fields it ORs/excludes into.
const CSV_FIELD_KEYS: Record<string, { include: CSVField; exclude: CSVField }> =
  {
    ecosystem: { include: "ecosystem", exclude: "not_ecosystem" },
    type: { include: "ecosystem", exclude: "not_ecosystem" }, // GitHub-style alias
    name: { include: "name", exclude: "not_name" },
    version: { include: "version", exclude: "not_version" },
    platform: { include: "platform", exclude: "not_platform" },
    path: { include: "path", exclude: "not_path" },
    upstream: { include: "upstream", exclude: "not_upstream" },
  };

type ExactField = "sha256" | "sha1" | "sha";

// EXACT_FIELD_KEYS are single-value qualifiers with no OR/negation on the
// backend (internal/catalog/postgres.applyListFilter matches them
// directly, not through applyTextFilter) - the last one given wins.
const EXACT_FIELD_KEYS: Record<string, ExactField> = {
  sha256: "sha256",
  sha1: "sha1",
  sha: "sha",
};

type DateField =
  "cached_after" | "cached_before" | "accessed_after" | "accessed_before";

// EXPLICIT_DATE_KEYS backs cached-after:/cached-before:/accessed-after:/
// accessed-before: - set one side of the range directly, without cached:/
// accessed:'s comparator syntax.
const EXPLICIT_DATE_KEYS: Record<string, DateField> = {
  "cached-after": "cached_after",
  "cached-before": "cached_before",
  "accessed-after": "accessed_after",
  "accessed-before": "accessed_before",
};

// CONNECTIVE_WORDS are standalone bare words dropped as no-ops rather than
// folded into the name substring - see the grammar note above.
const CONNECTIVE_WORDS = new Set(["and", "or"]);

// isConnectiveWord reports whether an *unquoted* bare word is "and"/"or" -
// shared by parsePackageQuery (which drops it) and segmentQueryForDisplay
// (which chips it distinctly, see QuerySegmentType's "connective"). A
// quoted "and"/"or" is never a connective - quoting is how you search for
// a package actually named that.
function isConnectiveWord(value: string, quoted: boolean): boolean {
  return !quoted && CONNECTIVE_WORDS.has(value.toLowerCase());
}

const DAY_MS = 24 * 60 * 60 * 1000;
const DURATION_UNIT_MS: Record<string, number> = {
  d: DAY_MS,
  w: 7 * DAY_MS,
  mo: 30 * DAY_MS,
  y: 365 * DAY_MS,
};

// splitTokens splits on whitespace, treating a double-quoted span (however
// it appears in the token, e.g. after "path:") as one unit.
function splitTokens(query: string): string[] {
  const tokens: string[] = [];
  let current = "";
  let inQuotes = false;
  for (const ch of query) {
    if (ch === '"') {
      inQuotes = !inQuotes;
      current += ch;
      continue;
    }
    if (!inQuotes && /\s/.test(ch)) {
      if (current) tokens.push(current);
      current = "";
      continue;
    }
    current += ch;
  }
  if (current) tokens.push(current);
  return tokens;
}

interface ParsedToken {
  negate: boolean;
  key: string | null;
  value: string;
  // quoted is true when value arrived wrapped in "..." - set for both a
  // qualifier's value (path:"a b") and a bare word ("AND"). A quoted bare
  // word is always literal text: it's what lets a search for a package
  // actually named "and" or "or" opt out of CONNECTIVE_WORDS treatment.
  quoted: boolean;
}

// unquote strips a wrapping pair of double quotes, if present.
function unquote(value: string): { value: string; quoted: boolean } {
  if (value.startsWith('"') && value.endsWith('"') && value.length >= 2) {
    return { value: value.slice(1, -1), quoted: true };
  }
  return { value, quoted: false };
}

// KEY_RE matches a recognized-looking "key:" prefix - letters/digits/
// hyphens only (sha256/sha1 need the digits), so a bare word containing
// ":" for some other reason (a URL, say) isn't mistaken for a qualifier.
const KEY_RE = /^([a-zA-Z][a-zA-Z0-9-]*):(.*)$/s;

function parseToken(raw: string): ParsedToken {
  // Only actually a negation if what follows the "-" parses as a
  // recognized "key:value" shape - a bare "-foo" (no colon), or a "-"
  // stripped off something that turns out not to look like key:value
  // after all, is treated as literal text below, dash included, rather
  // than silently losing its "-".
  const negated = raw.startsWith("-") && raw.length > 1;
  const match = KEY_RE.exec(negated ? raw.slice(1) : raw);
  if (!match) {
    const { value, quoted } = unquote(raw);
    return { negate: false, key: null, value, quoted };
  }

  // Both groups in KEY_RE are mandatory (no "?"), so a successful match
  // guarantees both are set - noUncheckedIndexedAccess just can't see
  // that through a capture array.
  const key = match[1]!.toLowerCase();
  const { value, quoted } = unquote(match[2]!);

  return { negate: negated, key, value, quoted };
}

// isRecognizedQualifierKey reports whether key is one parsePackageQuery
// actually turns into a filter - the same set of lookups that function
// runs, kept in sync with it (both live in this file). Used to decide
// whether a token becomes a search-box "chip" (see search-chip.tsx and
// segmentQueryForDisplay below), so this must exactly match parsing, not
// just "looks like key:value" - an unrecognized or negated-but-negation-
// unsupported qualifier falls back to plain text in both places.
function isRecognizedQualifierKey(key: string): boolean {
  return Boolean(
    CSV_FIELD_KEYS[key] ||
    EXACT_FIELD_KEYS[key] ||
    EXPLICIT_DATE_KEYS[key] ||
    key === "size" ||
    key === "downloads" ||
    key === "cached" ||
    key === "accessed" ||
    key === "stale",
  );
}

// splitWithGaps is splitTokens' sibling for display: it returns *every*
// character of query, alternating qualifier/bare-word tokens with the
// literal whitespace between them, so concatenating every segment's text
// reconstructs the original string exactly (multiple spaces, tabs, and
// all) - needed so an overlay rendering these segments lines up character-
// for-character with the plain <input> underneath it.
function splitWithGaps(query: string): { text: string; isGap: boolean }[] {
  const parts: { text: string; isGap: boolean }[] = [];
  let buf = "";
  let bufIsGap = false;
  let started = false;
  let inQuotes = false;

  for (const ch of query) {
    const isSpace = !inQuotes && /\s/.test(ch);
    if (ch === '"') inQuotes = !inQuotes;
    if (!started) {
      started = true;
      bufIsGap = isSpace;
    } else if (isSpace !== bufIsGap) {
      parts.push({ text: buf, isGap: bufIsGap });
      buf = "";
      bufIsGap = isSpace;
    }
    buf += ch;
  }
  if (buf) parts.push({ text: buf, isGap: bufIsGap });
  return parts;
}

export type QuerySegmentType =
  "text" | "qualifier" | "excluded-qualifier" | "connective";

export interface QuerySegment {
  /** The exact original substring - segments concatenate back to the input query. */
  text: string;
  type: QuerySegmentType;
}

/**
 * Splits a search-box query into display segments for chip highlighting -
 * a recognized "key:value" becomes "qualifier" (or "excluded-qualifier"
 * for "-key:value", where negation is actually supported), an unquoted
 * standalone "and"/"or" becomes "connective" (parsePackageQuery drops it
 * rather than searching for it - the chip is what tells the user that's
 * happening), everything else (bare text, quoted "and"/"or" included, and
 * whitespace) stays "text". Whether a given token gets a non-"text" type
 * here matches parsePackageQuery's real parsing exactly, so a chip never
 * appears over something that isn't actually being treated that way.
 */
export function segmentQueryForDisplay(query: string): QuerySegment[] {
  return splitWithGaps(query).map(({ text, isGap }): QuerySegment => {
    if (isGap) return { text, type: "text" };

    const { negate, key, value, quoted } = parseToken(text);
    if (key === null) {
      return {
        text,
        type: isConnectiveWord(value, quoted) ? "connective" : "text",
      };
    }
    if (!isRecognizedQualifierKey(key)) return { text, type: "text" };

    // Only the CSV fields (ecosystem/name/version/platform/path/upstream)
    // support "-key:value" negation - everywhere else it falls back to
    // literal text, same as parsePackageQuery.
    if (negate && !CSV_FIELD_KEYS[key]) return { text, type: "text" };

    return { text, type: negate ? "excluded-qualifier" : "qualifier" };
  });
}

// splitComparator reads a leading ">="/"<="/">"/"<" or an "a..b" range off
// a qualifier's value, returning the raw (still-unit-parsed) bound(s).
function splitComparator(raw: string): { min?: string; max?: string } {
  if (raw.includes("..")) {
    const [a, b] = raw.split("..", 2);
    return { min: a || undefined, max: b || undefined };
  }
  if (raw.startsWith(">=")) return { min: raw.slice(2) };
  if (raw.startsWith(">")) return { min: raw.slice(1) };
  if (raw.startsWith("<=")) return { max: raw.slice(2) };
  if (raw.startsWith("<")) return { max: raw.slice(1) };
  return { min: raw, max: raw };
}

// parseSizeBytes reads a byte count with an optional b/kb/mb/gb suffix
// (binary units, case-insensitive; bare number is raw bytes).
function parseSizeBytes(raw: string): number | undefined {
  const match = /^([\d.]+)\s*(kb|mb|gb|b)?$/i.exec(raw.trim());
  if (!match) return undefined;
  // Group 1 is mandatory; group 2 is genuinely optional (that's the point
  // of the "?? "b"" default below) - noUncheckedIndexedAccess can't
  // distinguish the two through a capture array.
  const n = Number.parseFloat(match[1]!);
  if (Number.isNaN(n)) return undefined;
  const multiplier: Record<string, number> = {
    b: 1,
    kb: 1024,
    mb: 1024 ** 2,
    gb: 1024 ** 3,
  };
  // The regex's unit group only ever matches one of multiplier's own keys.
  return Math.round(n * multiplier[(match[2] ?? "b").toLowerCase()]!);
}

// parseDurationMs reads a relative duration like "90d"/"2w"/"6mo"/"1y" -
// stale:'s own value shape, not an absolute date.
function parseDurationMs(raw: string): number | undefined {
  const match = /^(\d+)(d|w|mo|y)$/i.exec(raw.trim());
  if (!match) return undefined;
  // Both groups are mandatory in this pattern - see KEY_RE's identical note.
  return (
    Number.parseInt(match[1]!, 10) * DURATION_UNIT_MS[match[2]!.toLowerCase()]!
  );
}

// parseDateISO reads an absolute date/timestamp (a bare "YYYY-MM-DD" or
// anything else JS's Date can parse) into an RFC3339 string the backend's
// queryOptionalTime accepts.
function parseDateISO(raw: string): string | undefined {
  const trimmed = raw.trim();
  if (!trimmed) return undefined;
  const parsed = new Date(trimmed);
  if (Number.isNaN(parsed.getTime())) return undefined;
  return parsed.toISOString();
}

// mergeCSV appends value onto draft[field]'s existing comma-joined list -
// this is how a repeated qualifier ("ecosystem:npm ecosystem:pypi") ORs
// on the wire, per PackageSearchParams' doc.
function mergeCSV(
  draft: PackageSearchParams,
  field: CSVField,
  value: string,
): void {
  if (!value) return;
  const existing = draft[field];
  draft[field] = existing ? `${existing},${value}` : value;
}

/** Parses a package-browser search box query into PackageSearchParams. */
export function parsePackageQuery(query: string): PackageSearchParams {
  const draft: PackageSearchParams = {};
  const nameWords: string[] = [];

  for (const raw of splitTokens(query)) {
    const { negate, key, value, quoted } = parseToken(raw);
    if (!value) continue;

    if (key === null) {
      if (isConnectiveWord(value, quoted)) continue;
      nameWords.push(value);
      continue;
    }

    const csv = CSV_FIELD_KEYS[key];
    if (csv) {
      mergeCSV(draft, negate ? csv.exclude : csv.include, value);
      continue;
    }

    const exact = EXACT_FIELD_KEYS[key];
    if (exact && !negate) {
      draft[exact] = value;
      continue;
    }

    if ((key === "size" || key === "downloads") && !negate) {
      const { min, max } = splitComparator(value);
      const parse =
        key === "size" ? parseSizeBytes : (v: string) => Number.parseInt(v, 10);
      const minField = key === "size" ? "min_size_bytes" : "min_download_count";
      const maxField = key === "size" ? "max_size_bytes" : "max_download_count";
      if (min !== undefined) {
        const parsed = parse(min);
        if (parsed !== undefined && !Number.isNaN(parsed))
          draft[minField] = parsed;
      }
      if (max !== undefined) {
        const parsed = parse(max);
        if (parsed !== undefined && !Number.isNaN(parsed))
          draft[maxField] = parsed;
      }
      continue;
    }

    if ((key === "cached" || key === "accessed") && !negate) {
      const { min, max } = splitComparator(value);
      const afterField = key === "cached" ? "cached_after" : "accessed_after";
      const beforeField =
        key === "cached" ? "cached_before" : "accessed_before";
      if (min !== undefined) {
        const parsed = parseDateISO(min);
        if (parsed) draft[afterField] = parsed;
      }
      if (max !== undefined) {
        const parsed = parseDateISO(max);
        if (parsed) draft[beforeField] = parsed;
      }
      continue;
    }

    const dateField = EXPLICIT_DATE_KEYS[key];
    if (dateField && !negate) {
      const parsed = parseDateISO(value.replace(/^(>=|<=|>|<)/, ""));
      if (parsed) draft[dateField] = parsed;
      continue;
    }

    if (key === "stale" && !negate) {
      // "not accessed in at least this long" - a bare/">" duration sets
      // the upper bound (older than); "<" sets the lower bound (accessed
      // more recently than, i.e. explicitly NOT stale by that threshold).
      const cmp = value.startsWith("<") ? "after" : "before";
      const durationRaw = value.replace(/^(>=|<=|>|<)/, "");
      const durationMs = parseDurationMs(durationRaw);
      if (durationMs !== undefined) {
        const bound = new Date(Date.now() - durationMs).toISOString();
        draft[cmp === "before" ? "accessed_before" : "accessed_after"] = bound;
      }
      continue;
    }

    // An unrecognized "key:value" is treated as literal free text rather
    // than silently dropped - the user sees it not match anything instead
    // of a qualifier vanishing with no feedback.
    nameWords.push(raw);
  }

  if (nameWords.length > 0) {
    // Multiple bare words combine into one substring (matching the plain
    // text box's long-standing behavior), not an AND of separate
    // substrings - catalog.ListFilter.Name has no such "every word must
    // appear" mode today.
    mergeCSV(draft, "name", nameWords.join(" "));
  }

  return draft;
}

// ---- Recognized qualifiers ---------------------------------------------
//
// The search box's own view of the grammar above (a `QueryQualifier[]` for the query-input component): which
// keys are filters, which allow "-key:", and which values are worth marking wrong. It mirrors parsePackageQuery
// exactly, so a chip never appears over something the request does not treat as a filter.

interface PackageQualifier {
  key: string;
  label: string;
  negatable?: boolean;
  isValid?: (value: string) => boolean;
}

const boundsParse =
  (parse: (raw: string) => unknown) =>
  (value: string): boolean => {
    const { min, max } = splitComparator(value);
    return [min, max].every(
      (b) =>
        b === undefined || (parse(b) !== undefined && !Number.isNaN(parse(b))),
    );
  };
const validSize = boundsParse(parseSizeBytes);
const validCount = boundsParse((v) =>
  /^\d+$/.test(v) ? Number(v) : undefined,
);
const validDate = boundsParse(parseDateISO);
const validEcosystems = (value: string) =>
  value
    .split(",")
    .filter(Boolean)
    .every((v) =>
      (PACKAGE_SEARCH_ECOSYSTEMS as readonly string[]).includes(
        v.toLowerCase(),
      ),
    );

export const PACKAGE_QUALIFIERS: readonly PackageQualifier[] = [
  {
    key: "ecosystem",
    label: "Ecosystem",
    negatable: true,
    isValid: validEcosystems,
  },
  {
    key: "type",
    label: "Ecosystem",
    negatable: true,
    isValid: validEcosystems,
  },
  { key: "name", label: "Name", negatable: true },
  { key: "version", label: "Version", negatable: true },
  { key: "platform", label: "Platform", negatable: true },
  { key: "path", label: "Path", negatable: true },
  { key: "upstream", label: "Upstream", negatable: true },
  { key: "sha256", label: "SHA-256" },
  { key: "sha1", label: "SHA-1" },
  { key: "sha", label: "SHA" },
  { key: "size", label: "Size", isValid: validSize },
  { key: "downloads", label: "Downloads", isValid: validCount },
  { key: "cached", label: "Cached", isValid: validDate },
  { key: "accessed", label: "Accessed", isValid: validDate },
  { key: "cached-after", label: "Cached after", isValid: validDate },
  { key: "cached-before", label: "Cached before", isValid: validDate },
  { key: "accessed-after", label: "Accessed after", isValid: validDate },
  { key: "accessed-before", label: "Accessed before", isValid: validDate },
  {
    key: "stale",
    label: "Stale",
    isValid: (v) =>
      parseDurationMs(v.replace(/^(>=|<=|>|<)/, "")) !== undefined,
  },
];

// ---- Qualifier suggestions ---------------------------------------------
//
// suggestQualifiers/applyQualifierKey/applyQualifierValue back the search
// box's own assistive dropdown (global-search.tsx) - the same idea as
// GitHub's search bar suggesting "repo:"/"org:" as you type, for kurra's
// own qualifier grammar above. They operate on just the token currently
// being typed (the substring after the last unquoted space), not the
// whole query - good enough for a suggestion UI; unlike parsePackageQuery
// this doesn't need to get quoted spans mid-edit exactly right.

export interface QualifierHelp {
  key: string;
  example: string;
  description: string;
}

// QUALIFIER_HELP is a curated subset of the full grammar above - the
// qualifiers worth surfacing as a hint. sha1:/sha:, and the "type:" alias
// for ecosystem, still work when typed; they're just not suggested, to
// keep the list short.
export const QUALIFIER_HELP: QualifierHelp[] = [
  {
    key: "ecosystem",
    example: "ecosystem:npm",
    description: "Package ecosystem",
  },
  { key: "name", example: "name:react", description: "Package name" },
  { key: "version", example: "version:18.2.0", description: "Exact version" },
  {
    key: "platform",
    example: "platform:linux-amd64",
    description: "Build/target platform",
  },
  {
    key: "path",
    example: "path:com/example",
    description: "Path or namespace prefix",
  },
  {
    key: "upstream",
    example: "upstream:npmjs",
    description: "Configured upstream",
  },
  { key: "size", example: "size:>10mb", description: "Artifact size" },
  {
    key: "downloads",
    example: "downloads:>100",
    description: "Download count",
  },
  {
    key: "cached",
    example: "cached:>2026-01-01",
    description: "When first cached",
  },
  {
    key: "accessed",
    example: "accessed:<2026-01-01",
    description: "Last accessed",
  },
  {
    key: "stale",
    example: "stale:90d",
    description: "Not accessed in at least this long",
  },
  { key: "sha256", example: "sha256:…", description: "Exact SHA-256 digest" },
];

export type QualifierSuggestion =
  | { kind: "none" }
  | { kind: "keys"; matches: QualifierHelp[] }
  | { kind: "values"; key: string; matches: readonly string[] };

// activeTokenStart finds where the token currently being typed begins -
// the character after the last unquoted space, or 0 if there isn't one.
// Shared by suggestQualifiers and the apply* functions below so a
// suggestion is always applied to the same span it was computed from.
function activeTokenStart(value: string): number {
  let inQuotes = false;
  let start = 0;
  for (let i = 0; i < value.length; i++) {
    const ch = value[i];
    if (ch === '"') inQuotes = !inQuotes;
    else if (!inQuotes && ch === " ") start = i + 1;
  }
  return start;
}

/**
 * Given the search box's raw current value, decides what to suggest for
 * the token the user is actively typing: a matching set of qualifier keys
 * (typing a bare prefix like "eco"), a matching set of qualifier values
 * (typing "ecosystem:np"), or nothing (a plain free-text word, or a
 * qualifier this doesn't offer value suggestions for). An empty box
 * suggests every qualifier, as a hint of what the box can do.
 */
export function suggestQualifiers(value: string): QualifierSuggestion {
  if (value.trim() === "") return { kind: "keys", matches: QUALIFIER_HELP };

  const activeToken = value.slice(activeTokenStart(value));
  if (activeToken === "") return { kind: "none" };

  const colonIdx = activeToken.indexOf(":");
  if (colonIdx === -1) {
    const prefix = activeToken.replace(/^-/, "").toLowerCase();
    const matches = QUALIFIER_HELP.filter((q) => q.key.startsWith(prefix));
    return matches.length > 0 ? { kind: "keys", matches } : { kind: "none" };
  }

  const key = activeToken.slice(0, colonIdx).replace(/^-/, "").toLowerCase();
  const valuePrefix = activeToken.slice(colonIdx + 1).toLowerCase();
  if (key === "ecosystem" || key === "type") {
    const matches = PACKAGE_SEARCH_ECOSYSTEMS.filter((eco) =>
      eco.startsWith(valuePrefix),
    );
    return matches.length > 0
      ? { kind: "values", key: "ecosystem", matches }
      : { kind: "none" };
  }
  return { kind: "none" };
}

/** Replaces the token being typed with "key:", ready for a value. */
export function applyQualifierKey(value: string, key: string): string {
  return value.slice(0, activeTokenStart(value)) + `${key}:`;
}

/**
 * Replaces the token being typed with a completed "key:value" - preserving
 * whatever the user already typed for the key itself (leading "-", "type:"
 * vs "ecosystem:") - plus a trailing space so they can keep composing the
 * query.
 */
export function applyQualifierValue(
  value: string,
  qualifierValue: string,
): string {
  const start = activeTokenStart(value);
  const activeToken = value.slice(start);
  const colonIdx = activeToken.indexOf(":");
  const prefix =
    colonIdx === -1 ? activeToken : activeToken.slice(0, colonIdx + 1);
  return value.slice(0, start) + prefix + qualifierValue + " ";
}

// ---- Ecosystem pills ---------------------------------------------------
//
// The package browser's ecosystem pills are a view over the query text, not
// separate state: the text is the single source of truth, so what the pills
// show and what the request sends can never disagree. Repeated
// "ecosystem:" qualifiers OR (see mergeCSV), so selecting a second pill
// appends a second qualifier.

// ecosystemToken reads a token as a positive (non-negated) ecosystem
// qualifier and returns its comma-split values, else null. "-ecosystem:x"
// is an exclusion, not a selection, so it never counts.
function ecosystemToken(text: string): string[] | null {
  const { negate, key, value } = parseToken(text);
  if (negate || (key !== "ecosystem" && key !== "type")) return null;
  return value.split(",").filter(Boolean);
}

/** The ecosystems the query selects via positive `ecosystem:`/`type:` qualifiers (lower-cased, in order, deduped). */
export function selectedEcosystems(query: string): string[] {
  const seen = new Set<string>();
  for (const { text, isGap } of splitWithGaps(query)) {
    if (isGap) continue;
    for (const v of ecosystemToken(text) ?? []) seen.add(v.toLowerCase());
  }
  return [...seen];
}

/**
 * Toggles `ecosystem` in the query text. Not selected: appends
 * `ecosystem:<id>` (an existing selection stays, so the two OR, as the
 * parser does for repeated qualifiers). Selected: removes it from every
 * positive `ecosystem:`/`type:` qualifier that names it (dropping a
 * qualifier that becomes empty, trimming a comma list). Everything else,
 * free text, other qualifiers, `-ecosystem:`, and spacing, is untouched.
 */
export function toggleEcosystemQualifier(
  query: string,
  ecosystem: string,
): string {
  const id = ecosystem.toLowerCase();
  if (!selectedEcosystems(query).includes(id)) {
    if (query.trim() === "") return `ecosystem:${ecosystem}`;
    const sep = /\s$/.test(query) ? "" : " ";
    return `${query}${sep}ecosystem:${ecosystem}`;
  }

  const parts = splitWithGaps(query);
  const out: string[] = [];
  let dropGapBefore = false;
  parts.forEach((part, i) => {
    if (part.isGap) {
      // A gap directly after a removed token goes with it, so no double space is left behind.
      if (dropGapBefore) dropGapBefore = false;
      else out.push(part.text);
      return;
    }
    const values = part.isGap ? null : ecosystemToken(part.text);
    if (!values || !values.some((v) => v.toLowerCase() === id)) {
      out.push(part.text);
      return;
    }
    const rest = values.filter((v) => v.toLowerCase() !== id);
    if (rest.length > 0) {
      const { key } = parseToken(part.text);
      out.push(`${key}:${rest.join(",")}`);
      return;
    }
    if (i === parts.length - 1) {
      // Last token: drop the gap before it instead.
      const prev = out[out.length - 1];
      if (prev !== undefined && /^\s+$/.test(prev)) out.pop();
    } else {
      dropGapBefore = true;
    }
  });
  return out.join("");
}
