import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("inline-validation");

const SLUG = "inline-validation";
const msg = (page: Page) => page.locator('[data-slot="inline-validation"]');

/** Normalizes any CSS color to [r, g, b] through a canvas. */
async function rgbOf(page: Page, css: string) {
  return page.evaluate((c) => {
    const ctx = document.createElement("canvas").getContext("2d")!;
    ctx.fillStyle = "#000";
    ctx.fillStyle = c;
    ctx.fillRect(0, 0, 1, 1);
    return Array.from(ctx.getImageData(0, 0, 1, 1).data.slice(0, 3));
  }, css);
}
const lum = (rgb: number[]) => {
  const [r, g, b] = rgb.map((v) => {
    const s = (v ?? 0) / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
};
const ratio = (a: number[], b: number[]) => {
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return (hi! + 0.05) / (lo! + 0.05);
};

test.describe("inline-validation browser behavior", () => {
  // P1 VAL-02: directly below the control, never above.
  test("P1 VAL-02 [visual]: the message sits below the control", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "error-after-blur" });
    const input = (await page.locator("input").boundingBox())!;
    const m = (await msg(page).boundingBox())!;
    expect(m.y).toBeGreaterThanOrEqual(input.y + input.height);
    // scaffold slot: card gap (8) plus mt-1 (4)
    expect(m.y - (input.y + input.height)).toBe(12);
    const desc = await page.locator("input").getAttribute("aria-describedby");
    expect(await msg(page).getAttribute("id")).toBe(desc);
  });

  // P2 VAL-04: wraps at 320 and at 200% zoom (160 css px), never clips.
  for (const [vw, vh, name] of [
    [320, 568, "320x568"],
    [160, 284, "200% zoom"],
  ] as const) {
    test(`P2 VAL-04 [viewport]: long message wraps without clipping at ${name}`, async ({
      browser,
    }) => {
      const ctx = await browser.newContext({
        viewport: { width: vw, height: vh },
      });
      const page = await ctx.newPage();
      await openState(page, {
        slug: SLUG,
        stateId: "long-message-wraps",
        width: vw - 2,
      });
      const m = msg(page);
      const info = await m.evaluate((el) => {
        const text = el.querySelector('[data-slot="inline-validation-text"]')!;
        const r = document.createRange();
        r.selectNodeContents(text);
        const t = r.getBoundingClientRect();
        const b = el.getBoundingClientRect();
        return {
          sw: el.scrollWidth,
          cw: el.clientWidth,
          docSw: document.documentElement.scrollWidth,
          docCw: document.documentElement.clientWidth,
          textBottom: t.bottom,
          textRight: t.right,
          boxBottom: b.bottom,
          boxRight: b.right,
          lines: Math.round(t.height / 16),
          overflow: getComputedStyle(text).textOverflow,
        };
      });
      expect(info.sw).toBeLessThanOrEqual(info.cw);
      expect(info.textBottom).toBeLessThanOrEqual(info.boxBottom + 0.5);
      expect(info.textRight).toBeLessThanOrEqual(info.boxRight + 0.5);
      expect(info.lines).toBeGreaterThan(1);
      expect(info.overflow).toBe("clip");
      await ctx.close();
    });
  }

  // P3 VAL-05: only the error tone changes the control border.
  for (const theme of ["light", "dark"] as const) {
    test(`P3 VAL-05 [visual]: control border changes for error only (${theme})`, async ({
      page,
    }) => {
      const border = async (stateId: string) => {
        await openState(page, { slug: SLUG, stateId, theme });
        return page
          .locator("input")
          .evaluate((el) => getComputedStyle(el).borderTopColor);
      };
      const err = await border("error-after-blur");
      const block = await page.evaluate(() =>
        getComputedStyle(document.documentElement).getPropertyValue(
          "--verdict-block",
        ),
      );
      expect(await rgbOf(page, err)).toEqual(await rgbOf(page, block));
      for (const id of ["warning", "pending", "success", "default-with-help"]) {
        expect(await border(id)).not.toBe(err);
      }
    });
  }

  // P4 G-07, G-08: forced colors and more contrast keep glyph and text.
  test("P4 G-07 G-08 [visual]: forced colors and contrast more keep glyph and text visible", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "error-after-blur" });
    const before = await msg(page).evaluate((el) => getComputedStyle(el).color);
    await page.emulateMedia({ forcedColors: "active" });
    await page.waitForTimeout(100);
    const forced = await msg(page).evaluate((el) => {
      const svg = el.querySelector("svg")!;
      const text = el.querySelector('[data-slot="inline-validation-text"]')!;
      const b = svg.getBoundingClientRect();
      return {
        stroke: getComputedStyle(svg).stroke,
        color: getComputedStyle(el).color,
        textColor: getComputedStyle(text).color,
        w: b.width,
        h: b.height,
        vis: getComputedStyle(svg).visibility,
      };
    });
    expect(forced.w).toBe(12);
    expect(forced.h).toBe(12);
    expect(forced.vis).toBe("visible");
    expect(forced.stroke).toBe(forced.color);
    expect(forced.textColor).toBe(forced.color);
    await expect(msg(page)).toBeVisible();
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    await page.waitForTimeout(100);
    expect(await msg(page).evaluate((el) => getComputedStyle(el).color)).toBe(
      before,
    );
    await expect(msg(page).locator("svg")).toBeVisible();
  });

  // P5 G-32: the spinner is static under reduced motion.
  test("P5 G-32 [visual]: reduced motion stops the spinner", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "pending" });
    const name = () =>
      msg(page)
        .locator("svg")
        .evaluate((el) => getComputedStyle(el).animationName);
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await page.waitForTimeout(100);
    expect(await name()).not.toBe("none");
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.waitForTimeout(100);
    expect(await name()).toBe("none");
  });

  // P8 part 7: the 5.3 contrast pairs on --bg-surface and --bg-raised, both themes.
  for (const theme of ["light", "dark"] as const) {
    test(`P8 5.3 [contrast]: tone text passes 4.5 on surface and raised (${theme})`, async ({
      page,
    }) => {
      const tones = [
        ["error-after-blur", 6.4],
        ["warning", 6.2],
        ["success", 6.0],
        ["pending", 6.8],
      ] as const;
      for (const [stateId, min] of tones) {
        await openState(page, { slug: SLUG, stateId, theme });
        const fg = await rgbOf(
          page,
          await msg(page).evaluate((el) => getComputedStyle(el).color),
        );
        for (const token of ["--bg-surface", "--bg-raised"]) {
          const bg = await rgbOf(
            page,
            await page.evaluate(
              (t) =>
                getComputedStyle(document.documentElement)
                  .getPropertyValue(t)
                  .trim(),
              token,
            ),
          );
          const r = ratio(fg, bg);
          expect(r, `${stateId} on ${token} ${theme}`).toBeGreaterThanOrEqual(
            token === "--bg-surface" ? min : 4.5,
          );
        }
      }
    });
  }
});
