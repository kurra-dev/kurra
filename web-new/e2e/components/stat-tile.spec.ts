import fs from "node:fs";
import path from "node:path";

import { expect, test, type Locator, type Page } from "@playwright/test";
import pixelmatch from "pixelmatch";
import { PNG } from "pngjs";

import { CONTEXT_OPTIONS, SCREENSHOT_OPTIONS } from "../support/chromium";
import { outPaths, VISUAL_DIR } from "../support/manifest";
import {
  expectNoAxeViolations,
  MAX_DIFF_PIXELS,
  MAX_DIFF_RATIO,
  openState,
  PIXEL_THRESHOLD,
  visualSuite,
} from "../support/visual";

const SLUG = "stat-tile";

// The four `.state` cells of the specimen (loading, no data yet, error, zero and stale).
visualSuite(SLUG);

// The specimen's 4-tile strip is a bare section, not a `.state` cell, so the shared capture cannot be used. This
// block screenshots the specimen's own strip from the built specimen page (see progress-meter.spec.ts for the
// same approach), renders the `strip` state at the same measured width and diffs with the shared settings.
const SPECIMEN = path.join(VISUAL_DIR, "ds", "dist", "component-spec.html");
const FONTS = [
  ["geist", ["400", "500", "600"]],
  ["geist-mono", ["400", "500"]],
] as const;
const WIDTHS = [360, 840, 1280];
const MASK = "svg.lucide";

const fontCss = () =>
  FONTS.flatMap(([pkg, weights]) =>
    weights.flatMap((w) => {
      const file = path.resolve("node_modules", "@fontsource", pkg, `${w}.css`);
      if (!fs.existsSync(file)) return [];
      return [
        fs
          .readFileSync(file, "utf8")
          .replaceAll("url(./files/", `url(/__fonts__/${pkg}/files/`),
      ];
    }),
  ).join("\n");

const SETUP_CSS = `
.hero,.ctl,.layout{display:none!important}
#ref-root{margin:0;padding:0;width:max-content}
#ref-root .cmp{padding:0!important;border:0!important;gap:0!important}
#ref-root .cmp-h,#ref-root .viol,#ref-root .top-rules,#ref-root .state-grid{display:none!important}
#ref-root .stage-wrap{max-width:none!important;flex:none}
`;

async function openSpecimen(page: Page, width: number, theme: string) {
  await page.route("http://spec.local/**", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/component-spec.html")
      return route.fulfill({
        path: SPECIMEN,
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
      const art = document.getElementById("c-stat-tile")!;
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
function paint(img: PNG, rects: Rect[]): number {
  let n = 0;
  for (const r of rects)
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
        img.data[i] = 255;
        img.data[i + 1] = 0;
        img.data[i + 2] = 255;
        img.data[i + 3] = 255;
        n++;
      }
  return n;
}
const maskRects = (loc: Locator) =>
  loc.evaluate((el, sel) => {
    const b = el.getBoundingClientRect();
    return [...el.querySelectorAll(sel)].map((g) => {
      const r = g.getBoundingClientRect();
      return { x: r.left - b.left, y: r.top - b.top, w: r.width, h: r.height };
    });
  }, MASK);

for (const theme of ["light", "dark"] as const) {
  for (const width of WIDTHS) {
    test(`strip pixel match vs specimen [${theme}, ${width}px]`, async ({
      browser,
    }, testInfo) => {
      test.setTimeout(240_000);
      const ctx = await browser.newContext({
        ...CONTEXT_OPTIONS,
        viewport: { width: 1600, height: 1000 },
      });
      const spec = await ctx.newPage();
      await openSpecimen(spec, width, theme);
      const strip = spec.locator("#c-stat-tile .x-stat-tile-grid");
      await strip.scrollIntoViewIfNeeded();
      const box = (await strip.boundingBox())!;
      const cw =
        Math.abs(box.width - Math.round(box.width)) < 0.02
          ? Math.round(box.width)
          : Number(box.width.toFixed(3));
      const refBuf = await strip.screenshot(SCREENSHOT_OPTIONS);
      const refMasks = await maskRects(strip);

      const ours = await ctx.newPage();
      await ours.setViewportSize({ width: width + 64, height: 900 });
      await ours.goto(
        `/?${new URLSearchParams({ c: SLUG, s: "strip", theme, w: String(width), density: "comfortable", pointer: "fine", cw: String(cw) })}`,
      );
      await ours.waitForFunction(() => window.__KURRA_READY__ === true);
      await ours.evaluate(() => document.fonts.ready);
      // The specimen forces tile 3 hovered and tile 4 focused with classes; here both are real.
      await ours.locator("body").click({ position: { x: 1, y: 1 } });
      await ours.keyboard.press("Tab");
      await ours.keyboard.press("Tab");
      await expect(ours.locator('a[href="#quarantined"]')).toBeFocused();
      await ours.locator('a[href="#blocked"]').hover();
      const mine = ours.locator(
        '.harness .state [data-slot="stat-strip-grid"]',
      );
      const actBuf = await mine.screenshot(SCREENSHOT_OPTIONS);
      const actMasks = await maskRects(mine);
      const out = outPaths(SLUG, "strip", theme, width);
      fs.mkdirSync(path.dirname(out.actual), { recursive: true });
      fs.writeFileSync(out.actual, actBuf);
      fs.writeFileSync(out.reference, refBuf);
      const ref = PNG.sync.read(refBuf);
      const act = PNG.sync.read(actBuf);
      expect(`${act.width}x${act.height}`, "strip size vs specimen").toBe(
        `${ref.width}x${ref.height}`,
      );
      const raw = pixelmatch(
        ref.data,
        act.data,
        undefined,
        ref.width,
        ref.height,
        {
          threshold: PIXEL_THRESHOLD,
        },
      );
      paint(ref, [...refMasks, ...actMasks]);
      const masked = paint(act, [...refMasks, ...actMasks]);
      const diff = new PNG({ width: ref.width, height: ref.height });
      const n = pixelmatch(
        ref.data,
        act.data,
        diff.data,
        ref.width,
        ref.height,
        {
          threshold: PIXEL_THRESHOLD,
        },
      );
      fs.writeFileSync(out.diff, PNG.sync.write(diff));
      fs.writeFileSync(
        out.json,
        JSON.stringify(
          {
            passed: true,
            diffPixels: n,
            maskedPixels: masked,
            rawDiffPixels: raw,
            width: ref.width,
            height: ref.height,
          },
          null,
          2,
        ),
      );
      testInfo.annotations.push({
        type: "visual",
        description: `strip ${n}px (masked ${masked}, raw ${raw})`,
      });
      await ctx.close();
      expect(
        n <= MAX_DIFF_PIXELS && n / (ref.width * ref.height) <= MAX_DIFF_RATIO,
        `${n} differing px of ${ref.width * ref.height}`,
      ).toBe(true);
    });
  }
}

// P8 axe: every state, both themes.
for (const theme of ["light", "dark"] as const) {
  test(`P8 STT-02, STT-06 [axe]: no violations in any state [${theme}]`, async ({
    page,
  }) => {
    for (const id of [
      "loading",
      "no-data-yet",
      "error",
      "zero-stale",
      "strip",
      "ready",
    ]) {
      await openState(page, { slug: SLUG, stateId: id, theme, width: 840 });
      await expectNoAxeViolations(page);
    }
  });
}

type Probe = {
  setStatus: (s: "ready" | "loading" | "error") => void;
  setValue: (n: number | null) => void;
  setLive: (b: boolean) => void;
};
declare global {
  interface Window {
    __sttProbe: Probe;
    __sttCls: number;
  }
}

async function openAt(page: Page, stateId: string, vp: number, extra = {}) {
  await page.goto(
    `/?${new URLSearchParams({ c: SLUG, s: stateId, w: String(vp + 32), cw: String(vp), ...extra })}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
}

async function mount(page: Page, vp = 808) {
  await openAt(page, "probe", vp);
  await page.evaluate(() => {
    window.__sttCls = 0;
    new PerformanceObserver((list) => {
      for (const e of list.getEntries() as unknown as {
        value: number;
        hadRecentInput: boolean;
      }[])
        if (!e.hadRecentInput) window.__sttCls += e.value;
    }).observe({ type: "layout-shift", buffered: false });
  });
  await page.locator('[data-probe="tile"]').waitFor();
}

const tileBox = (page: Page) =>
  page.locator('[data-probe="tile"]').boundingBox();

test.describe("stat-tile browser behavior", () => {
  // P1 STT-04: columns keyed on the strip container (content box).
  for (const [vp, cols] of [
    [359, 1],
    [360, 2],
    [479, 2],
    [480, 2],
    [719, 2],
    [720, 4],
  ] as const) {
    test(`P1 STT-04 [viewport]: strip ${vp}px has ${cols} column(s); sparkline sits below the value at full tile width`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: 1200, height: 900 });
      await openAt(page, "probe", vp);
      const m = await page.evaluate(() => {
        const strip = document.querySelector<HTMLElement>(
          '[data-slot="stat-strip"]',
        )!;
        const grid = strip.querySelector<HTMLElement>(
          '[data-slot="stat-strip-grid"]',
        )!;
        const tile = grid.querySelector<HTMLElement>(
          '[data-slot="stat-tile"]',
        )!;
        const value = tile.querySelector<HTMLElement>(
          '[data-slot="stat-tile-value"]',
        )!;
        const spark = tile.querySelector<HTMLElement>(
          '[data-slot="stat-tile-sparkline"]',
        )!;
        const tb = tile.getBoundingClientRect();
        const sb = spark.getBoundingClientRect();
        const cs = getComputedStyle(tile);
        return {
          width: strip.getBoundingClientRect().width,
          cols: getComputedStyle(grid).gridTemplateColumns.split(" ").length,
          below: sb.top >= value.getBoundingClientRect().bottom,
          fullWidth:
            Math.abs(
              sb.width -
                (tb.width -
                  parseFloat(cs.paddingLeft) -
                  parseFloat(cs.paddingRight) -
                  parseFloat(cs.borderLeftWidth) -
                  parseFloat(cs.borderRightWidth)),
            ) < 1,
          scroll:
            document.documentElement.scrollWidth >
            document.documentElement.clientWidth,
          minW: tb.width,
        };
      });
      expect(m.width).toBe(vp);
      expect(m.cols).toBe(cols);
      expect(m.below).toBe(true);
      expect(m.fullWidth).toBe(true);
      expect(m.scroll).toBe(false);
      expect(m.minW).toBeGreaterThanOrEqual(160 - 0.5);
    });
  }

  test("P1 STT-04 [viewport]: dividers are 1px border-default; no tile has more than one divider per side", async ({
    page,
  }) => {
    for (const [vp, wantLeft, wantTop] of [
      [328, [0, 0, 0, 0], [0, 1, 1, 1]],
      [500, [0, 1, 0, 1], [0, 0, 1, 1]],
      [808, [0, 1, 1, 1], [0, 0, 0, 0]],
    ] as const) {
      await openAt(page, "probe", vp);
      const r = await page.evaluate(() =>
        [
          ...document.querySelectorAll<HTMLElement>(
            '[data-slot="stat-strip-grid"] > [data-slot="stat-tile"]',
          ),
        ].map((t) => {
          const cs = getComputedStyle(t);
          return [
            parseFloat(cs.borderLeftWidth),
            parseFloat(cs.borderTopWidth),
            cs.borderLeftColor,
            cs.borderTopColor,
          ];
        }),
      );
      expect(r.map((x) => x[0])).toEqual([...wantLeft]);
      expect(r.map((x) => x[1])).toEqual([...wantTop]);
    }
  });

  test("P1 a lone tile has no container and uses the widest tier: its own panel border, no dividers", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "ready", width: 840 });
    const r = await page.evaluate(() => {
      const t = document.querySelector<HTMLElement>('[data-slot="stat-tile"]')!;
      const cs = getComputedStyle(t);
      return {
        border: cs.borderTopWidth,
        radius: cs.borderTopLeftRadius,
        bg: cs.backgroundColor,
        w: t.getBoundingClientRect().width,
      };
    });
    expect(r.border).toBe("1px");
    expect(parseFloat(r.radius)).toBeGreaterThan(4);
    expect(r.w).toBeGreaterThanOrEqual(160);
  });

  // P2 STT-07: loading to ready keeps the tile box; CLS at most 0.1.
  test("P2 STT-07 [viewport]: loading and ready boxes are equal (delayed skeleton, 300ms and 500ms) and CLS stays under 0.1", async ({
    page,
  }) => {
    await mount(page);
    const ready = (await tileBox(page))!;
    await page.evaluate(() => (window.__sttCls = 0));
    await page.evaluate(() => window.__sttProbe.setStatus("loading"));
    const pending = (await tileBox(page))!;
    expect(pending.height).toBe(ready.height);
    await page.waitForTimeout(400);
    expect(
      await page.locator('[data-probe="tile"] [data-slot="skeleton"]').count(),
    ).toBeGreaterThan(0);
    const loading = (await tileBox(page))!;
    expect(loading.height).toBe(ready.height);
    expect(loading.width).toBe(ready.width);
    await page.evaluate(() => window.__sttProbe.setStatus("ready"));
    await page.waitForTimeout(700);
    const after = (await tileBox(page))!;
    expect(after).toEqual(ready);
    expect(await page.evaluate(() => window.__sttCls)).toBeLessThanOrEqual(0.1);
  });

  // P3 states: ready states share one box height.
  test("P3 [visual]: the ready states share one tile height (no data, zero and stale, delta)", async ({
    page,
  }) => {
    const heights: number[] = [];
    for (const id of ["no-data-yet", "zero-stale", "ready"]) {
      await openState(page, { slug: SLUG, stateId: id, width: 840 });
      heights.push(
        (await page.locator('[data-slot="stat-tile"]').first().boundingBox())!
          .height,
      );
    }
    expect(new Set(heights).size).toBe(1);
  });

  // P4 G-08 forced colors.
  test("P4 G-08 [visual]: forced colors, text and the delta glyph carry the meaning; the link ring is a system color", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, { slug: SLUG, stateId: "strip", width: 840 });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    const r = await page.evaluate(() => {
      const sys = (css: string, prop: "color" | "outlineColor") => {
        const el = document.createElement("i");
        el.style.cssText = css;
        document.body.appendChild(el);
        const v = getComputedStyle(el)[prop];
        el.remove();
        return v;
      };
      const tiles = [
        ...document.querySelectorAll<HTMLElement>('[data-slot="stat-tile"]'),
      ];
      const value = tiles[0]!.querySelector<HTMLElement>(
        '[data-slot="stat-tile-value"]',
      )!;
      const delta = tiles[0]!.querySelector<HTMLElement>(
        '[data-slot="stat-tile-delta"]',
      )!;
      const link = document.activeElement as HTMLElement;
      const ls = getComputedStyle(link);
      return {
        valueColor: getComputedStyle(value).color,
        canvasText: sys("color:CanvasText", "color"),
        glyph: !!delta.querySelector("svg"),
        sign: delta.textContent,
        ring: ls.outlineColor,
        ringStyle: ls.outlineStyle,
        ringW: ls.outlineWidth,
        highlight: sys("outline:1px solid Highlight", "outlineColor"),
        verdictGlyph: !!tiles[2]!.querySelector(
          '[data-slot="stat-tile-label"] svg',
        ),
      };
    });
    expect(r.valueColor).toBe(r.canvasText);
    expect(r.glyph).toBe(true);
    expect(r.sign).toContain("+4.2%");
    expect(r.ringStyle).toBe("solid");
    expect(parseFloat(r.ringW)).toBeGreaterThanOrEqual(2);
    expect(r.ring).toBe(r.highlight);
    expect(r.verdictGlyph).toBe(true);
  });

  // P5 G-32 reduced motion: no flash.
  test("P5 G-32 [visual]: a live change flashes --flash-bg for --dur-flash; reduced motion has no flash", async ({
    browser,
  }) => {
    const run = async (reduced: boolean) => {
      const ctx = await browser.newContext({
        reducedMotion: reduced ? "reduce" : "no-preference",
      });
      const page = await ctx.newPage();
      await mount(page);
      await page.evaluate(() => window.__sttProbe.setLive(true));
      await page.evaluate(() => window.__sttProbe.setValue(1300000));
      const r = await page.evaluate(() => {
        const t = document.querySelector<HTMLElement>('[data-probe="tile"]')!;
        const cs = getComputedStyle(t);
        return {
          attr: t.getAttribute("data-flash"),
          name: cs.animationName,
          dur: cs.animationDuration,
          running: t.getAnimations().length,
          token: getComputedStyle(document.documentElement)
            .getPropertyValue("--dur-flash")
            .trim(),
          from: getComputedStyle(document.documentElement)
            .getPropertyValue("--flash-bg")
            .trim(),
          tint: getComputedStyle(document.documentElement)
            .getPropertyValue("--brand-tint")
            .trim(),
        };
      });
      await ctx.close();
      return r;
    };
    const moving = await run(false);
    expect(moving.attr).toBe("a");
    expect(moving.name).toBe("stat-tile-flash-a");
    expect(moving.dur).toBe("0.2s");
    expect(moving.running).toBe(1);
    expect(moving.from).toBe(moving.tint);
    const still = await run(true);
    expect(still.attr).toBeNull();
    expect(still.running).toBe(0);
    expect(still.token).toBe("0ms");
  });

  test("P5 G-32 [visual]: the flash keyframes define from and to and touch background-color only", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "probe" });
    const k = await page.evaluate(() => {
      const out: unknown[] = [];
      for (const sheet of document.styleSheets)
        for (const rule of sheet.cssRules)
          if (
            rule instanceof CSSKeyframesRule &&
            rule.name.startsWith("stat-tile-flash")
          )
            out.push(
              [...rule.cssRules].map((r) => {
                const f = r as CSSKeyframeRule;
                return [f.keyText, [...f.style].join(",")];
              }),
            );
      return out;
    });
    expect(k).toHaveLength(2);
    for (const frames of k)
      expect(frames).toEqual([
        ["0%", "background-color"],
        ["100%", "background-color"],
      ]);
  });

  // P6 STT-08 focus ring.
  test("P6 STT-08 [keyboard]: a linked tile shows a 2px brand ring inside its box on keyboard focus; a plain tile is skipped", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "strip", width: 840 });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(page.locator('a[href="#blocked"]')).toBeFocused();
    const r = await page.evaluate(() => {
      const a = document.activeElement as HTMLElement;
      const cs = getComputedStyle(a);
      const brand = (() => {
        const el = document.createElement("i");
        el.style.color = "var(--brand)";
        document.body.appendChild(el);
        const c = getComputedStyle(el).color;
        el.remove();
        return c;
      })();
      return {
        style: cs.outlineStyle,
        w: cs.outlineWidth,
        off: cs.outlineOffset,
        color: cs.outlineColor,
        brand,
      };
    });
    expect(r.style).toBe("solid");
    expect(r.w).toBe("2px");
    expect(r.off).toBe("-2px");
    expect(r.color).toBe(r.brand);
    await page.keyboard.press("Tab");
    await expect(page.locator('a[href="#quarantined"]')).toBeFocused();
    await page.keyboard.press("Tab");
    expect(
      await page.evaluate(() => document.activeElement === document.body),
    ).toBe(true);
  });

  test("P6 STT-08 [visual]: hover gives --bg-subtle and underlines the label", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "strip", width: 840 });
    const a = page.locator('a[href="#blocked"]');
    await a.hover();
    const r = await a.evaluate((el) => {
      const probe = document.createElement("i");
      probe.style.background = "var(--bg-subtle)";
      document.body.appendChild(probe);
      const subtle = getComputedStyle(probe).backgroundColor;
      probe.remove();
      return {
        bg: getComputedStyle(el).backgroundColor,
        subtle,
        deco: getComputedStyle(
          el.querySelector('[data-slot="stat-tile-label"]')!,
        ).textDecorationLine,
      };
    });
    expect(r.bg).toBe(r.subtle);
    expect(r.deco).toBe("underline");
  });

  // P7 G-21 coarse pointer.
  test("P7 G-21 [viewport]: with a coarse pointer a linked tile is at least 44px tall", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await openState(page, { slug: SLUG, stateId: "strip", width: 840 });
    expect(
      await page.evaluate(() => matchMedia("(pointer: coarse)").matches),
    ).toBe(true);
    const h = await page
      .locator('a[href="#blocked"]')
      .evaluate((el) => el.getBoundingClientRect().height);
    expect(h).toBeGreaterThanOrEqual(44);
    await ctx.close();
  });

  // P9 contrast pairs of section 5, both themes.
  for (const theme of ["light", "dark"] as const) {
    test(`P9 contrast [contrast]: value, label, delta, updated and the sparkline stroke pass [${theme}]`, async ({
      page,
    }) => {
      await openState(page, {
        slug: SLUG,
        stateId: "strip",
        theme,
        width: 840,
      });
      const r = await page.evaluate(() => {
        const rgb = (c: string) =>
          (c.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
        const lum = ([r, g, b]: number[]) => {
          const f = (v: number) => {
            const s = v / 255;
            return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
          };
          return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
        };
        const ratio = (a: string, b: string) => {
          const [x, y] = [lum(rgb(a)), lum(rgb(b))];
          return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
        };
        const tile = document.querySelector<HTMLElement>(
          '[data-slot="stat-tile"]',
        )!;
        // the strip grid paints the surface; strip tiles are transparent over it
        const bg = getComputedStyle(tile.parentElement!).backgroundColor;
        const col = (sel: string) =>
          getComputedStyle(tile.querySelector(sel)!).color;
        const stroke = getComputedStyle(
          tile.querySelector("svg[role=img] path:nth-of-type(2)")!,
        ).stroke;
        const verdict = getComputedStyle(
          document
            .querySelectorAll('[data-slot="stat-tile"]')[2]!
            .querySelector('[data-slot="stat-tile-label"] > span')!,
        ).color;
        return {
          value: ratio(col('[data-slot="stat-tile-value"]'), bg),
          label: ratio(col('[data-slot="stat-tile-label"]'), bg),
          delta: ratio(col('[data-slot="stat-tile-delta"]'), bg),
          stroke: ratio(stroke, bg),
          verdict: ratio(verdict, bg),
        };
      });
      expect(r.value).toBeGreaterThanOrEqual(4.5);
      expect(r.label).toBeGreaterThanOrEqual(4.5);
      expect(r.delta).toBeGreaterThanOrEqual(4.5);
      expect(r.stroke).toBeGreaterThanOrEqual(3);
      expect(r.verdict).toBeGreaterThanOrEqual(3);
    });
  }

  // P10 STT-03: no verdict or brand utility on value or delta (DOM class scan in the browser).
  test("P10 STT-03 [lint]: no verdict or brand class on value or delta in the strip", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "strip", width: 840 });
    const bad = await page.evaluate(() => {
      const out: string[] = [];
      for (const sel of [
        '[data-slot="stat-tile-value"]',
        '[data-slot="stat-tile-delta"]',
      ])
        for (const root of document.querySelectorAll(sel))
          for (const n of [root, ...root.querySelectorAll("*")])
            if (/(verdict|brand)/.test(n.getAttribute("class") ?? ""))
              out.push(sel);
      return out;
    });
    expect(bad).toEqual([]);
  });

  // E-02: sparklines only at comfortable density.
  test("E-02 [visual]: the sparkline row is hidden at compact density and present at comfortable", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "strip",
      width: 840,
      density: "comfortable",
    });
    expect(
      await page
        .locator('[data-slot="stat-tile-sparkline"]')
        .first()
        .isVisible(),
    ).toBe(true);
    await openState(page, {
      slug: SLUG,
      stateId: "strip",
      width: 840,
      density: "compact",
    });
    expect(
      await page
        .locator('[data-slot="stat-tile-sparkline"]')
        .first()
        .isVisible(),
    ).toBe(false);
  });

  // G-43: the relative age re-ticks (browser clock).
  test("G-43 [viewport]: the relative age of updatedAt re-ticks after a minute", async ({
    page,
  }) => {
    await page.clock.install({ time: new Date("2026-09-29T10:14:07Z") });
    await openState(page, { slug: SLUG, stateId: "stale-fixed", width: 840 });
    const u = page.locator('[data-slot="stat-tile-updated"]');
    await expect(u).toHaveText("Updated 4m ago");
    await page.clock.runFor(60_000);
    await expect(u).toHaveText("Updated 5m ago");
  });
});
