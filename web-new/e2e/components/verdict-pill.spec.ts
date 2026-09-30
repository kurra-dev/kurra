import { readFileSync } from "node:fs";
import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("verdict-pill");

const VERDICTS = ["allowed", "quarantined", "blocked", "scanning"] as const;
const open = (
  page: Page,
  stateId: string,
  theme: "light" | "dark" = "light",
  width = 840,
) => openState(page, { slug: "verdict-pill", stateId, theme, width });

const box = (page: Page, row: string, variant: string) =>
  page
    .locator(
      `[data-row="${row}"] [data-slot="verdict-pill"][data-variant="${variant}"]`,
    )
    .boundingBox();

test.describe("verdict-pill browser behavior", () => {
  test("P1 P6 VDP-01 G-83 [visual]: heights are 20, 24, 16 and identical across verdicts; glyph is a 16px box", async ({
    page,
  }) => {
    await open(page, "matrix");
    const expected = {
      standard: 20,
      header: 24,
      glyph: 16,
      attention: 20,
    } as const;
    for (const [variant, h] of Object.entries(expected)) {
      const heights = new Set<number>();
      for (const verdict of VERDICTS) {
        const b = await box(page, verdict, variant);
        heights.add(b?.height ?? -1);
        if (variant === "glyph") expect(b?.width).toBe(16);
      }
      expect([...heights], `${variant} heights`).toEqual([h]);
    }
    // Same-size in every verdict: a glyph pill and its box match across all four (no jump on change).
    const widths = new Set<number>();
    for (const verdict of VERDICTS)
      widths.add((await box(page, verdict, "glyph"))?.width ?? -1);
    expect(widths.size).toBe(1);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P2 VDP-06 [contrast] ${theme}: pill text on its own tint is at least 5.0`, async ({
      page,
    }) => {
      await open(page, "matrix", theme);
      const ratios = await page.evaluate(() => {
        const lum = (c: string) => {
          const [r, g, b] = (c.match(/[\d.]+/g) ?? [])
            .slice(0, 3)
            .map(Number)
            .map((v) => {
              const s = (v ?? 0) / 255;
              return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
            });
          return 0.2126 * (r ?? 0) + 0.7152 * (g ?? 0) + 0.0722 * (b ?? 0);
        };
        return ["allowed", "quarantined", "blocked", "scanning"].map((v) => {
          const el = document.querySelector<HTMLElement>(
            `[data-row="${v}"] [data-slot="verdict-pill"][data-variant="standard"]`,
          )!;
          const cs = getComputedStyle(el);
          const a = lum(cs.color);
          const b = lum(cs.backgroundColor);
          return [
            v,
            (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05),
          ] as const;
        });
      });
      for (const [v, ratio] of ratios)
        expect(ratio, `${v} ${theme}`).toBeGreaterThanOrEqual(5.0);
    });
  }

  test("P3 VDP-08 VDP-09 [visual]: the pill leads the row; the label never truncates; the reason clamps to 2 lines", async ({
    page,
  }) => {
    await open(page, "row-clamp");
    const wideRow = page.locator('[data-row="wide"]');
    const wideBox = await wideRow.boundingBox();
    const wide = await wideRow
      .locator('[data-slot="verdict-pill"]')
      .boundingBox();
    expect(wide?.x).toBe(wideBox?.x); // leading edge
    const label = wideRow.locator('[data-slot="verdict-pill-label"]');
    expect(await label.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(
      true,
    );
    const clamp = wideRow.locator(".line-clamp-2");
    const lines = await clamp.evaluate((el) => {
      const lh = parseFloat(getComputedStyle(el).lineHeight);
      return {
        rows: Math.round(el.getBoundingClientRect().height / lh),
        clipped: el.scrollHeight > el.clientHeight,
      };
    });
    expect(lines).toEqual({ rows: 2, clipped: true });

    // A 100px host: the pill keeps its natural width, the label is whole (no ellipsis, no shrink).
    const narrow = page.locator(
      '[data-row="narrow"] [data-slot="verdict-pill"]',
    );
    const nb = await narrow.boundingBox();
    const natural = await page.evaluate(() => {
      const pill = document.querySelector<HTMLElement>(
        '[data-row="narrow"] [data-slot="verdict-pill"]',
      )!;
      const l = pill.querySelector<HTMLElement>(
        '[data-slot="verdict-pill-label"]',
      )!;
      return {
        textOverflow: getComputedStyle(l).textOverflow,
        fits: l.scrollWidth <= l.clientWidth,
        pillFits: pill.scrollWidth <= pill.clientWidth,
      };
    });
    expect(natural).toEqual({
      textOverflow: "clip",
      fits: true,
      pillFits: true,
    });
    expect(nb?.width).toBeGreaterThan(84);
  });

  test("P4 G-07 G-08 [visual]: prefers-contrast more gives a 1px border; forced colors drop the fill and keep glyph, label and border", async ({
    page,
  }) => {
    await open(page, "matrix");
    const pill = page.locator(
      '[data-row="blocked"] [data-slot="verdict-pill"][data-variant="standard"]',
    );
    const border = () =>
      pill.evaluate((el) => getComputedStyle(el).borderTopWidth);
    expect(await border()).toBe("0px");
    await page.emulateMedia({ contrast: "more" });
    expect(await border()).toBe("1px");
    await page.emulateMedia({
      contrast: "no-preference",
      forcedColors: "active",
    });
    const fc = await pill.evaluate((el) => {
      const cs = getComputedStyle(el);
      const canvas = getComputedStyle(document.body).backgroundColor;
      return {
        border: cs.borderTopWidth,
        borderStyle: cs.borderTopStyle,
        bg: cs.backgroundColor,
        canvas,
        glyph: !!el.querySelector("svg"),
        label: el.textContent,
      };
    });
    expect(fc.border).toBe("1px");
    expect(fc.borderStyle).toBe("solid");
    expect(fc.glyph).toBe(true);
    expect(fc.label).toBe("Blocked");
    expect(fc.bg).toMatch(/, 0\)$/); // transparent: the tint is dropped
  });

  test("P5 G-32 G-87 [visual]: the scanning glyph rotates once per 2.4s, is static under reduced motion; keyframes have from and to", async ({
    page,
  }) => {
    await open(page, "matrix");
    const svg = page.locator(
      '[data-row="scanning"] [data-variant="standard"] svg',
    );
    await page.emulateMedia({ reducedMotion: "reduce" });
    expect(await svg.evaluate((el) => getComputedStyle(el).animationName)).toBe(
      "none",
    );
    await page.emulateMedia({ reducedMotion: "no-preference" });
    const anim = await svg.evaluate((el) => {
      const cs = getComputedStyle(el);
      return {
        name: cs.animationName,
        duration: cs.animationDuration,
        count: cs.animationIterationCount,
        running: el.getAnimations().length,
      };
    });
    expect(anim).toEqual({
      name: "vdp-rotate",
      duration: "2.4s",
      count: "infinite",
      running: 1,
    });
    const keyTexts = await page.evaluate(() => {
      for (const sheet of document.styleSheets) {
        for (const rule of sheet.cssRules) {
          if (rule instanceof CSSKeyframesRule && rule.name === "vdp-rotate") {
            return [...rule.cssRules].map(
              (r) => (r as CSSKeyframeRule).keyText,
            );
          }
        }
      }
      return [];
    });
    expect(keyTexts).toEqual(["0%", "100%"]);
    const src = readFileSync(
      "src/components/verdict-pill/verdict-pill.css",
      "utf8",
    );
    expect(src).toMatch(/from\s*\{/);
    expect(src).toMatch(/to\s*\{/);
    expect(src).not.toMatch(/translate/);
    // The non-scanning glyphs never animate.
    const other = page.locator(
      '[data-row="allowed"] [data-variant="standard"] svg',
    );
    expect(
      await other.evaluate((el) => getComputedStyle(el).animationName),
    ).toBe("none");
  });

  test("V3 VDP-07 [keyboard]: Tab never lands on a pill", async ({ page }) => {
    await open(page, "matrix");
    await page.keyboard.press("Tab");
    expect(
      await page.evaluate(
        () =>
          document.activeElement === document.body ||
          !document.activeElement?.closest('[data-slot="verdict-pill"]'),
      ),
    ).toBe(true);
    expect(
      await page.locator('[data-slot="verdict-pill"][tabindex]').count(),
    ).toBe(0);
  });

  test("V7 CC-42 G-83 [visual]: a loading pill keeps its 84 by 20 box, shows a skeleton after 300ms, never a verdict", async ({
    page,
  }) => {
    await open(page, "loading-live");
    const pill = page.locator('[data-row="live"] [data-slot="verdict-pill"]');
    const size = async () => {
      const b = await pill.boundingBox();
      return [b?.width, b?.height];
    };
    expect(await pill.getAttribute("aria-busy")).toBe("true");
    expect(await size()).toEqual([84, 20]);
    await expect(pill.locator('[data-slot="skeleton"]')).toBeVisible({
      timeout: 2000,
    });
    expect(await size()).toEqual([84, 20]);
    expect(await pill.textContent()).not.toContain("Blocked");
  });

  test("P1 [visual]: the verdict pill has the same box in compact and comfortable, on a coarse pointer too (touch does not enlarge)", async ({
    browser,
  }) => {
    const heights: number[] = [];
    for (const density of ["comfortable", "compact"]) {
      const ctx = await browser.newContext({ hasTouch: true });
      const page = await ctx.newPage();
      await openState(page, {
        slug: "verdict-pill",
        stateId: "matrix",
        density,
      });
      const b = await page
        .locator(
          '[data-row="allowed"] [data-slot="verdict-pill"][data-variant="standard"]',
        )
        .boundingBox();
      heights.push(b?.height ?? -1);
      await ctx.close();
    }
    expect(heights).toEqual([20, 20]);
  });
});
