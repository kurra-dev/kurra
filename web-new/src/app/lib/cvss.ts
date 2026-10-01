// A small pure CVSS v3.x vector parser and base-score calculator (FIRST.org CVSS v3.1 specification, section 7 and
// appendix A; v3.0 differs only in its Roundup). The vector is the source of truth: a score the API gives is shown
// as is, and this one is used when only the vector came. CVSS v2 and v4 are recognised but not scored.

export type CvssRating = "none" | "low" | "medium" | "high" | "critical";

export type CvssMetricKey = "AV" | "AC" | "PR" | "UI" | "S" | "C" | "I" | "A";

export interface CvssMetric {
  key: CvssMetricKey;
  /** The vector's value code (`N`, `L`, `H`...). */
  code: string;
  /** "Attack vector". */
  label: string;
  /** "Network". */
  value: string;
}

export interface CvssV3 {
  kind: "v3";
  version: "3.0" | "3.1";
  /** The eight base metrics in the order of the specification. */
  metrics: CvssMetric[];
  score: number;
  rating: CvssRating;
  exploitability: number;
  impact: number;
  scopeChanged: boolean;
}

export interface CvssOther {
  kind: "other";
  /** "2.0", "4.0", or undefined when the vector has no recognisable version. */
  version?: string;
}

export type ParsedCvss = CvssV3 | CvssOther;

const NAMES: Record<
  CvssMetricKey,
  [label: string, values: Record<string, string>]
> = {
  AV: [
    "Attack vector",
    { N: "Network", A: "Adjacent", L: "Local", P: "Physical" },
  ],
  AC: ["Attack complexity", { L: "Low", H: "High" }],
  PR: ["Privileges required", { N: "None", L: "Low", H: "High" }],
  UI: ["User interaction", { N: "None", R: "Required" }],
  S: ["Scope", { U: "Unchanged", C: "Changed" }],
  C: ["Confidentiality", { N: "None", L: "Low", H: "High" }],
  I: ["Integrity", { N: "None", L: "Low", H: "High" }],
  A: ["Availability", { N: "None", L: "Low", H: "High" }],
};

export const CVSS_METRIC_ORDER: readonly CvssMetricKey[] = [
  "AV",
  "AC",
  "PR",
  "UI",
  "S",
  "C",
  "I",
  "A",
];

const AV = { N: 0.85, A: 0.62, L: 0.55, P: 0.2 } as const;
const AC = { L: 0.77, H: 0.44 } as const;
const PR_UNCHANGED = { N: 0.85, L: 0.62, H: 0.27 } as const;
const PR_CHANGED = { N: 0.85, L: 0.68, H: 0.5 } as const;
const UI = { N: 0.85, R: 0.62 } as const;
const CIA = { H: 0.56, L: 0.22, N: 0 } as const;

/** CVSS v3.1 Roundup (appendix A): the smallest number, to one decimal, that is at least the input, free of float noise. */
export function roundUp31(x: number): number {
  const int = Math.round(x * 100000);
  return int % 10000 === 0 ? int / 100000 : (Math.floor(int / 10000) + 1) / 10;
}

/** CVSS v3.0 Roundup: the plain ceiling to one decimal. */
export function roundUp30(x: number): number {
  return Math.ceil(x * 10) / 10;
}

/** The qualitative rating of a base score (specification table 14). */
export function cvssRating(score: number): CvssRating {
  if (score <= 0) return "none";
  if (score < 4) return "low";
  if (score < 7) return "medium";
  if (score < 9) return "high";
  return "critical";
}

/**
 * Parses a vector. A v3.0 or v3.1 vector with all eight base metrics gives the metrics and the base score; a v2 or v4
 * vector gives `kind: "other"`; anything else (including a v3 vector with a missing or invalid base metric) is null.
 * Temporal and environmental metrics are ignored.
 */
export function parseCvss(
  vector: string | undefined | null,
): ParsedCvss | null {
  const text = (vector ?? "").trim();
  if (!text) return null;
  const prefix = /^CVSS:(\d\.\d)\//.exec(text);
  if (!prefix) {
    return /(^|\/)AV:[LAN]\/AC:[HML]\/Au:[MSN]\//.test(text)
      ? { kind: "other", version: "2.0" }
      : null;
  }
  const version = prefix[1]!;
  if (version !== "3.0" && version !== "3.1") {
    return version === "4.0" ? { kind: "other", version } : null;
  }
  const given = new Map<string, string>();
  for (const part of text.slice(prefix[0].length).split("/")) {
    const [key, value] = part.split(":");
    if (!key || !value || given.has(key)) return null;
    given.set(key, value);
  }
  const metrics: CvssMetric[] = [];
  for (const key of CVSS_METRIC_ORDER) {
    const code = given.get(key);
    const [label, values] = NAMES[key];
    const value = code === undefined ? undefined : values[code];
    if (code === undefined || value === undefined) return null;
    metrics.push({ key, code, label, value });
  }
  const code = (k: CvssMetricKey) => given.get(k)!;
  const scopeChanged = code("S") === "C";
  const roundUp = version === "3.1" ? roundUp31 : roundUp30;

  const iss =
    1 -
    (1 - CIA[code("C") as keyof typeof CIA]) *
      (1 - CIA[code("I") as keyof typeof CIA]) *
      (1 - CIA[code("A") as keyof typeof CIA]);
  const impact = scopeChanged
    ? 7.52 * (iss - 0.029) - 3.25 * (iss - 0.02) ** 15
    : 6.42 * iss;
  const pr = (scopeChanged ? PR_CHANGED : PR_UNCHANGED)[
    code("PR") as keyof typeof PR_CHANGED
  ];
  const exploitability =
    8.22 *
    AV[code("AV") as keyof typeof AV] *
    AC[code("AC") as keyof typeof AC] *
    pr *
    UI[code("UI") as keyof typeof UI];
  const score =
    impact <= 0
      ? 0
      : scopeChanged
        ? roundUp(Math.min(1.08 * (impact + exploitability), 10))
        : roundUp(Math.min(impact + exploitability, 10));
  return {
    kind: "v3",
    version,
    metrics,
    score,
    rating: cvssRating(score),
    exploitability: Math.round(exploitability * 10) / 10,
    impact: Math.round(Math.max(impact, 0) * 10) / 10,
    scopeChanged,
  };
}
