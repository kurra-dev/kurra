// A small pure CVSS v3.x vector parser and base-score calculator (FIRST.org CVSS v3.1 specification, section 7 and
// appendix A; v3.0 differs only in its Roundup). The vector is the source of truth: a score the API gives is shown
// as is, and this one is used when only the vector came. CVSS v2 and v4 are recognised but not scored.

import { i18n, type MessageDescriptor } from "@lingui/core";
import { msg } from "@lingui/core/macro";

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

// The CVSS metric names and values are the specification's own terms. They are descriptors, resolved with `i18n._`
// when a vector is parsed, so they follow the active language.
const NONE = msg({
  id: "app-lib-rest.cvss-value-none",
  message: "None",
  comment:
    "A level of a CVSS metric, meaning no effect or no requirement. Not a severity.",
});
const LOW = msg({
  id: "app-lib-rest.cvss-value-low",
  message: "Low",
  comment: "A level of a CVSS metric. Not a severity.",
});
const HIGH = msg({
  id: "app-lib-rest.cvss-value-high",
  message: "High",
  comment: "A level of a CVSS metric. Not a severity.",
});

const NAMES: Record<
  CvssMetricKey,
  [label: MessageDescriptor, values: Record<string, MessageDescriptor>]
> = {
  AV: [
    msg({
      id: "app-lib-rest.cvss-attack-vector",
      message: "Attack vector",
      comment:
        "Name of a CVSS metric: how an attacker reaches the vulnerable component. Shown with one of the values Network, Adjacent, Local or Physical.",
    }),
    {
      N: msg({
        id: "app-lib-rest.cvss-attack-vector-network",
        message: "Network",
        comment:
          "Value of the CVSS attack vector metric: reachable over a network.",
      }),
      A: msg({
        id: "app-lib-rest.cvss-attack-vector-adjacent",
        message: "Adjacent",
        comment:
          "Value of the CVSS attack vector metric: reachable only from the same shared network.",
      }),
      L: msg({
        id: "app-lib-rest.cvss-attack-vector-local",
        message: "Local",
        comment:
          "Value of the CVSS attack vector metric: needs local access to the machine.",
      }),
      P: msg({
        id: "app-lib-rest.cvss-attack-vector-physical",
        message: "Physical",
        comment:
          "Value of the CVSS attack vector metric: needs physical access to the machine.",
      }),
    },
  ],
  AC: [
    msg({
      id: "app-lib-rest.cvss-attack-complexity",
      message: "Attack complexity",
      comment:
        "Name of a CVSS metric: how hard the attack is to carry out. Shown with the value Low or High.",
    }),
    { L: LOW, H: HIGH },
  ],
  PR: [
    msg({
      id: "app-lib-rest.cvss-privileges-required",
      message: "Privileges required",
      comment:
        "Name of a CVSS metric: the access an attacker needs before the attack. Shown with the value None, Low or High.",
    }),
    { N: NONE, L: LOW, H: HIGH },
  ],
  UI: [
    msg({
      id: "app-lib-rest.cvss-user-interaction",
      message: "User interaction",
      comment:
        "Name of a CVSS metric: whether another person has to take part in the attack. Shown with the value None or Required.",
    }),
    {
      N: NONE,
      R: msg({
        id: "app-lib-rest.cvss-user-interaction-required",
        message: "Required",
        comment: "Value of the CVSS user interaction metric.",
      }),
    },
  ],
  S: [
    msg({
      id: "app-lib-rest.cvss-scope",
      message: "Scope",
      comment:
        "Name of a CVSS metric: whether the attack reaches beyond the vulnerable component. Shown with the value Unchanged or Changed.",
    }),
    {
      U: msg({
        id: "app-lib-rest.cvss-scope-unchanged",
        message: "Unchanged",
        comment:
          "Value of the CVSS scope metric: the attack stays within the vulnerable component.",
      }),
      C: msg({
        id: "app-lib-rest.cvss-scope-changed",
        message: "Changed",
        comment:
          "Value of the CVSS scope metric: the attack reaches beyond the vulnerable component.",
      }),
    },
  ],
  C: [
    msg({
      id: "app-lib-rest.cvss-confidentiality",
      message: "Confidentiality",
      comment:
        "Name of a CVSS metric: the effect on keeping data private. Shown with the value None, Low or High.",
    }),
    { N: NONE, L: LOW, H: HIGH },
  ],
  I: [
    msg({
      id: "app-lib-rest.cvss-integrity",
      message: "Integrity",
      comment:
        "Name of a CVSS metric: the effect on keeping data unaltered. Shown with the value None, Low or High.",
    }),
    { N: NONE, L: LOW, H: HIGH },
  ],
  A: [
    msg({
      id: "app-lib-rest.cvss-availability",
      message: "Availability",
      comment:
        "Name of a CVSS metric: the effect on keeping the system usable. Shown with the value None, Low or High.",
    }),
    { N: NONE, L: LOW, H: HIGH },
  ],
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
    metrics.push({ key, code, label: i18n._(label), value: i18n._(value) });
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
