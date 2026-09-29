import fs from "node:fs";
import path from "node:path";

import { expect, test, type Locator, type Page } from "@playwright/test";
import pixelmatch from "pixelmatch";
import { PNG } from "pngjs";

import { CONTEXT_OPTIONS, SCREENSHOT_OPTIONS } from "../support/chromium";
import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { outPaths, VISUAL_DIR } from "../support/manifest";
import {
  expectNoAxeViolations,
  PIXEL_THRESHOLD,
  visualSuite,
} from "../support/visual";

const SLUG = "log-viewer";
const SPECIMEN = path.join(VISUAL_DIR, "ds", "dist", "component-spec.html");
const FONTS = [
  ["geist", ["400", "500", "600"]],
  ["geist-mono", ["400", "500"]],
] as const;

// Whole state against the specimen cell (toolbar and chip are known spec defects, see the state), light and dark.
visualSuite(SLUG);

// The pieces of the specimen state that the real components must match exactly, compared box by box with
// pixelmatch at the strict threshold, anti-aliased pixels counted, and zero allowed differing pixels outside
// the glyph mask: the dark viewport rows, the status line and the "N new lines" chip.
type Piece = {
  id: string;
  ref: string;
  state: string;
  ours: string;
  /** CSS to hide parts of the specimen box (the sticky chip sits inside the viewport). */
  refHide?: string;
};
const PIECES: Piece[] = [
  {
    id: "viewport",
    ref: ".x-log-viewer-vp[role=log]",
    state: "selected",
    ours: '[data-slot="log-viewer-viewport"]',
    refHide: ".x-log-viewer-newwrap{display:none!important}",
  },
  {
    id: "status",
    ref: ".x-log-viewer-st",
    state: "selected",
    ours: '[data-slot="log-viewer-status"]',
  },
  {
    id: "chip",
    ref: ".x-log-viewer-new",
    state: "live-paused",
    ours: '[data-slot="log-viewer-new-lines"] button',
  },
];

const fontCss = () =>
  FONTS.flatMap(([pkg, weights]) =>
    weights.map((w) =>
      fs
        .readFileSync(
          path.resolve("node_modules", "@fontsource", pkg, `${w}.css`),
          "utf8",
        )
        .replaceAll("url(./files/", `url(/__fonts__/${pkg}/files/`),
    ),
  ).join("\n");

const SETUP_CSS = `
.hero,.ctl,.layout{display:none!important}
#ref-root{margin:0;padding:0;width:max-content}
#ref-root .cmp{padding:0!important;border:0!important;gap:0!important}
#ref-root .cmp-h,#ref-root .viol,#ref-root .top-rules{display:none!important}
#ref-root .stage-wrap{max-width:none!important;flex:none}
#ref-root .stage{transform:none!important}
`;

async function openSpecimen(page: Page, width: number, theme: string) {
  await page.route("http://spec.local/**", async (route) => {
    const url = new URL(route.request().url());
    // The specimen has no doctype (quirks mode); its CSS is written for standards mode, so compare in that.
    if (url.pathname === "/component-spec.html")
      return route.fulfill({
        body: `<!doctype html>${fs.readFileSync(SPECIMEN, "utf8")}`,
        contentType: "text/html; charset=utf-8",
      });
    const m = /^\/__fonts__\/([^/]+)\/files\/([^/]+)$/.exec(url.pathname);
    if (m?.[1] && m[2])
      return route.fulfill({
        path: path.resolve("node_modules", "@fontsource", m[1], "files", m[2]),
        contentType: "font/woff2",
      });
    return route.abort();
  });
  await page.route(/fonts\.(googleapis|gstatic)\.com/, (r) => r.abort());
  await page.addInitScript(
    ({ w }) =>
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
      ),
    { w: width },
  );
  await page.goto("http://spec.local/component-spec.html");
  await page.addStyleTag({ content: fontCss() });
  await page.evaluate(
    ({ css, w, t }) => {
      const st = document.createElement("style");
      st.textContent = css;
      document.head.appendChild(st);
      const root = document.createElement("div");
      root.id = "ref-root";
      document.body.appendChild(root);
      const art = document.getElementById("c-log-viewer")!;
      root.appendChild(art);
      art
        .querySelectorAll<HTMLElement>(".stage-wrap")
        .forEach((wrap) => (wrap.style.width = `${w + 2}px`));
      window.dispatchEvent(new Event("resize"));
      document.documentElement.setAttribute("data-theme", t);
      document.body.setAttribute("data-density", "comfortable");
    },
    { css: SETUP_CSS, w: width, t: theme },
  );
  await page.evaluate(async () => {
    await document.fonts.ready;
    await new Promise<void>((r) =>
      requestAnimationFrame(() => requestAnimationFrame(() => r())),
    );
  });
}

type Rect = { x: number; y: number; w: number; h: number };
function paint(img: PNG, boxes: Rect[]): number {
  const covered = new Set<number>();
  for (const r of boxes)
    for (
      let y = Math.max(0, Math.floor(r.y));
      y < Math.min(img.height, Math.ceil(r.y + r.h));
      y++
    )
      for (
        let x = Math.max(0, Math.floor(r.x));
        x < Math.min(img.width, Math.ceil(r.x + r.w));
        x++
      ) {
        const i = (y * img.width + x) * 4;
        covered.add(y * img.width + x);
        img.data[i] = 255;
        img.data[i + 1] = 0;
        img.data[i + 2] = 255;
        img.data[i + 3] = 255;
      }
  return covered.size;
}
const rects = (loc: Locator, sel: string) =>
  loc.evaluate((el, s) => {
    const b = el.getBoundingClientRect();
    return [...el.querySelectorAll(s)].map((g) => {
      const r = g.getBoundingClientRect();
      return { x: r.left - b.left, y: r.top - b.top, w: r.width, h: r.height };
    });
  }, sel);

const ourUrl = (
  state: string,
  theme: string,
  width: number,
  cw?: number,
  extra: Record<string, string> = {},
) =>
  `/?${new URLSearchParams({
    c: SLUG,
    s: state,
    theme,
    w: String(width),
    density: "comfortable",
    pointer: "fine",
    ...(cw ? { cw: String(cw) } : {}),
    ...extra,
  })}`;

for (const theme of ["light", "dark"] as const) {
  for (const width of [360, 840, 1280]) {
    test(`pixel match vs specimen for the viewport, status line and chip, 0 differing px [${theme}, ${width}px]`, async ({
      browser,
    }, testInfo) => {
      test.setTimeout(240_000);
      const ctx = await browser.newContext({
        ...CONTEXT_OPTIONS,
        viewport: { width: 1600, height: 1000 },
      });
      const spec = await ctx.newPage();
      await openSpecimen(spec, width, theme);
      const ours = await ctx.newPage();
      await ours.setViewportSize({ width: 1600, height: 1000 });
      const failures: string[] = [];
      const lines: string[] = [];
      const cell = spec.locator("#c-log-viewer .x-data2-wide").first();
      const cellBox = (await cell.boundingBox())!;
      const cw = Number(cellBox.width.toFixed(3));
      for (const p of PIECES) {
        await spec.evaluate((css) => {
          document.getElementById("piece-hide")?.remove();
          const st = document.createElement("style");
          st.id = "piece-hide";
          st.textContent = css;
          document.head.appendChild(st);
        }, p.refHide ?? "");
        const target = spec.locator(`#c-log-viewer ${p.ref}`).first();
        await target.scrollIntoViewIfNeeded();
        const refBuf = await target.screenshot(SCREENSHOT_OPTIONS);
        await ours.goto(ourUrl(p.state, theme, width, cw));
        await ours.waitForFunction(() => window.__KURRA_READY__ === true);
        await ours.evaluate(() => document.fonts.ready);
        const mine = ours.locator(p.ours).first();
        await expect(mine).toBeVisible();
        const actBuf = await mine.screenshot(SCREENSHOT_OPTIONS);
        const glyphs = await rects(mine, "svg.lucide");
        const specGlyphs = await rects(target, "svg");
        const out = outPaths(SLUG, `piece-${p.id}`, theme, width);
        fs.mkdirSync(path.dirname(out.actual), { recursive: true });
        fs.writeFileSync(out.actual, actBuf);
        fs.writeFileSync(out.reference, refBuf);
        const ref = PNG.sync.read(refBuf);
        const act = PNG.sync.read(actBuf);
        if (ref.width !== act.width || ref.height !== act.height) {
          failures.push(
            `${p.id}: size ${act.width}x${act.height} vs specimen ${ref.width}x${ref.height}`,
          );
          continue;
        }
        const raw = pixelmatch(
          ref.data,
          act.data,
          undefined,
          ref.width,
          ref.height,
          { threshold: PIXEL_THRESHOLD, includeAA: true },
        );
        paint(ref, [...glyphs, ...specGlyphs]);
        const masked = paint(act, [...glyphs, ...specGlyphs]);
        const diff = new PNG({ width: ref.width, height: ref.height });
        const n = pixelmatch(
          ref.data,
          act.data,
          diff.data,
          ref.width,
          ref.height,
          { threshold: PIXEL_THRESHOLD, includeAA: true },
        );
        fs.writeFileSync(out.diff, PNG.sync.write(diff));
        fs.writeFileSync(
          out.json,
          JSON.stringify(
            { diffPixels: n, maskedPixels: masked, rawDiffPixels: raw },
            null,
            2,
          ),
        );
        lines.push(`${p.id}: ${n}px (masked ${masked}, raw ${raw})`);
        if (n > 0) failures.push(`${p.id}: ${n} differing px`);
      }
      testInfo.annotations.push({
        type: "visual",
        description: lines.join("; "),
      });
      await ctx.close();
      expect(failures, failures.join("\n")).toEqual([]);
    });
  }
}

// Browser cases for the Playwright rows a specimen screenshot cannot show.
const open = async (
  page: Page,
  stateId: string,
  {
    vp = 1200,
    theme = "light",
    h,
  }: { vp?: number; theme?: string; h?: number } = {},
) => {
  await page.goto(
    ourUrl(stateId, theme, vp + 32, vp, h ? { h: String(h) } : {}),
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
};
const root = (page: Page) => page.locator('[data-slot="log-viewer"]');
const viewport = (page: Page) =>
  page.locator('[data-slot="log-viewer-viewport"]');
const frames = (page: Page) =>
  page.evaluate(
    () =>
      new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))),
  );
const setRootWidth = async (page: Page, px: number) => {
  await root(page).evaluate((el, w) => (el.style.width = `${w}px`), px);
  await frames(page);
};

test.describe("log-viewer browser cases", () => {
  test("P1 LOG-04 [viewport]: gutter format and toolbar tiers at 359, 360, 479, 480, 719, 720; the page never scrolls sideways", async ({
    page,
  }) => {
    await open(page, "selected");
    for (const w of [359, 360, 479, 480, 719, 720]) {
      await setRootWidth(page, w);
      const ms = page
        .locator('[data-slot="log-viewer-row"]')
        .first()
        .locator("> span")
        .first()
        .locator("> span");
      const full = await ms.isVisible();
      // under 480 the gutter is HH:MM:SS (contract; the specimen query is inclusive, see the handoff notes)
      expect(full, `${w} milliseconds`).toBe(w >= 480);
      const follow = page.getByRole("button", { name: "Follow" }).first();
      expect(await follow.isVisible(), `${w} Follow inline`).toBe(w >= 480);
      expect(
        await page.getByRole("button", { name: "More actions" }).isVisible(),
        `${w} overflow`,
      ).toBe(w < 480);
      const doc = await page.evaluate(() => ({
        scroll: document.documentElement.scrollWidth,
        win: window.innerWidth,
      }));
      expect(doc.scroll, `${w} page`).toBeLessThanOrEqual(doc.win);
      const gutter = await page
        .locator('[data-slot="log-viewer-row"]')
        .first()
        .evaluate(
          (el) => getComputedStyle(el).gridTemplateColumns.split(" ")[0],
        );
      expect(parseFloat(gutter!), `${w} gutter`).toBeGreaterThan(0);
    }
  });

  test("P1 [viewport]: the overflow menu holds Follow, Wrap and Download and they work", async ({
    page,
  }) => {
    await open(page, "static", { vp: 400 });
    await setRootWidth(page, 400);
    await page.getByRole("button", { name: "More actions" }).click();
    const wrap = page.getByRole("menuitemcheckbox", { name: "Wrap lines" });
    await expect(wrap).toBeVisible();
    await expect(
      page.getByRole("menuitem", { name: "Download raw" }),
    ).toBeVisible();
    await wrap.click();
    await expect(
      page.locator('[data-slot="log-viewer-row"]').first(),
    ).toHaveClass(/whitespace-pre-wrap/);
  });

  test("P2 LOG-04 [viewport]: 200 percent zoom wraps by default and never scrolls in two dimensions; a short viewport caps the height at 60dvh", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      ...CONTEXT_OPTIONS,
      viewport: { width: 640, height: 300 },
      deviceScaleFactor: 2,
    });
    const page = await ctx.newPage();
    await open(page, "long-line", { vp: 604 });
    await expect(
      page.getByRole("button", { name: "Wrap lines" }),
    ).toHaveAttribute("aria-pressed", "true");
    const m = await viewport(page).evaluate((el) => ({
      sw: el.scrollWidth,
      cw: el.clientWidth,
      doc: document.documentElement.scrollWidth,
      win: window.innerWidth,
    }));
    expect(m.sw, "no horizontal scroll in the viewport").toBeLessThanOrEqual(
      m.cw,
    );
    expect(m.doc).toBeLessThanOrEqual(m.win);
    await ctx.close();

    const short = await browser.newContext({
      ...CONTEXT_OPTIONS,
      viewport: { width: 1366, height: 600 },
    });
    const p2 = await short.newPage();
    await open(p2, "long-line", { vp: 1200, h: 400 });
    // 60dvh of 600 is 360px (70dvh would be 420px)
    expect(
      await viewport(p2).evaluate((el) => getComputedStyle(el).maxHeight),
    ).toBe("360px");
    await p2.goto(ourUrl("long-line", "light", 1232, 1200));
    await p2.waitForFunction(() => window.__KURRA_READY__ === true);
    expect(
      await viewport(p2).evaluate((el) => getComputedStyle(el).maxHeight),
    ).toBe("420px");
    await short.close();
  });

  test("P2 LOG-04 [viewport]: a long line scrolls sideways inside the viewport when Wrap is off, never the page, never truncated", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 800, height: 700 });
    await open(page, "long-line", { vp: 700 });
    const m = await viewport(page).evaluate((el) => ({
      sw: el.scrollWidth,
      cw: el.clientWidth,
      doc: document.documentElement.scrollWidth,
      win: window.innerWidth,
    }));
    expect(m.sw).toBeGreaterThan(m.cw);
    expect(m.doc).toBeLessThanOrEqual(m.win);
    await expect(viewport(page)).toContainText("very-long-package-name");
    const cut = await viewport(page)
      .locator('[data-slot="log-viewer-row"]')
      .first()
      .evaluate((el) => getComputedStyle(el).textOverflow);
    expect(cut).toBe("clip");
  });

  for (const state of ["live-following", "selected", "all-tones"]) {
    test(`P3 LOG-01 [visual]: the viewport is identical in light and dark (${state})`, async ({
      browser,
    }) => {
      const shot = async (theme: string) => {
        const ctx = await browser.newContext({ ...CONTEXT_OPTIONS });
        const page = await ctx.newPage();
        await open(page, state, { theme });
        // the day separator hairline is the page-theme --border-strong in the specimen (the handoff notes, spec feedback)
        await page.addStyleTag({
          content:
            '[data-slot="log-viewer-day"]{border-color:transparent!important}',
        });
        const el = viewport(page);
        const b = (await el.boundingBox())!;
        // inside the 1px page-theme border
        const buf = await page.screenshot({
          ...SCREENSHOT_OPTIONS,
          clip: {
            x: b.x + 1,
            y: b.y + 1,
            width: b.width - 2,
            height: b.height - 2,
          },
        });
        await ctx.close();
        return PNG.sync.read(buf);
      };
      const a = await shot("light");
      const b = await shot("dark");
      expect(a.width).toBe(b.width);
      expect(a.height).toBe(b.height);
      const n = pixelmatch(a.data, b.data, undefined, a.width, a.height, {
        threshold: 0,
        includeAA: true,
      });
      expect(n).toBe(0);
    });
  }

  test("P4 G-08 [visual]: forced colors keep the level labels, the viewport is Canvas, a selected row has an outline", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await open(page, "all-tones");
    const vp = viewport(page);
    for (const label of ["DBG", "INF", "OK", "WRN", "ERR"])
      await expect(vp.getByText(label, { exact: true })).toBeVisible();
    const bg = await vp.evaluate((el) => getComputedStyle(el).backgroundColor);
    expect(bg).not.toBe("rgb(7, 10, 15)");
    const sel = page.locator('[data-slot="log-viewer-row"][data-selected]');
    const o = await sel.evaluate((el) => {
      const c = getComputedStyle(el);
      return [c.outlineStyle, c.outlineWidth];
    });
    expect(o).toEqual(["solid", "2px"]);
  });

  test("P5 G-32 [motion]: reduced motion changes nothing and nothing animates", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ reducedMotion: "reduce" });
    const page = await ctx.newPage();
    await open(page, "live-following");
    const moving = await page.evaluate(
      () =>
        document
          .getAnimations()
          .map((a) => (a.effect as KeyframeEffect).target as Element)
          .filter((t) => !t.closest('[data-slot="button-spinner"]')).length,
    );
    expect(moving).toBe(0);
    await ctx.close();
  });

  test("P6 LOG-09 [keyboard]: Tab order is search, toolbar, viewport; the ring is --log-accent on --log-bg", async ({
    page,
  }) => {
    await open(page, "selected");
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    const order: string[] = [];
    for (let i = 0; i < 8; i++) {
      await page.keyboard.press("Tab");
      const name = await page.evaluate(
        () =>
          document.activeElement?.getAttribute("aria-label") ??
          document.activeElement?.textContent?.trim() ??
          "",
      );
      order.push(name);
      if (await viewport(page).evaluate((el) => el === document.activeElement))
        break;
    }
    expect(order.slice(0, 5)).toEqual([
      "Search output",
      "Clear search",
      "Follow",
      "Wrap",
      "Download raw",
    ]);
    expect(order.at(-1)).toBe("Scan output for lodash-es 4.17.22");
    const ring = await viewport(page).evaluate((el) => {
      const c = getComputedStyle(el);
      const tok = getComputedStyle(document.documentElement);
      const probe = document.createElement("i");
      probe.style.color = "var(--log-accent)";
      document.body.appendChild(probe);
      const accent = getComputedStyle(probe).color;
      probe.remove();
      void tok;
      return {
        style: c.outlineStyle,
        width: c.outlineWidth,
        color: c.outlineColor,
        accent,
        bg: c.backgroundColor,
      };
    });
    expect(ring.style).toBe("solid");
    expect(ring.width).toBe("2px");
    expect(ring.color).toBe(ring.accent);
    expect(ring.bg).toBe("rgb(7, 10, 15)");
  });

  test("P6 LOG-09 [keyboard]: PageDown, End and Home scroll the focused viewport; / focuses Search and Escape returns", async ({
    page,
  }) => {
    await open(page, "many-lines");
    const vp = viewport(page);
    await vp.focus();
    await page.keyboard.press("Home");
    await expect.poll(() => vp.evaluate((el) => el.scrollTop)).toBe(0);
    await page.keyboard.press("PageDown");
    await expect
      .poll(() => vp.evaluate((el) => el.scrollTop))
      .toBeGreaterThan(0);
    await page.keyboard.press("End");
    await expect
      .poll(() =>
        vp.evaluate((el) => el.scrollHeight - el.scrollTop - el.clientHeight),
      )
      .toBeLessThan(2);
    await page.keyboard.press("/");
    await expect(page.getByRole("searchbox")).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(vp).toBeFocused();
  });

  test("P7 G-21 [viewport]: the toolbar controls are 44px on touch and the rows stay 20px", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ ...COARSE_CONTEXT_OPTIONS });
    const page = await ctx.newPage();
    await open(page, "selected", { vp: 800 });
    for (const name of ["Follow", "Wrap", "Download raw"]) {
      const b = await page.getByRole("button", { name }).first().boundingBox();
      expect(b!.height, name).toBeGreaterThanOrEqual(44);
    }
    const search = await page
      .locator('[data-slot="text-input"]')
      .first()
      .boundingBox();
    expect(search!.height).toBeGreaterThanOrEqual(44);
    const row = await page
      .locator('[data-slot="log-viewer-row"]')
      .first()
      .boundingBox();
    expect(row!.height).toBe(20);
    await ctx.close();
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P8 LOG-03, LOG-09 [axe]: no violations in any state [${theme}]`, async ({
      page,
    }) => {
      for (const id of [
        "live-paused",
        "loading",
        "empty",
        "selected",
        "static",
        "live-following",
        "many-lines",
        "long-line",
        "all-tones",
        "error",
      ]) {
        await open(page, id, { theme });
        // the viewport is a scrollable region (LOG-09): focusable and named, nothing else to skip
        await expectNoAxeViolations(page);
      }
    });
  }

  test("P9 LOG-07 [contrast]: every message color is at least 4.5 to 1 on --log-bg (and on the match and selected fills)", async ({
    page,
  }) => {
    await open(page, "all-tones");
    const ratios = await page.evaluate(() => {
      const parse = (c: string) =>
        (c.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
      const lum = ([r, g, b]: number[]) => {
        const f = (v: number) => {
          const s = (v ?? 0) / 255;
          return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
        };
        return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
      };
      const ratio = (a: string, b: string) => {
        const [la, lb] = [lum(parse(a)), lum(parse(b))].sort((x, y) => y - x);
        return (la! + 0.05) / (lb! + 0.05);
      };
      const vp = document.querySelector<HTMLElement>(
        '[data-slot="log-viewer-viewport"]',
      )!;
      const bg = getComputedStyle(vp).backgroundColor;
      const out: Record<string, number> = {};
      const rows = [
        ...vp.querySelectorAll<HTMLElement>('[data-slot="log-viewer-row"]'),
      ];
      for (const row of rows) {
        const [ts, level, msg] = [...row.children] as HTMLElement[];
        const under = row.hasAttribute("data-selected")
          ? getComputedStyle(row).backgroundColor
          : bg;
        out[`ts ${row.dataset.tone}`] = ratio(
          getComputedStyle(ts!).color,
          under,
        );
        out[`level ${row.dataset.tone}`] = ratio(
          getComputedStyle(level!).color,
          under,
        );
        out[`message ${row.dataset.tone}`] = ratio(
          getComputedStyle(msg!).color,
          under,
        );
        const red = row.querySelector<HTMLElement>(
          '[data-slot="log-viewer-redacted"]',
        );
        if (red)
          out[`redacted ${row.dataset.tone}`] = ratio(
            getComputedStyle(red).color,
            under,
          );
        const mark = row.querySelector<HTMLElement>("mark");
        if (mark)
          out[`match ${row.dataset.tone}`] = ratio(
            getComputedStyle(mark).color,
            getComputedStyle(mark).backgroundColor,
          );
      }
      return out;
    });
    for (const [name, r] of Object.entries(ratios))
      expect(r, name).toBeGreaterThanOrEqual(4.5);
    expect(Object.keys(ratios).length).toBeGreaterThan(15);
  });

  test("P10 LOG-01 [lint]: the viewport is not the inset fill and has no syntax tokens", async ({
    page,
  }) => {
    await open(page, "selected");
    const html = await viewport(page).evaluate((el) => el.outerHTML);
    expect(html).not.toMatch(/bg-inset|syn-/);
    const bg = await viewport(page).evaluate(
      (el) => getComputedStyle(el).backgroundColor,
    );
    expect(bg).toBe("rgb(7, 10, 15)");
  });

  test("LOG-05 [unit]: 2,400 lines render a window of rows; End follows to the last line", async ({
    page,
  }) => {
    await open(page, "many-lines");
    const count = await page.locator('[data-slot="log-viewer-row"]').count();
    expect(count).toBeGreaterThan(5);
    expect(count).toBeLessThan(150);
    // Follow is on: the last line is in view without scrolling by hand
    await expect(
      viewport(page).getByText("line 2399 of the sync job"),
    ).toBeVisible();
    await expect(page.getByText("2,400 lines")).toBeVisible();
    await expect(page.getByText("Following")).toBeVisible();
  });

  test("LOG-08 [keyboard]: scrolling up pauses Follow and never moves the view; the chip and End resume", async ({
    page,
  }) => {
    await open(page, "live-following");
    const vp = viewport(page);
    const status = page.locator('[data-slot="log-viewer-status"]');
    await expect(status).toContainText("Following");
    await vp.hover();
    await page.mouse.wheel(0, -120);
    await expect(status).toContainText("Paused");
    const before = await vp.evaluate((el) => el.scrollTop);
    await frames(page);
    expect(await vp.evaluate((el) => el.scrollTop)).toBe(before);
    await vp.focus();
    await page.keyboard.press("End");
    await expect(status).toContainText("Following");
  });

  test("CLS: toggling Follow, Wrap and the search count does not move the toolbar or the viewport box", async ({
    page,
  }) => {
    await open(page, "live-following");
    const box = async () => ({
      toolbar: await page
        .locator('[data-slot="log-viewer-toolbar"]')
        .boundingBox(),
      vp: await viewport(page).boundingBox(),
      status: await page
        .locator('[data-slot="log-viewer-status"]')
        .boundingBox(),
    });
    const before = await box();
    await page.getByRole("button", { name: "Follow" }).click();
    await page.getByRole("button", { name: "Wrap lines" }).click();
    await page.getByRole("searchbox").fill("sync");
    await frames(page);
    expect(await box()).toEqual(before);
  });

  test("LOG-10 [unit]: the selected row shows the bar and Copy appears with a selection", async ({
    page,
  }) => {
    await open(page, "selected");
    const row = page.locator('[data-slot="log-viewer-row"][data-selected]');
    await expect(row).toHaveCount(1);
    const shadow = await row.evaluate((el) => getComputedStyle(el).boxShadow);
    expect(shadow).toContain("inset");
    await expect(
      page.getByRole("button", { name: "Copy selected lines" }),
    ).toBeVisible();
  });
});
