import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";

import { isGlyphMask, type ManifestState } from "../e2e/support/manifest";
import { SPEC_FILE_MASKS } from "../e2e/support/visual-debt";
import { buildManifest } from "./lib/load-states";

// Writes the verification report: one row per design-system entry, computed from the repo (states files, contracts,
// unit test files, `playwright test --list`). Nothing here is typed by hand.

const DS_DIR = path.resolve(
  process.env.KURRA_DS_DIR ?? "../../kurra-design-system/design-system",
);
const SPEC_DIR = path.join(DS_DIR, "spec");
if (!fs.existsSync(SPEC_DIR))
  throw new Error(`spec not found at ${SPEC_DIR}. Set KURRA_DS_DIR.`);

const WEAK_CEILING = 5000;
const NOISE_FLOOR = Number(process.env.KURRA_VISUAL_NOISE_FLOOR ?? 8);

// ---- entries: DEPENDENCY_MAP rows (layer, rank, slug)
type Entry = { slug: string; layer: string; rank: number };
const entries: Entry[] = [];
for (const line of fs
  .readFileSync(path.join(SPEC_DIR, "the component dependency map"), "utf8")
  .split("\n")) {
  const m = /^\| (L\d) \| (\d+) \| `([a-z0-9-]+)` \|/.exec(line);
  if (m) entries.push({ layer: m[1]!, rank: Number(m[2]), slug: m[3]! });
}

// ---- contracts: rule ids per component from the rule coverage table
const RULE_ID = /\b[A-Z]{2,5}-\d{2,3}\b/g;
const RULE_ROW =
  /^\| ([A-Z]{2,5}-\d{2,3}) \| (?:MUST NOT|MUST|SHOULD NOT|SHOULD|MAY)\b/;
const contractRules = new Map<string, Set<string>>();
for (const file of fs.readdirSync(SPEC_DIR)) {
  if (!/^contracts-k\d+\.md$/.test(file)) continue;
  let slug: string | null = null;
  for (const line of fs
    .readFileSync(path.join(SPEC_DIR, file), "utf8")
    .split("\n")) {
    const marker = /<!-- contract: ([a-z0-9-]+) -->/.exec(line);
    if (marker) {
      slug = marker[1]!;
      contractRules.set(slug, new Set());
      continue;
    }
    const row = slug ? RULE_ROW.exec(line) : null;
    if (row && slug) contractRules.get(slug)!.add(row[1]!);
  }
}

// ---- unit tests: static count and titles of it()/test() calls
const TEST_CALL =
  /\b(?:it|test)(?:\.(?:each|skip|todo|only|fails))?\s*(?:\([^)]*\))?\(\s*(["'`])((?:\\.|(?!\1).)*)\1/g;
function unitTests(slug: string): { count: number; titles: string[] } {
  const dir = slug === "hooks" ? "src/hooks" : `src/components/${slug}`;
  if (!fs.existsSync(dir)) return { count: 0, titles: [] };
  const titles: string[] = [];
  for (const f of fs.readdirSync(dir)) {
    if (!/\.test\.tsx?$/.test(f)) continue;
    const src = fs.readFileSync(path.join(dir, f), "utf8");
    for (const m of src.matchAll(TEST_CALL)) titles.push(m[2]!);
  }
  return { count: titles.length, titles };
}

// ---- Playwright: the exact case list, split into the generated visual suite and the browser cases
type Cases = { visual: number; browser: number; titles: string[] };
const cases = new Map<string, Cases>();
function playwrightList() {
  const out = execFileSync(
    "npx",
    ["playwright", "test", "--list", "--reporter=json"],
    {
      encoding: "utf8",
      maxBuffer: 256 * 1024 * 1024,
      stdio: ["ignore", "pipe", "ignore"],
    },
  );
  type Suite = {
    title: string;
    specs?: { title: string; file: string }[];
    suites?: Suite[];
  };
  const walk = (s: Suite, trail: string[]) => {
    const here = [...trail, s.title];
    for (const spec of s.specs ?? []) {
      const m = /^components\/([a-z0-9-]+)\.spec\.ts$/.exec(here[0] ?? "");
      if (!m) continue;
      const c = cases.get(m[1]!) ?? { visual: 0, browser: 0, titles: [] };
      if (spec.file === "support/visual.ts") c.visual += 1;
      else {
        c.browser += 1;
        c.titles.push(spec.title);
      }
      cases.set(m[1]!, c);
    }
    for (const child of s.suites ?? []) walk(child, here);
  };
  for (const s of (JSON.parse(out) as { suites: Suite[] }).suites) walk(s, []);
}

// ---- visual classes from the state manifest
const ceilingOf = (
  d: NonNullable<ManifestState["knownSpecDefect"]>,
  theme: "light" | "dark",
  width: number,
) =>
  d.pixelsByCase?.[theme]?.[width] ??
  d.pixelsByWidth?.[width] ??
  d.pixelsByTheme?.[theme] ??
  d.pixels;

type VisualClass = "exact" | "bounded" | "masked" | "behaviour-only" | "none";
type Visual = {
  cls: VisualClass;
  states: number;
  behaviourStates: number;
  ceilingSum: number;
  ceilingMax: number;
  hidingMasks: boolean;
};
function visualOf(states: ManifestState[] | undefined): Visual {
  const v: Visual = {
    cls: "none",
    states: 0,
    behaviourStates: 0,
    ceilingSum: 0,
    ceilingMax: 0,
    hidingMasks: false,
  };
  if (!states) return v;
  v.states = states.length;
  let defect = false;
  for (const s of states) {
    if (!s.visual) {
      v.behaviourStates += 1;
      continue;
    }
    if (s.mask.some((m) => !isGlyphMask(m))) v.hidingMasks = true;
    if (s.knownSpecDefect) {
      defect = true;
      for (const theme of s.themes)
        for (const width of s.widths) {
          const c = ceilingOf(s.knownSpecDefect, theme, width);
          v.ceilingSum += c;
          v.ceilingMax = Math.max(v.ceilingMax, c);
        }
    }
  }
  v.cls =
    v.behaviourStates === v.states
      ? "behaviour-only"
      : defect
        ? "bounded"
        : v.hidingMasks
          ? "masked"
          : "exact";
  return v;
}

// ---- run
const manifest = await buildManifest();
playwrightList();
const specFileMasked = new Set(SPEC_FILE_MASKS.map((m) => m.component));

type Row = {
  entry: Entry;
  rulesTotal: number | null;
  rulesCovered: number;
  unit: number;
  visualCases: number;
  browserCases: number;
  v: Visual;
  flags: string[];
};
const rows: Row[] = entries.map((entry) => {
  const rules = contractRules.get(entry.slug);
  const unit = unitTests(entry.slug);
  const pw = cases.get(entry.slug) ?? { visual: 0, browser: 0, titles: [] };
  const named = new Set<string>();
  for (const t of [...unit.titles, ...pw.titles])
    for (const id of t.match(RULE_ID) ?? []) named.add(id);
  const total = rules && rules.size > 0 ? rules.size : null;
  const covered = total
    ? [...(rules as Set<string>)].filter((id) => named.has(id)).length
    : named.size;
  const v = visualOf(manifest[entry.slug]);
  if (specFileMasked.has(entry.slug) && v.cls === "exact") v.cls = "masked";
  const flags: string[] = [];
  if (v.cls === "behaviour-only") flags.push("weak: no visual state");
  if (v.ceilingMax > WEAK_CEILING) flags.push("weak: ceiling above 5000 px");
  if (unit.count === 0) flags.push("no unit tests");
  return {
    entry,
    rulesTotal: total,
    rulesCovered: covered,
    unit: unit.count,
    visualCases: pw.visual,
    browserCases: pw.browser,
    v,
    flags,
  };
});

const weak = rows.filter((r) => r.flags.some((f) => f.startsWith("weak")));
const count = (c: VisualClass) => rows.filter((r) => r.v.cls === c).length;
const sum = (f: (r: Row) => number) => rows.reduce((n, r) => n + f(r), 0);
const fmt = (n: number) => n.toLocaleString("en-US");

const ruleCell = (r: Row) =>
  r.rulesTotal === null
    ? `${r.rulesCovered} named`
    : `${r.rulesCovered}/${r.rulesTotal}`;
const visualCell = (r: Row) => {
  if (r.v.cls === "bounded")
    return `bounded (sum ${fmt(r.v.ceilingSum)}, max ${fmt(r.v.ceilingMax)})`;
  if (r.v.cls === "behaviour-only")
    return `behaviour-only (${r.v.states} states)`;
  return r.v.cls;
};

const table = (head: string[], body: string[][]) =>
  [
    `| ${head.join(" | ")} |`,
    `| ${head.map(() => "---").join(" | ")} |`,
    ...body.map((r) => `| ${r.join(" | ")} |`),
  ].join("\n");

const md = `# Verification

Generated by \`npm run verification\` (\`scripts/verification.ts\`). Do not edit by hand. Every number is read from the
repo: the states files (\`.visual/manifest.json\` is rebuilt), the spec contracts under \`KURRA_DS_DIR\`, the unit test files
and \`playwright test --list\`. Ceilings are the ones in \`the visual debt list\`.

## Summary

${table(
  ["Visual verification class", "Components"],
  [
    [
      "exact (0 to the noise floor of " + NOISE_FLOOR + " px, glyph mask only)",
      String(count("exact")),
    ],
    ["bounded (\`knownSpecDefect\` ceilings)", String(count("bounded"))],
    [
      "masked (exact, but a mask hides more than glyph interiors)",
      String(count("masked")),
    ],
    [
      "behaviour-only (every state \`visual: false\`)",
      String(count("behaviour-only")),
    ],
    ["none (a module that renders nothing)", String(count("none"))],
    ["Total entries", String(rows.length)],
  ],
)}

Totals: ${fmt(sum((r) => r.unit))} unit tests, ${fmt(sum((r) => r.visualCases))} Playwright visual cases, ${fmt(sum((r) => r.browserCases))} Playwright browser cases.

## Weak components (${weak.length})

Weak means a ceiling above ${fmt(WEAK_CEILING)} px on any case, or no visual state at all (the specimen has no cell to compare;
the behaviour is proved by unit and browser cases only).

${
  weak.length
    ? table(
        [
          "Component",
          "Layer / rank",
          "Why",
          "Largest ceiling (px)",
          "Browser cases",
          "Unit tests",
        ],
        weak.map((r) => [
          `\`${r.entry.slug}\``,
          `${r.entry.layer} / ${r.entry.rank}`,
          r.flags.filter((f) => f.startsWith("weak")).join("; "),
          r.v.ceilingMax ? fmt(r.v.ceilingMax) : "-",
          String(r.browserCases),
          String(r.unit),
        ]),
      )
    : "None."
}

## Per component

Contract rules: rules of the contract's coverage table that a unit or browser test title names, over the table's rule count
(\`n named\` when the contract has no coverage table: distinct rule ids found in test titles). Unit tests are a static count of
\`it\`/\`test\` calls in the component's \`*.test.ts(x)\` files (a table-driven \`it.each\` counts once, so the total is below the number Vitest runs). Visual is the number of
generated pixel cases (state x theme x width), browser the hand-written Playwright cases (the generated suite also scans axe).

${table(
  [
    "Component",
    "Layer / rank",
    "Contract rules",
    "Unit tests",
    "Visual cases",
    "Browser cases",
    "Visual verification",
    "Flags",
  ],
  rows.map((r) => [
    `\`${r.entry.slug}\``,
    `${r.entry.layer} / ${r.entry.rank}`,
    ruleCell(r),
    String(r.unit),
    String(r.visualCases),
    String(r.browserCases),
    visualCell(r),
    r.flags.join("; "),
  ]),
)}
`;
fs.writeFileSync(path.resolve("the verification report"), md);
console.log(
  `verification: ${rows.length} entries (exact ${count("exact")}, bounded ${count("bounded")}, masked ${count("masked")}, behaviour-only ${count("behaviour-only")}, weak ${weak.length}) -> the verification report`,
);
