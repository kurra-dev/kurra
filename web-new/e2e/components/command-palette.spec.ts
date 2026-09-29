import { execFileSync } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import type { AddressInfo } from "node:net";
import path from "node:path";

import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Browser, type Page } from "@playwright/test";
import pixelmatch from "pixelmatch";
import { PNG } from "pngjs";

import { CONTEXT_OPTIONS, SCREENSHOT_OPTIONS } from "../support/chromium";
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

// ---------------------------------------------------------------------------------------------------------------
// Browser cases (P1 to P12): the real CommandPalette mounted through the overlay stack in the `live` state.
// ---------------------------------------------------------------------------------------------------------------
const panel = (page: Page) => page.locator('[data-slot="command-palette"]');
const box = (page: Page) =>
  page.locator('[data-slot="command-palette-input"] input');
const optionsOf = (page: Page) => page.getByRole("option");

async function openLive(
  page: Page,
  {
    viewport = { width: 1000, height: 800 },
    theme = "light" as Theme,
    stateId = "live",
    short = false,
  } = {},
) {
  await page.setViewportSize(viewport);
  await openState(page, { slug: SLUG, stateId, theme, width: 840 });
  if (short) {
    // The shell writes data-short on the overlay root (R-23); the harness has no shell.
    await page.evaluate(() =>
      document
        .querySelector("[data-overlay-root]")!
        .setAttribute("data-short", ""),
    );
  }
  await page.getByRole("button", { name: "Open command palette" }).click();
  await expect(panel(page)).toBeVisible();
  await page.waitForFunction(
    () =>
      getComputedStyle(document.querySelector('[data-slot="command-palette"]')!)
        .opacity === "1",
  );
  await expect(box(page)).toBeFocused();
}

const rectOf = (page: Page, selector: string) =>
  page
    .locator(selector)
    .first()
    .evaluate((el) => {
      const r = el.getBoundingClientRect();
      return {
        x: r.x,
        y: r.y,
        w: r.width,
        h: r.height,
        b: r.bottom,
        r: r.right,
      };
    });

test.describe("command-palette browser behavior", () => {
  test("P1 CMD-04 [viewport]: a 640px panel at 15dvh from 480 wide, a full-width sheet with a 56px input under 480, no horizontal scroll", async ({
    page,
  }) => {
    // 1366x600: the full 640px panel, top at 15dvh (90px).
    await openLive(page, { viewport: { width: 1366, height: 600 } });
    let r = await rectOf(page, '[data-slot="command-palette"]');
    expect(r.w).toBe(640);
    expect(r.y).toBeCloseTo(90, 0);
    expect(r.x + r.w / 2).toBeCloseTo(683, 0);
    await page.keyboard.press("Escape");
    await expect(panel(page)).toHaveCount(0);

    // 480: centered, 100% minus 32px; 479: a sheet flush with the top and both sides.
    await page.setViewportSize({ width: 480, height: 800 });
    await page.getByRole("button", { name: "Open command palette" }).click();
    await expect(panel(page)).toBeVisible();
    r = await rectOf(page, '[data-slot="command-palette"]');
    expect(r.w).toBe(448);
    expect(r.x).toBe(16);
    expect(r.y).toBeGreaterThanOrEqual(48);
    expect(
      await page.evaluate(
        () =>
          getComputedStyle(
            document.querySelector('[data-slot="command-palette"]')!,
          ).borderTopLeftRadius,
      ),
    ).toBe("12px");
    await page.keyboard.press("Escape");
    await expect(panel(page)).toHaveCount(0);

    for (const viewport of [
      { width: 479, height: 800 },
      { width: 390, height: 844 },
      { width: 320, height: 568 },
    ]) {
      await page.setViewportSize(viewport);
      await page.getByRole("button", { name: "Open command palette" }).click();
      await expect(panel(page)).toBeVisible();
      await page.waitForFunction(
        () =>
          getComputedStyle(
            document.querySelector('[data-slot="command-palette"]')!,
          ).opacity === "1",
      );
      r = await rectOf(page, '[data-slot="command-palette"]');
      expect(r.x, `${viewport.width}: flush left`).toBe(0);
      expect(r.w, `${viewport.width}: full width`).toBe(viewport.width);
      expect(r.y, `${viewport.width}: flush top`).toBe(0);
      const cs = await panel(page).evaluate((el) => {
        const s = getComputedStyle(el);
        return {
          top: s.borderTopLeftRadius,
          bottom: s.borderBottomLeftRadius,
          borderTop: s.borderTopWidth,
        };
      });
      expect(cs).toEqual({ top: "0px", bottom: "12px", borderTop: "0px" });
      const input = await rectOf(page, '[data-slot="command-palette-input"]');
      expect(
        input.h,
        "sheet input row (specimen 56px; contract 44px, see HANDOFFS)",
      ).toBe(56);
      expect(
        await page.evaluate(() => {
          const root = document.querySelector("[data-overlay-root]")!;
          const p = document.querySelector('[data-slot="command-palette"]')!;
          const list = document.querySelector(
            '[data-slot="command-palette-list"]',
          )!.parentElement!;
          return (
            root.scrollWidth <= root.clientWidth &&
            p.scrollWidth <= p.clientWidth &&
            list.scrollWidth <= list.clientWidth
          );
        }),
      ).toBe(true);
      await page.keyboard.press("Escape");
      await expect(panel(page)).toHaveCount(0);
    }

    // 844x390 (a phone on its side): wider than 480, so the centered panel; it stays inside the viewport and the list scrolls.
    await page.setViewportSize({ width: 844, height: 390 });
    await page.getByRole("button", { name: "Open command palette" }).click();
    await expect(panel(page)).toBeVisible();
    r = await rectOf(page, '[data-slot="command-palette"]');
    expect(r.y).toBeGreaterThanOrEqual(48);
    expect(r.b).toBeLessThanOrEqual(390);
    const scroller = await page
      .locator('[data-slot="command-palette-list"]')
      .evaluate((el) => {
        const s = el.parentElement!;
        return {
          client: s.clientHeight,
          scroll: s.scrollHeight,
          overflow: getComputedStyle(s).overflowY,
        };
      });
    expect(scroller.overflow).toBe("auto");
    expect(scroller.scroll).toBeGreaterThan(scroller.client);
    await page.keyboard.press("Escape");
    await expect(panel(page)).toHaveCount(0);

    // Short sheet (data-short, under 500px tall and under 480 wide): the panel fills the height, the list scrolls.
    await page.setViewportSize({ width: 390, height: 400 });
    await page.evaluate(() =>
      document
        .querySelector("[data-overlay-root]")!
        .setAttribute("data-short", ""),
    );
    await page.getByRole("button", { name: "Open command palette" }).click();
    await expect(panel(page)).toBeVisible();
    r = await rectOf(page, '[data-slot="command-palette"]');
    expect(r.y).toBe(0);
    expect(r.h).toBe(400);
    expect(
      await page.evaluate(
        () =>
          getComputedStyle(
            document.querySelector('[data-slot="command-palette"]')!,
          ).borderBottomLeftRadius,
      ),
    ).toBe("0px");
    const short = await page
      .locator('[data-slot="command-palette-list"]')
      .evaluate((el) => {
        const s = el.parentElement!;
        return { client: s.clientHeight, scroll: s.scrollHeight };
      });
    expect(short.scroll).toBeGreaterThan(short.client);
    expect(
      await page.evaluate(() => {
        const root = document.querySelector("[data-overlay-root]")!;
        const p = document.querySelector('[data-slot="command-palette"]')!;
        const list = document.querySelector(
          '[data-slot="command-palette-list"]',
        )!.parentElement!;
        return (
          root.scrollWidth <= root.clientWidth &&
          p.scrollWidth <= p.clientWidth &&
          list.scrollWidth <= list.clientWidth
        );
      }),
    ).toBe(true);
  });

  test("P2 CMD-04 [visual]: the scrim and panel sit above the content, below toasts and tooltips, portaled to the document root", async ({
    page,
  }) => {
    await openLive(page);
    const layers = await page.evaluate(() => {
      const root = getComputedStyle(document.documentElement);
      const num = (name: string) => Number(root.getPropertyValue(name));
      const p = document.querySelector('[data-slot="command-palette"]')!;
      const scrim = document.querySelector(
        '[data-slot="overlay-stack-scrim"]',
      )!;
      const button = [...document.querySelectorAll("button")].find(
        (b) => b.textContent === "Open command palette",
      )!;
      const br = button.getBoundingClientRect();
      const hit = document.elementFromPoint(
        br.x + br.width / 2,
        br.y + br.height / 2,
      );
      return {
        panelZ: Number(getComputedStyle(p).zIndex),
        scrimZ: Number(getComputedStyle(scrim).zIndex),
        dialog: num("--z-dialog"),
        scrimToken: num("--z-scrim"),
        toast: num("--z-toast"),
        tooltip: num("--z-tooltip"),
        hitSlot: hit?.getAttribute("data-slot") ?? hit?.tagName,
        parentIsRoot:
          p.closest("[data-overlay-root]")?.parentElement === document.body,
      };
    });
    expect(layers.panelZ).toBe(layers.dialog);
    expect(layers.scrimZ).toBe(layers.scrimToken);
    expect(layers.scrimZ).toBeLessThan(layers.panelZ);
    expect(layers.panelZ).toBeLessThan(layers.toast);
    expect(layers.toast).toBeLessThan(layers.tooltip);
    expect(layers.hitSlot).toBe("overlay-stack-scrim");
    expect(layers.parentIsRoot).toBe(true);
  });

  test("P3 CMD state tables [visual]: every row is 36px on a fine pointer, in every state", async ({
    page,
  }) => {
    await openLive(page);
    await box(page).fill("up");
    await expect(optionsOf(page).first()).toBeVisible();
    for (const h of await optionsOf(page).evaluateAll((els) =>
      els.map((e) => e.getBoundingClientRect().height),
    )) {
      expect(h).toBe(36);
    }
    await box(page).fill("");
    await page.keyboard.press("End");
    const unavailable = page.getByRole("option", { name: /Invite member/ });
    expect((await unavailable.boundingBox())!.height).toBe(36);
    // The skeleton rows are 36px too (G-83), so nothing moves when results replace them.
    await box(page).fill("lodash");
    await expect(page.locator('[data-slot="skeleton"]').first()).toBeVisible({
      timeout: 3000,
    });
    const skeletonRows = await page
      .locator('[data-slot="skeleton"]')
      .evaluateAll((els) =>
        els.map((e) => e.parentElement!.getBoundingClientRect().height),
      );
    expect(skeletonRows.length).toBeGreaterThan(0);
    for (const h of skeletonRows) expect(h).toBe(36);
    await expect(page.getByRole("option", { name: /lodash-es/ })).toBeVisible();
  });

  test("P4 CMD-08 [visual]: package rows show mono name and version, the verdict pill, an ecosystem glyph and the Tenant chip", async ({
    page,
  }) => {
    await openLive(page);
    await box(page).fill("lod");
    const row = page.getByRole("option", { name: /lodash-es/ });
    await expect(row).toBeVisible();
    const info = await row.evaluate((el) => {
      const label = el.querySelector('[data-slot="command-palette-package"]')!;
      const pill = el.querySelector('[data-slot="verdict-pill"]')!;
      const tile = el.querySelector('[data-slot="ecosystem-tile"]')!;
      return {
        font: getComputedStyle(label).fontFamily,
        pill: pill.textContent,
        tile: tile.getAttribute("aria-label"),
        glyph: !!tile.querySelector("svg"),
        h: el.getBoundingClientRect().height,
        pillInside:
          el.getBoundingClientRect().right >=
          pill.getBoundingClientRect().right,
      };
    });
    expect(info.font.toLowerCase()).toContain("mono");
    expect(info.pill).toBe("Allowed");
    expect(info.tile).toBe("npm");
    expect(info.glyph).toBe(true);
    expect(info.h).toBe(36);
    expect(info.pillInside).toBe(true);
    await expect(
      page.locator('[data-slot="command-palette-footer"]'),
    ).toContainText("platform-team");
    await expect(
      page
        .getByRole("option", { name: /lodash 4/ })
        .locator('[data-slot="verdict-pill"]'),
    ).toHaveText("Quarantined");
  });

  test("P4 CMD-08 G-41 [visual]: a package name that does not fit is cut at the end and carries its full text as a title; one that fits carries none", async ({
    page,
  }) => {
    await openLive(page, { viewport: { width: 390, height: 844 } });
    await box(page).fill("lod");
    const long = page.getByRole("option", { name: /sirupsen/ });
    await expect(long).toBeVisible();
    const label = long.locator('[data-slot="command-palette-package"]');
    expect(await label.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(
      true,
    );
    await expect(label).toHaveAttribute(
      "title",
      "github.com/sirupsen/logrus v1.9.3",
    );
    const short = page
      .getByRole("option", { name: /lodash-es/ })
      .locator('[data-slot="command-palette-package"]');
    expect(await short.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(
      false,
    );
    await expect(short).not.toHaveAttribute("title", /.*/);
  });

  test("P5 G-21 [viewport]: a coarse pointer gets 52px rows (tokens win over the contract's 44px) and no key hints", async ({
    browser,
  }) => {
    const context = await browser.newContext({
      hasTouch: true,
      viewport: { width: 390, height: 844 },
      ...CONTEXT_OPTIONS,
    });
    const page = await context.newPage();
    try {
      await openLive(page, { viewport: { width: 390, height: 844 } });
      const heights = await optionsOf(page).evaluateAll((els) =>
        els.map((e) => e.getBoundingClientRect().height),
      );
      expect(heights.length).toBeGreaterThan(5);
      for (const h of heights) expect(h).toBe(52);
      await expect(
        page.locator('[data-slot="command-palette-footer"] > span').first(),
      ).toBeHidden();
      await expect(
        page
          .getByRole("option", { name: /^Registry/ })
          .locator('[data-slot="kbd"]'),
      ).toBeHidden();
    } finally {
      await context.close();
    }
  });

  test("P6 G-27 [keyboard]: real focus shows the input ring; the active row is fill and edge with no second ring", async ({
    page,
  }) => {
    await openLive(page);
    await page.keyboard.press("Tab");
    await page.keyboard.press("Shift+Tab");
    await expect(box(page)).toBeFocused();
    const ring = await box(page).evaluate((el) => {
      const s = getComputedStyle(el);
      return {
        style: s.outlineStyle,
        width: parseFloat(s.outlineWidth),
        color: s.outlineColor,
      };
    });
    expect(ring.style).toBe("solid");
    expect(ring.width).toBeGreaterThanOrEqual(2);
    const row = await page
      .locator('[data-slot="command-palette-item"][aria-selected="true"]')
      .evaluate((el) => {
        const s = getComputedStyle(el);
        const root = getComputedStyle(document.documentElement);
        return {
          outline: s.outlineStyle,
          edge: s.borderLeftWidth,
          edgeColor: s.borderLeftColor,
          fill: s.backgroundColor,
          brand: root.getPropertyValue("--brand").trim(),
        };
      });
    expect(row.outline).toBe("none");
    expect(row.edge).toBe("2px");
    expect(row.fill).not.toBe("rgba(0, 0, 0, 0)");
    // The edge is --brand (compare through a probe element painted with the token).
    const brand = await page.evaluate(() => {
      const probe = document.createElement("i");
      probe.style.color = "var(--brand)";
      document.body.append(probe);
      const c = getComputedStyle(probe).color;
      probe.remove();
      return c;
    });
    expect(row.edgeColor).toBe(brand);
  });

  test("P7 G-07 G-08 [visual]: prefers-contrast more and forced colors keep an outline on the active row and the match underline", async ({
    page,
  }) => {
    await openLive(page);
    await box(page).fill("up");
    const active = page.locator(
      '[data-slot="command-palette-item"][aria-selected="true"]',
    );
    await expect(active).toBeVisible();
    await page.emulateMedia({ contrast: "more" });
    const more = await active.evaluate((el) => {
      const s = getComputedStyle(el);
      return { style: s.outlineStyle, width: parseFloat(s.outlineWidth) };
    });
    expect(more.style).toBe("solid");
    expect(more.width).toBe(1);
    await page.emulateMedia({
      contrast: "no-preference",
      forcedColors: "active",
    });
    const forced = await active.evaluate((el) => {
      const s = getComputedStyle(el);
      return { style: s.outlineStyle, width: parseFloat(s.outlineWidth) };
    });
    expect(forced.style).toBe("solid");
    expect(forced.width).toBeGreaterThanOrEqual(2);
    const mark = await page
      .locator('[data-slot="command-palette-match"]')
      .first()
      .evaluate((el) => getComputedStyle(el).textDecorationLine);
    expect(mark).toContain("underline");
    await page.emulateMedia({ forcedColors: "none" });
    expect(
      await page
        .locator('[data-slot="command-palette-match"]')
        .first()
        .evaluate((el) => getComputedStyle(el).textDecorationLine),
    ).toContain("underline");
  });

  test("P8 G-32 [visual]: reduced motion has no rise and 0ms; otherwise the panel fades and rises over the slow duration", async ({
    browser,
  }) => {
    const reduced = await browser.newContext({
      ...CONTEXT_OPTIONS,
      reducedMotion: "reduce",
      viewport: { width: 1000, height: 800 },
    });
    const calm = await browser.newContext({
      ...CONTEXT_OPTIONS,
      reducedMotion: "no-preference",
      viewport: { width: 1000, height: 800 },
    });
    try {
      const a = await reduced.newPage();
      await openLive(a);
      const off = await panel(a).evaluate((el) => {
        const s = getComputedStyle(el);
        return { duration: s.transitionDuration, translate: s.translate };
      });
      expect(off.duration.split(",").every((d) => parseFloat(d) === 0)).toBe(
        true,
      );
      expect(off.translate).toBe("none");

      const b = await calm.newPage();
      await b.setViewportSize({ width: 1000, height: 800 });
      await openState(b, {
        slug: SLUG,
        stateId: "live",
        theme: "light",
        width: 840,
      });
      await b.getByRole("button", { name: "Open command palette" }).click();
      await expect(panel(b)).toBeVisible();
      const on = await panel(b).evaluate(
        (el) => getComputedStyle(el).transitionDuration,
      );
      expect(on.split(",").some((d) => parseFloat(d) > 0)).toBe(true);
    } finally {
      await reduced.close();
      await calm.close();
    }
  });

  test("P9 G-82 [viewport]: with the virtual keyboard up (a short visual viewport) the input and the first result stay visible", async ({
    page,
  }) => {
    await openLive(page, { viewport: { width: 390, height: 844 } });
    await page.setViewportSize({ width: 390, height: 360 });
    await page.evaluate(() =>
      document
        .querySelector("[data-overlay-root]")!
        .setAttribute("data-short", ""),
    );
    await expect(box(page)).toBeFocused();
    const inputBox = (await box(page).boundingBox())!;
    const firstOption = (await optionsOf(page).first().boundingBox())!;
    expect(inputBox.y).toBeGreaterThanOrEqual(0);
    expect(inputBox.y + inputBox.height).toBeLessThanOrEqual(360);
    expect(firstOption.y + firstOption.height).toBeLessThanOrEqual(360);
    // The same at a centered width.
    await page.setViewportSize({ width: 1000, height: 300 });
    const centered = (await optionsOf(page).first().boundingBox())!;
    expect(centered.y + centered.height).toBeLessThanOrEqual(300);
    expect((await box(page).boundingBox())!.y).toBeGreaterThanOrEqual(0);
  });

  test("P10 CMD-02 [axe]: no violations in the live palette (both themes; empty, typing, unavailable, loading, error) and in the static states", async ({
    page,
  }) => {
    for (const theme of THEMES) {
      await openLive(page, { theme });
      const scan = async (label: string) => {
        const results = await new AxeBuilder({ page })
          .include('[data-slot="command-palette"]')
          .analyze();
        expect(
          results.violations.map(
            (v) =>
              `${v.id}: ${v.nodes.map((n) => `${`${n.target.join(" ")} ${n.html.slice(0, 200)} ${n.any.map((a) => a.message + JSON.stringify(a.relatedNodes?.map((r) => r.html.slice(0, 100)))).join("; ")}`} ${n.html.slice(0, 160)} ${n.any.map((a) => a.message).join("; ")}`).join(" | ")}`,
          ),
          `${theme} ${label}`,
        ).toEqual([]);
      };
      await scan("empty");
      await page.keyboard.press("End");
      await scan("unavailable active");
      await box(page).fill("lodash");
      await expect(page.locator('[data-slot="skeleton"]').first()).toBeVisible({
        timeout: 3000,
      });
      await scan("loading");
      await expect(
        page.getByRole("option", { name: /lodash-es/ }),
      ).toBeVisible();
      await scan("typing with packages");
      await box(page).fill("q");
      await expect(
        page.locator('[data-slot="command-palette-empty"]'),
      ).toBeVisible();
      await scan("no results");
      await page.keyboard.press("Escape");
      await openState(page, {
        slug: SLUG,
        stateId: "live-failing",
        theme,
        width: 840,
      });
      await page.getByRole("button", { name: "Open command palette" }).click();
      await box(page).fill("lod");
      await expect(
        page.locator('[data-slot="command-palette-error"]'),
      ).toBeVisible();
      await scan("error");
      for (const family of FAMILIES) {
        await openState(page, {
          slug: SLUG,
          stateId: family,
          theme,
          width: 840,
        });
        const results = await new AxeBuilder({ page })
          .include('[data-frame="stage"]')
          .analyze();
        expect(
          results.violations.map(
            (v) =>
              `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(" | ")}`,
          ),
          `${theme} ${family}`,
        ).toEqual([]);
      }
    }
  });

  test("P11 CMD-04 [contrast]: the token pairs of section 5.3 meet their ratios in light and dark", async ({
    page,
  }) => {
    const expected: Record<Theme, Record<string, number>> = {
      light: {
        label: 17.92,
        active: 15.59,
        hint: 6.07,
        group: 5.79,
        match: 12.9,
      },
      dark: { label: 14.16, active: 11.25, hint: 5.26, group: 6.02, match: 7 },
    };
    for (const theme of THEMES) {
      await openLive(page, { theme });
      await box(page).fill("up");
      await expect(
        page.locator('[data-slot="command-palette-match"]').first(),
      ).toBeVisible();
      const ratios = await page.evaluate(() => {
        const rgb = (c: string) =>
          (c.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
        const lum = ([r, g, b]: number[]) => {
          const f = (v: number) => {
            const s = v / 255;
            return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
          };
          return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
        };
        const ratio = (fg: string, bg: string) => {
          const [a, b] = [lum(rgb(fg)), lum(rgb(bg))];
          return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
        };
        const panelBg = getComputedStyle(
          document.querySelector('[data-slot="command-palette"]')!,
        ).backgroundColor;
        const active = document.querySelector(
          '[data-slot="command-palette-item"][aria-selected="true"]',
        )!;
        const idle = [
          ...document.querySelectorAll('[data-slot="command-palette-item"]'),
        ].find((el) => el.getAttribute("aria-selected") === "false")!;
        const color = (el: Element | null) => getComputedStyle(el!).color;
        const activeBg = getComputedStyle(active).backgroundColor;
        const mark = document.querySelector(
          '[data-slot="command-palette-match"]',
        )!;
        return {
          label: ratio(color(idle.children[1]!), panelBg),
          active: ratio(color(active.children[1]!), activeBg),
          hint: ratio(color(active.children[2]!), activeBg),
          group: ratio(
            color(document.querySelector("[cmdk-group-heading]")),
            panelBg,
          ),
          match: ratio(color(mark), getComputedStyle(mark).backgroundColor),
        };
      });
      for (const [pair, want] of Object.entries(expected[theme])) {
        const got = ratios[pair as keyof typeof ratios];
        if (pair === "match" && theme === "dark")
          expect(got, `${theme} ${pair}`).toBeGreaterThanOrEqual(want);
        else
          expect(got, `${theme} ${pair}`).toBeGreaterThanOrEqual(want - 0.05);
      }
      console.log(`CONTRAST ${theme} ${JSON.stringify(ratios)}`);
    }
  });

  test("P12 CMD-04 [lint]: kurra/no-numeric-z, no-raw-color and no-viewport-breakpoint are clean on the component", async () => {
    const out = execFileSync(
      "npx",
      [
        "eslint",
        "--max-warnings=0",
        "-f",
        "json",
        "src/components/command-palette",
      ],
      { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] },
    );
    const report = JSON.parse(out) as {
      messages: { ruleId: string | null }[];
    }[];
    const hits = report
      .flatMap((f) => f.messages)
      .filter((m) =>
        /kurra\/(no-numeric-z|no-raw-color|no-viewport-breakpoint)/.test(
          m.ruleId ?? "",
        ),
      );
    expect(hits).toEqual([]);
  });

  test("CMD-01 [keyboard]: Ctrl or Cmd K opens the palette from the page and from an editable field; Escape closes; focus returns to the trigger", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1000, height: 800 });
    await openState(page, {
      slug: SLUG,
      stateId: "live",
      theme: "light",
      width: 840,
    });
    const trigger = page.getByRole("button", { name: "Open command palette" });
    await expect(trigger).toHaveAttribute(
      "aria-keyshortcuts",
      "Control+K Meta+K",
    );
    await trigger.focus();
    await page.keyboard.press("Control+k");
    await expect(panel(page)).toBeVisible();
    await expect(box(page)).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(panel(page)).toHaveCount(0);
    await expect(trigger).toBeFocused();
    await page.keyboard.press("Meta+k");
    await expect(panel(page)).toBeVisible();
    // A run reports the selection and closes.
    await page
      .getByRole("group", { name: "Recent" })
      .getByRole("option", { name: /^Governance/ })
      .click();
    await expect(
      page.getByText(
        "selected destination governance /compliance/governance tab false",
      ),
    ).toBeVisible();
    await expect(panel(page)).toHaveCount(0);
  });
});
