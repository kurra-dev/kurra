import fs from "node:fs";
import http from "node:http";
import type { AddressInfo } from "node:net";
import path from "node:path";

import {
  chromium,
  expect,
  test,
  type Browser,
  type Page,
} from "@playwright/test";
import pixelmatch from "pixelmatch";
import { PNG } from "pngjs";

import {
  CHROMIUM_ARGS,
  CONTEXT_OPTIONS,
  SCREENSHOT_OPTIONS,
} from "../support/chromium";
import { VISUAL_DIR } from "../support/manifest";
import {
  NOISE_FLOOR_PIXELS,
  PIXEL_THRESHOLD,
  openState,
} from "../support/visual";

// The specimen has no `.state` cells for this component (five palettes on `.x-command-palette-stage`), so the standard
// reference capture has nothing to join to. This spec captures those stages from the built specimen itself, with the
// same Chromium settings and cell alignment as scripts/spec-reference.ts, and compares them to the harness frames.
const SLUG = "command-palette";
const SPECIMEN = path.join(VISUAL_DIR, "ds", "dist", "component-spec.html");
const FAMILIES = [
  "open-empty",
  "typing-packages",
  "loading-packages",
  "no-results",
  "search-error",
] as const;
type Family = (typeof FAMILIES)[number];
type Theme = "light" | "dark";
const THEMES: Theme[] = ["light", "dark"];
const WIDTHS = [360, 840, 1280];

const FONTS = [
  ["geist", ["400", "500", "600"]],
  ["geist-mono", ["400", "500"]],
] as const;

function fontCss(): string {
  let css = "";
  for (const [pkg, weights] of FONTS) {
    for (const w of weights) {
      const file = path.resolve("node_modules", "@fontsource", pkg, `${w}.css`);
      css +=
        fs
          .readFileSync(file, "utf8")
          .replaceAll("url(./files/", `url(/__fonts__/${pkg}/files/`) + "\n";
    }
  }
  return css;
}

function serve(): Promise<{ url: string; close: () => void }> {
  const server = http.createServer((req, res) => {
    const url = decodeURIComponent((req.url ?? "/").split("?")[0] ?? "/");
    let file: string | null = null;
    if (url === "/component-spec.html") file = SPECIMEN;
    const m = /^\/__fonts__\/([^/]+)\/files\/([^/]+)$/.exec(url);
    if (m?.[1] && m[2])
      file = path.resolve("node_modules", "@fontsource", m[1], "files", m[2]);
    if (!file || !fs.existsSync(file)) {
      res.writeHead(404).end();
      return;
    }
    res.writeHead(200, {
      "content-type": file.endsWith(".html")
        ? "text/html; charset=utf-8"
        : "font/woff2",
      "cache-control": "no-store",
    });
    fs.createReadStream(file).pipe(res);
  });
  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => {
      const { port } = server.address() as AddressInfo;
      resolve({ url: `http://127.0.0.1:${port}`, close: () => server.close() });
    });
  });
}

const refDir = path.join(VISUAL_DIR, "reference", SLUG);
const ref = (id: string, theme: Theme, width: number) =>
  path.join(refDir, `${id}.${theme}.${width}`);

const SETUP_CSS = `
.hero,.ctl,.layout{display:none!important}
#ref-root{margin:0;padding:0;width:max-content}
#ref-root>article{display:none;margin:0}
#ref-root>article.ref-current{display:grid}
#ref-root .cmp{padding:0!important;border:0!important;gap:0!important}
#ref-root .cmp-h,#ref-root .viol,#ref-root .top-rules{display:none!important}
#ref-root .stage-wrap{max-width:none!important;flex:none}
/* The demo grid stretches each column's two auto rows to the tallest sibling, so a stage grows by its neighbours' height; drawn at its own height here. */
#ref-root .x-command-palette-col{align-content:start}
`;

/** Capture the five stages of the specimen for one theme and width (cached on disk until the specimen changes). */
async function captureSpecimen(
  browser: Browser,
  theme: Theme,
  width: number,
): Promise<void> {
  const stale = (id: string) => {
    const png = `${ref(id, theme, width)}.png`;
    return (
      !fs.existsSync(png) ||
      fs.statSync(png).mtimeMs < fs.statSync(SPECIMEN).mtimeMs
    );
  };
  if (!FAMILIES.some(stale)) return;
  const server = await serve();
  const context = await browser.newContext({
    ...CONTEXT_OPTIONS,
    viewport: { width: 1600, height: 1000 },
  });
  try {
    await context.route(/fonts\.(googleapis|gstatic)\.com/, (r) => r.abort());
    await context.addInitScript(
      ({ w }) => {
        localStorage.setItem(
          "kurra-spec",
          JSON.stringify({
            theme: "light",
            contrast: "normal",
            density: "comfortable",
            vp: "custom",
            w,
            h: 800,
            viol: false,
          }),
        );
      },
      { w: width },
    );
    const page = await context.newPage();
    await page.goto(`${server.url}/component-spec.html`, { waitUntil: "load" });
    await page.addStyleTag({ content: fontCss() });
    await page.evaluate(
      ({ css, w, t }) => {
        const st = document.createElement("style");
        st.textContent = css;
        document.head.appendChild(st);
        const root = document.createElement("div");
        root.id = "ref-root";
        document.body.appendChild(root);
        const art = document.getElementById("c-command-palette")!;
        root.appendChild(art);
        art.classList.add("ref-current");
        art.querySelectorAll<HTMLElement>(".stage-wrap").forEach((wrap) => {
          wrap.style.width = `${w + 2}px`;
        });
        window.dispatchEvent(new Event("resize"));
        document.documentElement.setAttribute("data-theme", t);
        document.body.setAttribute("data-density", "comfortable");
      },
      { css: SETUP_CSS, w: width, t: theme },
    );
    await page.evaluate(async () => {
      await Promise.all(
        [...document.fonts].map((f) => f.load().catch(() => undefined)),
      );
      await document.fonts.ready;
      await new Promise<void>((r) =>
        requestAnimationFrame(() => requestAnimationFrame(() => r())),
      );
    });
    fs.mkdirSync(refDir, { recursive: true });
    for (const [i, id] of FAMILIES.entries()) {
      const meta = await page.evaluate((index) => {
        document
          .querySelectorAll("[data-ref-target]")
          .forEach((n) => n.removeAttribute("data-ref-target"));
        const el = document.querySelectorAll<HTMLElement>(
          ".x-command-palette-col .x-command-palette-stage",
        )[index]!;
        el.setAttribute("data-ref-target", "");
        el.scrollIntoView({ block: "center", inline: "center" });
        const wrap = el.closest<HTMLElement>(".stage-wrap")!;
        wrap.style.position = "relative";
        wrap.style.left = "0px";
        wrap.style.top = "0px";
        const r0 = el.getBoundingClientRect();
        const sx = Math.round(r0.left) - r0.left;
        const sy = Math.round(r0.top) - r0.top;
        wrap.style.left = `${sx}px`;
        wrap.style.top = `${sy}px`;
        document
          .querySelectorAll<HTMLElement>(".x-command-palette-stage")
          .forEach((n) => {
            n.style.visibility = n === el ? "visible" : "hidden";
          });
        const r = el.getBoundingClientRect();
        return { cellWidth: Number(r.width.toFixed(3)) };
      }, i);
      await page.locator("[data-ref-target]").screenshot({
        path: `${ref(id, theme, width)}.png`,
        ...SCREENSHOT_OPTIONS,
      });
      fs.writeFileSync(
        `${ref(id, theme, width)}.json`,
        JSON.stringify({ id, theme, width, ...meta }, null, 2),
      );
    }
  } finally {
    await context.close();
    server.close();
  }
}

type Mask = { x: number; y: number; w: number; h: number };

function paint(img: PNG, masks: Mask[]) {
  for (const m of masks) {
    const x0 = Math.max(0, Math.floor(m.x));
    const y0 = Math.max(0, Math.floor(m.y));
    const x1 = Math.min(img.width, Math.ceil(m.x + m.w));
    const y1 = Math.min(img.height, Math.ceil(m.y + m.h));
    for (let y = y0; y < y1; y++)
      for (let x = x0; x < x1; x++) {
        const i = (y * img.width + x) * 4;
        img.data[i] = 255;
        img.data[i + 1] = 0;
        img.data[i + 2] = 255;
        img.data[i + 3] = 255;
      }
  }
}

function crop(img: PNG, b: Mask): PNG {
  const x0 = Math.max(0, Math.floor(b.x));
  const y0 = Math.max(0, Math.floor(b.y));
  const w = Math.max(0, Math.min(img.width, Math.ceil(b.x + b.w)) - x0);
  const h = Math.max(0, Math.min(img.height, Math.ceil(b.y + b.h)) - y0);
  const out = new PNG({ width: w, height: h });
  if (w > 0 && h > 0) PNG.bitblt(img, out, x0, y0, w, h, 0, 0);
  return out;
}

const count = (a: PNG, b: PNG) =>
  a.width === 0 || a.height === 0
    ? 0
    : pixelmatch(a.data, b.data, undefined, a.width, a.height, {
        threshold: PIXEL_THRESHOLD,
        includeAA: true,
      });

export type Measured = {
  total: number;
  masked: number;
  bands: Record<string, number>;
  size: [number, number];
  reference: [number, number];
};

/** Measure one family: harness frame against the specimen stage, glyph interiors masked (sanctioned). */
async function measure(
  page: Page,
  family: Family,
  theme: Theme,
  width: number,
): Promise<Measured> {
  const base = ref(family, theme, width);
  const meta = JSON.parse(fs.readFileSync(`${base}.json`, "utf8")) as {
    cellWidth: number;
  };
  await page.goto(
    `/?${new URLSearchParams({ c: SLUG, s: family, theme, w: String(width), density: "comfortable", pointer: "fine", cw: String(meta.cellWidth) })}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(async () => {
    await document.fonts.ready;
  });
  const frame = page.locator('[data-frame="stage"]');
  const info = await page.evaluate(() => {
    const f = document.querySelector('[data-frame="stage"]')!;
    const box = f.getBoundingClientRect();
    const visible = (el: Element) => {
      // Intersect the box with every clipping ancestor (the scrolling list hides rows below its edge).
      const r = el.getBoundingClientRect();
      let left = r.left,
        top = r.top,
        right = r.right,
        bottom = r.bottom;
      for (let p = el.parentElement; p && p !== f; p = p.parentElement) {
        const o = getComputedStyle(p).overflow;
        if (o !== "visible") {
          const pr = p.getBoundingClientRect();
          left = Math.max(left, pr.left);
          top = Math.max(top, pr.top);
          right = Math.min(right, pr.right);
          bottom = Math.min(bottom, pr.bottom);
        }
      }
      return {
        x: left - box.left,
        y: top - box.top,
        w: Math.max(0, right - left),
        h: Math.max(0, bottom - top),
      };
    };
    const masks = [...f.querySelectorAll("svg.lucide")].map(visible);
    const bands: {
      name: string;
      x: number;
      y: number;
      w: number;
      h: number;
    }[] = [];
    const push = (
      name: string,
      r: { x: number; y: number; w: number; h: number },
    ) => {
      if (r.w > 0 && r.h > 0) bands.push({ name, ...r });
    };
    const input = f.querySelector('[data-slot="command-palette-input"]');
    if (input) {
      const r = visible(input);
      push("input-left", { ...r, w: Math.min(r.w, 200) });
    }
    for (const el of f.querySelectorAll("[cmdk-group-heading]"))
      push("headings", visible(el));
    for (const el of f.querySelectorAll('[data-slot="command-palette-item"]')) {
      const r = visible(el);
      const kbd = el.querySelector('[data-slot="kbd"]');
      const pkg = el.getAttribute("data-verdict");
      const right = kbd
        ? kbd.getBoundingClientRect().left - box.left - 4
        : r.x + r.w;
      push(pkg ? "package-rows" : "rows", {
        ...r,
        w: Math.max(0, right - r.x),
      });
    }
    const chip = f.querySelector(
      '[data-slot="command-palette-footer"] [data-slot="chip"]',
    );
    if (chip) push("chip", visible(chip));
    for (const el of f.querySelectorAll('[data-slot="skeleton"]'))
      push("skeleton", visible(el));
    const empty = f.querySelector('[data-slot="command-palette-empty"]');
    if (empty) push("empty", visible(empty));
    return { masks, bands };
  });
  const actualBuf = await frame.screenshot(SCREENSHOT_OPTIONS);
  const out = path.join(VISUAL_DIR, "out", SLUG);
  fs.mkdirSync(out, { recursive: true });
  const stem = path.join(out, `${family}.${theme}.${width}`);
  fs.writeFileSync(`${stem}.actual.png`, actualBuf);
  fs.copyFileSync(`${base}.png`, `${stem}.reference.png`);
  let actual: PNG = PNG.sync.read(actualBuf);
  let reference: PNG = PNG.sync.read(fs.readFileSync(`${base}.png`));
  const size: [number, number] = [actual.width, actual.height];
  const refSize: [number, number] = [reference.width, reference.height];
  // A different height is reported and bounded per family (SIZE_DELTA); the common top-left box is compared.
  const w = Math.min(actual.width, reference.width);
  const h = Math.min(actual.height, reference.height);
  const region = { x: 0, y: 0, w, h };
  actual = crop(actual, region);
  reference = crop(reference, region);
  paint(actual, info.masks);
  paint(reference, info.masks);
  const diff = new PNG({ width: w, height: h });
  const total = pixelmatch(reference.data, actual.data, diff.data, w, h, {
    threshold: PIXEL_THRESHOLD,
    includeAA: true,
  });
  fs.writeFileSync(`${stem}.diff.png`, PNG.sync.write(diff));
  const bands: Record<string, number> = {};
  for (const b of info.bands)
    bands[b.name] =
      (bands[b.name] ?? 0) + count(crop(reference, b), crop(actual, b));
  const masked = info.masks.reduce(
    (n, m) => n + Math.ceil(m.w) * Math.ceil(m.h),
    0,
  );
  const measured = { total, masked, bands, size, reference: refSize };
  fs.writeFileSync(`${stem}.json`, JSON.stringify(measured, null, 2));
  return measured;
}

// Ceilings are the measured differing pixels plus at most 10 percent (theme x width), glyph interiors masked.
// What remains is the specimen's hand-drawn stand-ins, not the palette: see the handoff notes "Visual".
//   open-empty, no-results, loading: `kbd` chips (specimen `.k-kbd` words and one chip for a chain against the real Kbd:
//     arrow glyphs, "then" between chain keys, 4px padding, "Enter"), and in loading the "Actions" heading (CMD-05, Q1).
//   typing: groups in contract order (Go to before Packages) against the specimen's Packages first, real EcosystemTile and
//     VerdictPill against the specimen's plain "npm  Allowed" text, mono package names against sans.
//   search-error: the real InlineAlert against the specimen's centered hand-drawn line (+2px height).
type Ceilings = Record<Theme, Record<number, number>>;
const CEILING: Record<Family, Ceilings> = {
  "open-empty": {
    light: { 360: 1885, 840: 4663, 1280: 4600 },
    dark: { 360: 1097, 840: 2933, 1280: 2911 },
  },
  "typing-packages": {
    light: { 360: 13790, 840: 16813, 1280: 16868 },
    dark: { 360: 13676, 840: 15753, 1280: 15810 },
  },
  "loading-packages": {
    light: { 360: 655, 840: 3446, 1280: 3441 },
    dark: { 360: 618, 840: 2466, 1280: 2460 },
  },
  "no-results": {
    light: { 360: 316, 840: 3106, 1280: 3100 },
    dark: { 360: 291, 840: 2139, 1280: 2130 },
  },
  "search-error": {
    light: { 360: 24777, 840: 31580, 1280: 32280 },
    dark: { 360: 24908, 840: 30630, 1280: 31323 },
  },
};
// Regions that must match the specimen exactly (at most the noise floor): the component's own text, not the chips.
const EXACT: Record<Family, string[]> = {
  "open-empty": ["input-left", "headings", "rows", "chip"],
  "typing-packages": ["input-left", "chip"],
  "loading-packages": ["input-left", "skeleton", "chip"],
  "no-results": ["input-left", "empty", "chip"],
  "search-error": ["input-left", "headings", "rows"],
};
const HEIGHT_DELTA: Record<Family, number> = {
  "open-empty": 0,
  "typing-packages": 0,
  "loading-packages": 0,
  "no-results": 0,
  "search-error": 2,
};

test.describe("command-palette visual (specimen stages)", () => {
  for (const family of FAMILIES) {
    for (const theme of THEMES) {
      for (const width of WIDTHS) {
        test(`${family} [${theme}, ${width}px]`, async ({
          browser,
        }, testInfo) => {
          await captureSpecimen(browser, theme, width);
          const context = await browser.newContext({
            ...testInfo.project.use,
            viewport: { width: width + 64, height: 900 },
          });
          const page = await context.newPage();
          try {
            const m = await measure(page, family, theme, width);
            const line = `${family} ${theme} ${width}: ${m.total} px differ (ceiling ${CEILING[family][theme][width]}), masked ${m.masked}, bands ${JSON.stringify(m.bands)}, size ${m.size.join("x")} vs ${m.reference.join("x")}`;
            testInfo.annotations.push({ type: "visual", description: line });
            console.log(`VISUAL ${line}`);
            expect(m.size[0], "width").toBe(m.reference[0]);
            expect(m.size[1] - m.reference[1], "height delta").toBe(
              HEIGHT_DELTA[family],
            );
            expect(m.total, line).toBeLessThanOrEqual(
              CEILING[family][theme][width]!,
            );
            for (const band of EXACT[family]) {
              expect(
                m.bands[band] ?? 0,
                `${family} ${theme} ${width}: ${band} must match the specimen (line ${line})`,
              ).toBeLessThanOrEqual(NOISE_FLOOR_PIXELS);
            }
          } finally {
            await context.close();
          }
        });
      }
    }
  }
});

void chromium;
void CHROMIUM_ARGS;
void NOISE_FLOOR_PIXELS;
void openState;
