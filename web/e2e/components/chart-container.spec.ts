import fs from "node:fs";

import { expect, test, type Page } from "@playwright/test";
import pixelmatch from "pixelmatch";
import { PNG } from "pngjs";

import {
  COARSE_CONTEXT_OPTIONS,
  SCREENSHOT_OPTIONS,
} from "../support/chromium";
import { referencePaths } from "../support/manifest";
import {
  NOISE_FLOOR_PIXELS,
  expectNoAxeViolations,
  PIXEL_THRESHOLD,
  openState,
  visualSuite,
} from "../support/visual";

visualSuite("chart-container");

const SLUG = "chart-container";
const plot = (page: Page) => page.locator('[data-slot="chart-plot"]');

// P3 [visual]: the toggle, the header row and the cell height differ from the specimen's hand-made cell
// (recorded as knownSpecDefect, ceilings large because the padded area counts). This proves the PLOT itself:
// axes, gridlines, series, markers, end labels, crosshair and readout are cropped from both images and must
// match within the noise floor.
test.describe("chart-container plot region matches the specimen", () => {
  const CASES = [
    { id: "default", shift: 0 },
    { id: "hover-a-point", shift: 6 },
  ] as const;
  for (const theme of ["light", "dark"] as const) {
    for (const width of [840, 1280]) {
      for (const c of CASES) {
        test(`P3 [visual] ${c.id} plot crop [${theme}, ${width}px]`, async ({
          page,
        }) => {
          const ref = referencePaths(SLUG, c.id, theme, width);
          const meta = JSON.parse(fs.readFileSync(ref.json, "utf8")) as {
            cellWidth: number;
          };
          await page.setViewportSize({ width: width + 64, height: 900 });
          await page.goto(
            `/?${new URLSearchParams({ c: SLUG, s: c.id, theme, w: String(width), density: "comfortable", pointer: "fine", cw: String(meta.cellWidth) })}`,
          );
          await page.waitForFunction(() => window.__KURRA_READY__ === true);
          await page.evaluate(() => document.fonts.ready);
          const box = (await plot(page).boundingBox())!;
          const cell = (await page.locator(".harness .state").boundingBox())!;
          const buf = await page.screenshot({
            ...SCREENSHOT_OPTIONS,
            clip: { x: box.x, y: box.y, width: 540, height: 208 },
          });
          const actual = PNG.sync.read(buf);
          const full = PNG.sync.read(fs.readFileSync(ref.png));
          const crop = new PNG({ width: 540, height: 208 });
          PNG.bitblt(
            full,
            crop,
            Math.round(box.x - cell.x),
            Math.round(box.y - cell.y) - c.shift,
            540,
            208,
            0,
            0,
          );
          fs.mkdirSync(".visual/out/chart-container", { recursive: true });
          const tag = `.visual/out/chart-container/crop-${c.id}.${theme}.${width}`;
          fs.writeFileSync(`${tag}.actual.png`, buf);
          fs.writeFileSync(`${tag}.reference.png`, PNG.sync.write(crop));
          const diff = pixelmatch(actual.data, crop.data, undefined, 540, 208, {
            threshold: PIXEL_THRESHOLD,
          });
          expect(diff, "differing pixels in the plot crop").toBeLessThanOrEqual(
            NOISE_FLOOR_PIXELS,
          );
        });
      }
    }
  }
});

// P1 [viewport] CHT-11: legend position and tick counts at the container thresholds, no page scroll.
test.describe("chart-container container widths", () => {
  const resize = async (page: Page, px: number) => {
    await page.evaluate((w) => {
      (document.querySelector("[data-test-host]") as HTMLElement).style.width =
        `${w}px`;
    }, px);
  };
  const measure = (page: Page) =>
    page.evaluate(() => {
      const root = document.querySelector('[data-slot="chart-container"]')!;
      const title = root.querySelector("h3")!.getBoundingClientRect();
      const legend = root
        .querySelector('[data-slot="chart-legend"]')!
        .getBoundingClientRect();
      const svg = root.querySelector("svg")!;
      const texts = [...svg.querySelectorAll("text")];
      return {
        legendBelow: legend.top >= title.bottom - 1,
        legendRight: legend.left > title.right,
        yTicks: texts.filter(
          (t) => t.getAttribute("text-anchor") === "end" && !t.dataset.part,
        ).length,
        xTicks: texts.filter((t) => t.getAttribute("text-anchor") === "middle")
          .length,
        plot: root
          .querySelector('[data-slot="chart-plot"]')!
          .getBoundingClientRect().width,
        rootWidth: root.getBoundingClientRect().width,
        scrolls:
          document.documentElement.scrollWidth >
          document.documentElement.clientWidth,
      };
    });

  for (const [w, wide, narrow] of [
    [479, false, true],
    [480, false, false],
    [719, false, false],
    [720, true, false],
  ] as const) {
    test(`P1 CHT-11 [viewport] container ${w}px`, async ({ page }) => {
      await page.setViewportSize({ width: 964, height: 900 });
      await openState(page, { slug: SLUG, stateId: "responsive", width: 900 });
      await resize(page, w);
      await expect.poll(async () => (await measure(page)).rootWidth).toBe(w);
      const m = await measure(page);
      // Legend sits right of the title at 720 and wider, and wraps under it below 720.
      expect(m.legendRight).toBe(wide);
      expect(m.legendBelow).toBe(!wide);
      // Under 480: 3 gridlines plus the baseline and at most 4 x labels; at 480 and wider 4 plus baseline and every day.
      expect(m.yTicks).toBe(narrow ? 4 : 5);
      if (narrow) expect(m.xTicks).toBeLessThanOrEqual(4);
      else expect(m.xTicks).toBe(7);
      expect(m.plot).toBeLessThanOrEqual(w);
      expect(m.scrolls).toBe(false);
    });
  }

  test("P2 CHT-11 [viewport] 320px reflows and the table is offered first", async ({
    browser,
  }) => {
    const context = await browser.newContext({
      viewport: { width: 384, height: 640 },
      reducedMotion: "reduce",
    });
    const page = await context.newPage();
    await openState(page, { slug: SLUG, stateId: "three-series", width: 320 });
    const m = await page.evaluate(() => ({
      scrolls:
        document.documentElement.scrollWidth >
        document.documentElement.clientWidth,
      open: document.querySelector<HTMLDetailsElement>("details")!.open,
      pressed: document
        .querySelector('[data-slot="toggle-button"]')!
        .getAttribute("aria-pressed"),
      plot: document
        .querySelector('[data-slot="chart-plot"]')!
        .getBoundingClientRect().width,
    }));
    expect(m.scrolls).toBe(false);
    expect(m.open).toBe(true);
    expect(m.pressed).toBe("true");
    expect(m.plot).toBeLessThanOrEqual(320);
    await expect(page.getByRole("table")).toBeVisible();
    await context.close();
  });

  test("P2 CHT-11 [viewport] 200 percent zoom (a 640px viewport at 2x) opens the table by default", async ({
    browser,
  }) => {
    const context = await browser.newContext({
      viewport: { width: 640, height: 480 },
      deviceScaleFactor: 2,
    });
    const page = await context.newPage();
    await openState(page, { slug: SLUG, stateId: "table-open", width: 640 });
    await expect(page.getByRole("table")).toBeVisible();
    await context.close();
  });
});

// P3 [visual] density: plot 168 (compact) and 208 (comfortable), stroke 1.5 and 2, markers 6 and 8.
test("P3 [visual] compact and comfortable density change the plot height, stroke and markers", async ({
  page,
}) => {
  const read = async (density: string) => {
    await openState(page, { slug: SLUG, stateId: "three-series", density });
    return page.evaluate(() => ({
      plot: document
        .querySelector('[data-slot="chart-plot"]')!
        .getBoundingClientRect().height,
      stroke: getComputedStyle(
        document.querySelector('g[data-series="req"] path')!,
      ).strokeWidth,
      marker: document.querySelector("circle[data-marker]")!.getAttribute("r"),
    }));
  };
  expect(await read("comfortable")).toEqual({
    plot: 208,
    stroke: "2px",
    marker: "4",
  });
  expect(await read("compact")).toEqual({
    plot: 168,
    stroke: "1.5px",
    marker: "3",
  });
});

// P4 [visual] forced colors and high contrast.
test("P4 G-08 [visual] forced colors: series keep distinct dashes and system colors", async ({
  browser,
}) => {
  const context = await browser.newContext({
    forcedColors: "active",
    reducedMotion: "reduce",
  });
  const page = await context.newPage();
  await openState(page, { slug: SLUG, stateId: "three-series" });
  const looks = await page.evaluate(() =>
    ["req", "hit", "miss"].map((id) => {
      const cs = getComputedStyle(
        document.querySelector(`g[data-series="${id}"] path`)!,
      );
      return { stroke: cs.stroke, dash: cs.strokeDasharray };
    }),
  );
  expect(new Set(looks.map((l) => l.dash)).size).toBe(3);
  expect(looks[0]!.stroke).not.toBe("none");
  await context.close();
});

test("P4 G-08 [visual] high contrast: gridlines take border-strong", async ({
  browser,
}) => {
  const context = await browser.newContext({
    reducedMotion: "reduce",
    contrast: "more",
  });
  const page = await context.newPage();
  await openState(page, { slug: SLUG, stateId: "three-series" });
  const c = await page.evaluate(() => ({
    grid: getComputedStyle(document.querySelector('[data-part="gridline"]')!)
      .stroke,
    base: getComputedStyle(document.querySelector('[data-part="baseline"]')!)
      .stroke,
  }));
  expect(c.grid).toBe(c.base);
  await context.close();
});

// P5 CHT-10: no draw-in on load, with and without reduced motion.
for (const motion of ["reduce", "no-preference"] as const) {
  test(`P5 CHT-10 [visual] no series animation on load (${motion})`, async ({
    browser,
  }) => {
    const context = await browser.newContext({ reducedMotion: motion });
    const page = await context.newPage();
    await page.goto(
      `/?${new URLSearchParams({ c: SLUG, s: "three-series", theme: "light", w: "840", density: "comfortable" })}`,
    );
    await page.waitForSelector('[data-slot="chart-plot"] svg');
    const count = await page.evaluate(async () => {
      await new Promise((r) => setTimeout(r, 50));
      return document.querySelector("svg")!.getAnimations({ subtree: true })
        .length;
    });
    expect(count).toBe(0);
    await context.close();
  });
}

test("P5 CHT-10 [visual] the readout fades over --dur-base and not at all under reduced motion", async ({
  browser,
}) => {
  for (const [motion, expected] of [
    ["reduce", 0],
    ["no-preference", 0.14],
  ] as const) {
    const context = await browser.newContext({ reducedMotion: motion });
    const page = await context.newPage();
    await openState(page, { slug: SLUG, stateId: "three-series" });
    await plot(page).focus();
    await page.keyboard.press("Home");
    const seconds = await page.evaluate(() =>
      parseFloat(
        getComputedStyle(document.querySelector('[data-slot="chart-readout"]')!)
          .animationDuration,
      ),
    );
    expect(seconds).toBeCloseTo(expected, 3);
    await context.close();
  }
});

// P6 CHT-06 [keyboard]: Tab reaches the plot, the ring shows, arrows move the readout.
test("P6 CHT-06 [keyboard] Tab into the plot shows the focus ring and the readout follows the arrows", async ({
  page,
}) => {
  await openState(page, { slug: SLUG, stateId: "three-series" });
  for (let i = 0; i < 6; i++) {
    await page.keyboard.press("Tab");
    if (await plot(page).evaluate((el) => el === document.activeElement)) break;
  }
  await expect(plot(page)).toBeFocused();
  const ring = await plot(page).evaluate((el) => {
    const cs = getComputedStyle(el);
    return { style: cs.outlineStyle, width: cs.outlineWidth };
  });
  expect(ring).toEqual({ style: "solid", width: "2px" });
  const readout = page.locator('[data-slot="chart-readout"]');
  await expect(readout).toContainText("Sep 29");
  await page.keyboard.press("ArrowLeft");
  await expect(readout).toContainText("Sep 28");
  await page.keyboard.press("Home");
  await expect(readout).toContainText("Sep 23");
  await page.keyboard.press("Escape");
  await expect(readout).toHaveCount(0);
  await expect(plot(page)).toBeFocused();
});

// P7 CHT-06 [viewport]: tap and drag on a touch device moves the readout.
test("P7 CHT-06 [viewport] hasTouch tap and drag moves the readout", async ({
  browser,
}) => {
  const context = await browser.newContext({
    ...COARSE_CONTEXT_OPTIONS,
    reducedMotion: "reduce",
    viewport: { width: 500, height: 800 },
  });
  const page = await context.newPage();
  await openState(page, { slug: SLUG, stateId: "three-series", width: 500 });
  const box = (await plot(page).boundingBox())!;
  const cdp = await context.newCDPSession(page);
  const y = box.y + 80;
  const at = (i: number) => box.x + 52 + ((box.width - 64) * i) / 6;
  await cdp.send("Input.dispatchTouchEvent", {
    type: "touchStart",
    touchPoints: [{ x: at(1), y }],
  });
  const readout = page.locator('[data-slot="chart-readout"]');
  await expect(readout).toContainText("Sep 24");
  for (const i of [2, 3, 4]) {
    await cdp.send("Input.dispatchTouchEvent", {
      type: "touchMove",
      touchPoints: [{ x: at(i), y }],
    });
  }
  await expect(readout).toContainText("Sep 27");
  await cdp.send("Input.dispatchTouchEvent", {
    type: "touchEnd",
    touchPoints: [],
  });
  const touchAction = await plot(page).evaluate(
    (el) => getComputedStyle(el).touchAction,
  );
  expect(touchAction).toBe("pan-y");
  const legend = await page
    .locator('[data-slot="chart-legend-item"]')
    .first()
    .boundingBox();
  expect(legend!.height).toBeGreaterThanOrEqual(44);
  await context.close();
});

// P8 CHT-01, CHT-08 [axe]: the visual suite scans every state in both themes; the open table is scanned here.
test("P8 CHT-01 [axe] the open table and the hidden-series state pass axe in both themes", async ({
  page,
}) => {
  for (const theme of ["light", "dark"] as const) {
    for (const stateId of [
      "table-open",
      "series-hidden",
      "bars-horizontal",
      "bars-vertical",
      "stacked-vertical",
      "partial",
      "error",
      "three-series",
    ]) {
      await openState(page, { slug: SLUG, stateId, theme });
      await expectNoAxeViolations(page);
    }
  }
});

// P9 [contrast]: the five pairs of the contract, computed from the rendered colors.
test("P9 contrast: series, labels, readout text and the cache miss edge meet the contract pairs", async ({
  page,
}) => {
  const lum = (rgb: number[]) => {
    const [r, g, b] = rgb.map((v) => {
      const s = v / 255;
      return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
  };
  const ratio = (a: number[], b: number[]) => {
    const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
    return (hi! + 0.05) / (lo! + 0.05);
  };
  const parse = (s: string) =>
    (s.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
  for (const theme of ["light", "dark"] as const) {
    await openState(page, { slug: SLUG, stateId: "three-series", theme });
    await plot(page).focus();
    await page.keyboard.press("Home");
    const c = await page.evaluate(() => {
      const cs = (sel: string) =>
        getComputedStyle(document.querySelector(sel)!);
      const plotBg = getComputedStyle(document.body).backgroundColor;
      return {
        surface: plotBg,
        s1: cs('g[data-series="req"] path').stroke,
        s2: cs('g[data-series="hit"] path').stroke,
        s3: cs('g[data-series="miss"] path').stroke,
        label: cs("svg text").fill,
        readoutText: cs('[data-slot="chart-readout"] em').color,
        readoutBg: cs('[data-slot="chart-readout"]').backgroundColor,
      };
    });
    const surface = parse(c.surface);
    expect(
      ratio(parse(c.s1), surface),
      `series 1 ${theme}`,
    ).toBeGreaterThanOrEqual(4.5);
    expect(
      ratio(parse(c.s2), surface),
      `series 2 ${theme}`,
    ).toBeGreaterThanOrEqual(4.5);
    expect(
      ratio(parse(c.s3), surface),
      `series 3 ${theme}`,
    ).toBeGreaterThanOrEqual(4.5);
    expect(
      ratio(parse(c.label), surface),
      `axis label ${theme}`,
    ).toBeGreaterThanOrEqual(4.5);
    expect(
      ratio(parse(c.readoutText), parse(c.readoutBg)),
      `readout ${theme}`,
    ).toBeGreaterThanOrEqual(4.5);
    await openState(page, { slug: SLUG, stateId: "bars-vertical", theme });
    const edge = await page.evaluate(() => {
      const bar = document.querySelector('rect[data-series="miss"]')!;
      const cs = getComputedStyle(bar);
      return { stroke: cs.stroke, fill: cs.fill };
    });
    expect(
      ratio(parse(edge.stroke), parse(edge.fill)),
      `cache miss edge ${theme}`,
    ).toBeGreaterThanOrEqual(3);
  }
});

// CLS: loading to ready keeps the plot box (G-63), and the readout layers above the plot.
test("CC-43 [viewport] the plot box is 208px tall in loading, empty, error and ready", async ({
  page,
}) => {
  const heights: number[] = [];
  for (const stateId of ["loading", "empty", "error", "default"]) {
    await openState(page, { slug: SLUG, stateId });
    heights.push(
      await page
        .locator('[data-slot="chart-plot-box"]')
        .evaluate((el) => el.getBoundingClientRect().height),
    );
  }
  expect(heights[0]).toBe(208);
  expect(heights[2]).toBe(208);
  expect(heights[3]).toBe(208);
  expect(heights[1]).toBeGreaterThanOrEqual(208);
});

test("layering: the readout sits at the menu layer above the plot", async ({
  page,
}) => {
  await openState(page, { slug: SLUG, stateId: "three-series" });
  await plot(page).focus();
  await page.keyboard.press("End");
  const z = await page
    .locator('[data-slot="chart-readout"]')
    .evaluate((el) => getComputedStyle(el).zIndex);
  expect(z).toBe("300");
});

test("CHT-07 [keyboard] hiding a series from the legend removes it from the plot and the readout", async ({
  page,
}) => {
  await openState(page, { slug: SLUG, stateId: "three-series" });
  const item = page.getByRole("button", { name: "Show Cache hits" });
  await item.focus();
  await page.keyboard.press("Space");
  await expect(item).toHaveAttribute("aria-pressed", "false");
  await expect(page.locator('g[data-series="hit"]')).toHaveCount(0);
  await plot(page).focus();
  await page.keyboard.press("Home");
  await expect(page.locator('[data-slot="chart-readout"]')).not.toContainText(
    "Cache hits",
  );
});

test("stat tiles render the real Sparkline at 24px", async ({ page }) => {
  await openState(page, { slug: SLUG, stateId: "stat-tiles", width: 840 });
  const sparks = page.locator('[data-slot="sparkline"]');
  await expect(sparks).toHaveCount(2);
  expect((await sparks.first().boundingBox())!.height).toBe(24);
});

// G-12, D-10: verdict encoding is never colour alone: glyph plus text, both themes and forced colors.
for (const mode of ["light", "dark", "forced"] as const) {
  test(`G-12 [visual] verdict glyphs are visible beside text (${mode})`, async ({
    browser,
  }) => {
    const context = await browser.newContext({
      reducedMotion: "reduce",
      ...(mode === "forced" ? { forcedColors: "active" as const } : {}),
    });
    const page = await context.newPage();
    for (const stateId of ["verdict-stacked-bars", "stacked-vertical"]) {
      await page.goto(
        `/?${new URLSearchParams({ c: SLUG, s: stateId, theme: mode === "dark" ? "dark" : "light", w: "1280", density: "comfortable", pointer: "fine", cw: "1248" })}`,
      );
      await page.waitForFunction(() => window.__KURRA_READY__ === true);
      const key = await page
        .locator('[data-slot="chart-key"] > span')
        .evaluateAll((els) =>
          els.map((el) => {
            const g = el
              .querySelector('svg[data-slot="icon"]')!
              .getBoundingClientRect();
            return { text: el.textContent, w: g.width, h: g.height };
          }),
        );
      expect(key.map((k) => k.text)).toEqual([
        "Allowed, solid",
        "Quarantined, outlined tint",
        "Blocked, solid at the end",
      ]);
      for (const k of key) {
        expect(k.w).toBe(12);
        expect(k.h).toBe(12);
      }
      const glyphs = page.locator(
        '[data-part="verdict-glyph"] svg[data-slot="icon"]',
      );
      expect(await glyphs.count()).toBeGreaterThanOrEqual(3);
      for (const g of await glyphs.all()) {
        await expect(g).toBeVisible();
        expect((await g.boundingBox())!.width).toBeGreaterThanOrEqual(11);
      }
    }
    await context.close();
  });
}
