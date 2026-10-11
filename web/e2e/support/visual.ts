import fs from "node:fs";
import path from "node:path";

import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page, type TestInfo } from "@playwright/test";
import pixelmatch from "pixelmatch";
import { PNG } from "pngjs";

import type { KnownSpecDefect } from "../../src/gallery/types";
import { COARSE_CONTEXT_OPTIONS, SCREENSHOT_OPTIONS } from "./chromium";
import {
  isGlyphMask,
  outPaths,
  readManifest,
  referencePaths,
  type ManifestState,
} from "./manifest";

/**
 * Tolerance. Tighten these as components stabilize; never loosen them in a component's own spec
 * without a written reason in its HANDOFFS note.
 *
 * A comparison passes when differing pixels <= NOISE_FLOOR_PIXELS, or when BOTH hold:
 *   differing pixels <= MAX_DIFF_PIXELS   and   differing pixels / total pixels <= MAX_DIFF_RATIO
 * A state with `knownSpecDefect` passes on its hard pixel ceiling instead (see StateDef).
 */
// Strict by default. 0.1 hid pale elements (a 238 vs 255 grey bar is about 17 levels). 0.02 flags a difference of
// roughly 6 grey levels or more and ignores 1 to 5 levels of anti-aliasing noise on rounded corners (a threshold of
// 0 flagged 30 to 40 such pixels on a correct skeleton). Set KURRA_VISUAL_THRESHOLD=0 for a fully strict run.
export const PIXEL_THRESHOLD = Number(
  process.env.KURRA_VISUAL_THRESHOLD ?? 0.02,
);
const INCLUDE_AA = process.env.KURRA_VISUAL_INCLUDE_AA !== "0"; // count anti-aliased pixels too
export const MAX_DIFF_RATIO = Number(
  process.env.KURRA_VISUAL_MAX_RATIO ?? 0.0005,
); // 0.05 percent
export const MAX_DIFF_PIXELS = Number(
  process.env.KURRA_VISUAL_MAX_PIXELS ?? 25,
);

/**
 * Absolute noise floor: a case passes when it differs by at most this many pixels, whatever the ratio cap says. A small
 * cell (a wizard node is about 5700 px) made the 0.05 percent cap 2.86 px, and 1 to 5 level anti-aliasing on rounded
 * corners is not a finding. Anything above it still has to meet MAX_DIFF_RATIO and MAX_DIFF_PIXELS. Env override:
 * KURRA_VISUAL_NOISE_FLOOR.
 */
export const NOISE_FLOOR_PIXELS = Number(
  process.env.KURRA_VISUAL_NOISE_FLOOR ?? 8,
);

export type Theme = "light" | "dark";
export type Interaction = "hover" | "focus" | "focus-visible" | "active";

export type MatchOptions = {
  slug: string;
  stateId: string;
  theme: Theme;
  width: number;
  density?: "comfortable" | "compact";
  pointer?: "fine" | "coarse";
  interaction?: Interaction | null;
  /** Selectors blanked in both images (StateDef.mask). */
  mask?: string[];
  /** Override for one call. Requires a comment in the spec file saying why. */
  tolerance?: { ratio?: number; pixels?: number };
  /** StateDef.knownSpecDefect: a hard pixel ceiling replaces the ratio and pixel caps. No masks besides glyphs. */
  knownSpecDefect?: KnownSpecDefect | null;
};

export type Metrics = {
  passed: boolean;
  diffPixels: number;
  ratio: number;
  total: number;
  width: number;
  height: number;
  maskedPixels: number;
  /** Differing pixels with no masks applied: informational, for data-visual-mask states. */
  rawDiffPixels: number;
  maxDiffPixels: number;
  maxDiffRatio: number;
  noiseFloor: number;
  knownSpecDefect?: KnownSpecDefect;
};

type Mask = { x: number; y: number; w: number; h: number };

function readPng(file: string): PNG {
  return PNG.sync.read(fs.readFileSync(file));
}

/** Marker for the area a size-mismatched image is padded with (allowSizeMismatch): opaque, not a mask colour. */
const PAD_MARKER: [number, number, number, number] = [0, 255, 0, 255];

/** Pad an image to w x h with the marker colour (top-left aligned), so extra area in the other image counts as a diff. */
export function padToSize(img: PNG, w: number, h: number): PNG {
  if (img.width === w && img.height === h) return img;
  const out = new PNG({ width: w, height: h });
  for (let i = 0; i < out.data.length; i += 4) out.data.set(PAD_MARKER, i);
  PNG.bitblt(img, out, 0, 0, img.width, img.height, 0, 0);
  return out;
}

/** The pixel ceiling of a known spec defect for one theme and width. */
export function knownCeiling(
  known: KnownSpecDefect,
  theme: Theme,
  width: number,
): number {
  return (
    known.pixelsByCase?.[theme]?.[width] ??
    known.pixelsByWidth?.[width] ??
    known.pixelsByTheme?.[theme] ??
    known.pixels
  );
}

function paintMasks(img: PNG, masks: Mask[]): number {
  const covered = new Set<number>();
  for (const m of masks) {
    const x0 = Math.max(0, Math.floor(m.x));
    const y0 = Math.max(0, Math.floor(m.y));
    const x1 = Math.min(img.width, Math.ceil(m.x + m.w));
    const y1 = Math.min(img.height, Math.ceil(m.y + m.h));
    for (let y = y0; y < y1; y++) {
      for (let x = x0; x < x1; x++) {
        const i = (y * img.width + x) * 4;
        covered.add(y * img.width + x);
        img.data[i] = 255;
        img.data[i + 1] = 0;
        img.data[i + 2] = 255;
        img.data[i + 3] = 255;
      }
    }
  }
  return covered.size;
}

/** Open the harness on one state and wait until fonts are loaded and it is painted. For non-screenshot browser cases. */
export async function openState(
  page: Page,
  {
    slug,
    stateId,
    theme = "light",
    width = 840,
    density = "comfortable",
  }: {
    slug: string;
    stateId: string;
    theme?: Theme;
    width?: number;
    density?: string;
  },
) {
  await page.goto(
    `/?${new URLSearchParams({ c: slug, s: stateId, theme, w: String(width), density }).toString()}`,
  );
  await waitReady(page);
}

async function waitReady(page: Page) {
  await page.waitForFunction(() => window.__KURRA_READY__ === true, undefined, {
    timeout: 15_000,
  });
  await page.evaluate(async () => {
    await Promise.all(
      [...document.fonts].map((f) => f.load().catch(() => undefined)),
    );
    await document.fonts.ready;
  });
}

async function applyInteraction(page: Page, interaction: Interaction) {
  const target = page.locator("[data-visual-target]").first();
  await expect(
    target,
    "state declares an interaction but nothing has [data-visual-target]",
  ).toHaveCount(1);
  if (interaction === "hover") await target.hover();
  else if (interaction === "focus") await target.focus();
  else if (interaction === "focus-visible") {
    // Tab until the target is focused: only keyboard focus matches :focus-visible.
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    for (let i = 0; i < 30; i++) {
      await page.keyboard.press("Tab");
      if (await target.evaluate((el) => el === document.activeElement)) break;
    }
    await expect(target).toBeFocused();
  } else if (interaction === "active") {
    await target.hover();
    await page.mouse.down();
  }
}

/** Render one harness state and compare it to the specimen reference. Throws with counts on failure. */
export async function expectMatchesSpec(
  page: Page,
  testInfo: TestInfo,
  opts: MatchOptions,
): Promise<Metrics> {
  const { slug, stateId, theme, width } = opts;
  const known = opts.knownSpecDefect ?? null;
  const hiding = (opts.mask ?? []).filter((m) => !isGlyphMask(m));
  if (known && hiding.length)
    throw new Error(
      `${slug}/${stateId}: a knownSpecDefect state cannot also mask (${hiding.join(", ")}); remove the mask or the marker.`,
    );
  const ref = referencePaths(slug, stateId, theme, width);
  const out = outPaths(slug, stateId, theme, width);
  if (!fs.existsSync(ref.png) || !fs.existsSync(ref.json)) {
    throw new Error(
      `No reference for ${slug}/${stateId}.${theme}.${width}. Run: npm run spec:reference -- ${slug}\n` +
        `(or npm run test:visual -- ${slug}, which captures missing references first).`,
    );
  }
  const meta = JSON.parse(fs.readFileSync(ref.json, "utf8")) as {
    cellWidth: number;
  };

  const params = new URLSearchParams({
    c: slug,
    s: stateId,
    theme,
    w: String(width),
    density: opts.density ?? "comfortable",
    pointer: opts.pointer ?? "fine",
    cw: String(meta.cellWidth),
  });
  await page.goto(`/?${params.toString()}`);
  await waitReady(page);
  if (opts.interaction) await applyInteraction(page, opts.interaction);

  const cell = page.locator(".harness .state");
  const masks: Mask[] = await page.evaluate((selectors) => {
    const box = document
      .querySelector(".harness .state")
      ?.getBoundingClientRect();
    if (!box) return [];
    return selectors.flatMap((sel) =>
      [...document.querySelectorAll(sel)].map((el) => {
        const r = el.getBoundingClientRect();
        return {
          x: r.left - box.left,
          y: r.top - box.top,
          w: r.width,
          h: r.height,
        };
      }),
    );
  }, opts.mask ?? []);
  const actualBuf = await cell.screenshot(SCREENSHOT_OPTIONS);
  if (opts.interaction === "active") await page.mouse.up();

  fs.mkdirSync(path.dirname(out.actual), { recursive: true });
  fs.writeFileSync(out.actual, actualBuf);
  fs.copyFileSync(ref.png, out.reference);

  let actual: PNG = PNG.sync.read(actualBuf);
  let reference: PNG = readPng(ref.png);
  const mismatch =
    actual.width !== reference.width || actual.height !== reference.height;
  if (mismatch && known?.allowSizeMismatch) {
    const W = Math.max(actual.width, reference.width);
    const H = Math.max(actual.height, reference.height);
    actual = padToSize(actual, W, H);
    reference = padToSize(reference, W, H);
  } else if (mismatch) {
    const msg =
      `${slug}/${stateId} ${theme} ${width}: size mismatch, actual ${actual.width}x${actual.height} vs reference ` +
      `${reference.width}x${reference.height}. Compare: /compare.html?c=${slug}&s=${stateId}`;
    fs.writeFileSync(
      out.json,
      JSON.stringify({ passed: false, error: msg }, null, 2),
    );
    await testInfo.attach("actual", {
      path: out.actual,
      contentType: "image/png",
    });
    await testInfo.attach("reference", {
      path: out.reference,
      contentType: "image/png",
    });
    throw new Error(msg);
  }

  const { width: w, height: h } = actual;
  const total = w * h;
  const raw = pixelmatch(reference.data, actual.data, undefined, w, h, {
    threshold: PIXEL_THRESHOLD,
    includeAA: INCLUDE_AA,
  });

  paintMasks(actual, masks);
  const maskedRef = mismatch ? reference : readPng(ref.png);
  const maskedPixels = paintMasks(maskedRef, masks);
  const diff = new PNG({ width: w, height: h });
  const diffPixels = pixelmatch(maskedRef.data, actual.data, diff.data, w, h, {
    threshold: PIXEL_THRESHOLD,
    includeAA: INCLUDE_AA,
  });
  fs.writeFileSync(out.diff, PNG.sync.write(diff));

  const maxPixels = opts.tolerance?.pixels ?? MAX_DIFF_PIXELS;
  const maxRatio = opts.tolerance?.ratio ?? MAX_DIFF_RATIO;
  const ratio = diffPixels / total;
  const ceiling = known ? knownCeiling(known, theme, width) : 0;
  const passed =
    diffPixels <= NOISE_FLOOR_PIXELS ||
    (known
      ? diffPixels <= ceiling
      : diffPixels <= maxPixels && ratio <= maxRatio);
  const metrics: Metrics = {
    passed,
    diffPixels,
    ratio,
    total,
    width: w,
    height: h,
    maskedPixels,
    rawDiffPixels: raw,
    maxDiffPixels: maxPixels,
    maxDiffRatio: maxRatio,
    noiseFloor: NOISE_FLOOR_PIXELS,
    ...(known ? { knownSpecDefect: known } : {}),
  };
  fs.writeFileSync(out.json, JSON.stringify(metrics, null, 2));

  await testInfo.attach("reference", {
    path: out.reference,
    contentType: "image/png",
  });
  await testInfo.attach("actual", {
    path: out.actual,
    contentType: "image/png",
  });
  await testInfo.attach("diff", { path: out.diff, contentType: "image/png" });
  testInfo.annotations.push({
    type: "visual",
    description: `${diffPixels}px differ of ${total} (${(ratio * 100).toFixed(4)}%); masked ${maskedPixels}px; raw ${raw}px`,
  });

  if (known) {
    const line = `known spec defect ${slug}/${stateId} ${theme} ${width}: ${diffPixels} px (ceiling ${ceiling}): ${known.reason}`;
    console.log(line);
    testInfo.annotations.push({ type: "known-spec-defect", description: line });
  }

  expect(
    passed,
    `${slug}/${stateId} ${theme} ${width}: ${diffPixels} differing px of ${total} (${(ratio * 100).toFixed(4)} percent); ` +
      (known
        ? `known spec defect ceiling ${ceiling} px (${known.reason}). `
        : `allowed <= ${maxPixels} px and <= ${(maxRatio * 100).toFixed(4)} percent (noise floor ${NOISE_FLOOR_PIXELS} px). `) +
      `Masked ${maskedPixels} px, raw diff without masks ${raw} px.\n` +
      `LOOK at it: /compare.html?c=${slug}&s=${stateId}&theme=${theme}&w=${width}  or  ${out.diff}`,
  ).toBe(true);
  return metrics;
}

/** axe in the real browser (contrast included), scoped to the state cell. Both themes run because every state does. */
export async function expectNoAxeViolations(
  page: Page,
  disableRules: string[] = [],
) {
  const results = await new AxeBuilder({ page })
    .include(".harness .state")
    .disableRules(disableRules)
    .analyze();
  const summary = results.violations
    .map(
      (v) =>
        `${v.id} (${v.impact}): ${v.help}\n    ${v.nodes.map((n) => n.target.join(" ")).join("\n    ")}`,
    )
    .join("\n");
  expect(results.violations, `axe violations:\n${summary}`).toEqual([]);
}

export type SuiteOptions = {
  /** Restrict to these state ids (debugging only). */
  states?: string[];
  /** Run axe on every state, both themes (default true). Turn a rule off only with a written reason. */
  axe?: boolean | { disableRules: string[] };
};

/**
 * The whole visual suite of a component from its states file: every state x theme x width,
 * each compared to the specimen and scanned by axe.
 *
 *   import { visualSuite } from "../support/visual";
 *   visualSuite("button");
 */
export function visualSuite(slug: string, only: SuiteOptions = {}) {
  const states: ManifestState[] = (readManifest()[slug] ?? []).filter(
    (s) => s.visual && (!only?.states || only.states.includes(s.id)),
  );
  if (states.length === 0) {
    throw new Error(
      `No states for "${slug}" in .visual/manifest.json. Does src/components/${slug}/${slug}.states.tsx export \`states\`?`,
    );
  }
  test.describe(`${slug} visual`, () => {
    for (const state of states) {
      for (const theme of state.themes) {
        for (const width of state.widths) {
          const name = `${state.id} [${theme}, ${width}px]`;
          test(name, async ({ browser }, testInfo) => {
            const context = await browser.newContext({
              ...testInfo.project.use,
              ...(state.pointer === "coarse" ? COARSE_CONTEXT_OPTIONS : {}),
              viewport: { width: Math.max(width + 64, 480), height: 900 },
            });
            const page = await context.newPage();
            try {
              await expectMatchesSpec(page, testInfo, {
                slug,
                stateId: state.id,
                theme,
                width,
                density: state.density,
                pointer: state.pointer,
                interaction: state.interaction,
                mask: state.mask,
                knownSpecDefect: state.knownSpecDefect,
              });
              if (only.axe !== false) {
                await expectNoAxeViolations(page, [
                  ...(typeof only.axe === "object"
                    ? only.axe.disableRules
                    : []),
                  ...state.axeDisable,
                ]);
              }
            } finally {
              await context.close();
            }
          });
        }
      }
    }
  });
}
