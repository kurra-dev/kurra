import { expect, test, type Page } from "@playwright/test";

import {
  expectNoAxeViolations,
  visualSuite,
  type Theme,
} from "../support/visual";

visualSuite("field");

const SLUG = "field";
// The cell is as wide as the stage content box, like a lone cell in the specimen grid.
const open = async (
  page: Page,
  stateId: string,
  width = 840,
  theme: Theme = "light",
) => {
  await page.goto(
    `/?${new URLSearchParams({ c: SLUG, s: stateId, theme, w: String(width), density: "comfortable", cw: String(width - 32) })}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
};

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

/** Layout facts of one Field: label above control, nothing clipped or truncated. */
async function facts(page: Page) {
  return page.evaluate(() => {
    const q = (s: string) => document.querySelector(s) as HTMLElement | null;
    const label = q('[data-slot="field-label"]')!;
    const control = q("input")!;
    const msg = q(
      '[data-slot="field-description"], [data-slot="field-error"]',
    )!;
    const root = q('[data-slot="field"]')!;
    const lh = (el: HTMLElement) => parseFloat(getComputedStyle(el).lineHeight);
    const lines = (el: HTMLElement) =>
      Math.round(el.getBoundingClientRect().height / lh(el));
    const lb = label.getBoundingClientRect();
    const cb = control.getBoundingClientRect();
    const mb = msg.getBoundingClientRect();
    const overflow = (el: HTMLElement) => ({
      sw: el.scrollWidth,
      cw: el.clientWidth,
      to: getComputedStyle(el).textOverflow,
    });
    return {
      labelAbove: lb.bottom <= cb.top,
      msgBelow: mb.top >= cb.bottom,
      label: overflow(label),
      msg: overflow(msg),
      root: overflow(root),
      docSw: document.documentElement.scrollWidth,
      docCw: document.documentElement.clientWidth,
      labelLines: lines(label),
      msgLines: lines(msg),
      msgLh: lh(msg),
      msgHeight: mb.height,
      rootRight: root.getBoundingClientRect().right,
      labelRight: Math.max(
        ...[...label.children].map((c) => c.getBoundingClientRect().right),
        lb.right,
      ),
    };
  });
}

test.describe("field browser behavior", () => {
  // P1 FLD-01, FLD-06: label above at every width; label, Optional, help and error wrap, never truncate.
  for (const vp of [359, 360, 479, 480]) {
    for (const stateId of ["wrap-help", "wrap-error"]) {
      test(`P1 FLD-01 FLD-06 [viewport]: ${stateId} at vp ${vp}`, async ({
        page,
      }) => {
        await open(page, stateId, vp + 32);
        const f = await facts(page);
        expect(f.labelAbove).toBe(true);
        expect(f.msgBelow).toBe(true);
        expect(f.label.sw).toBeLessThanOrEqual(f.label.cw);
        expect(f.msg.sw).toBeLessThanOrEqual(f.msg.cw);
        expect(f.root.sw).toBeLessThanOrEqual(f.root.cw);
        expect(f.label.to).not.toBe("ellipsis");
        expect(f.msg.to).not.toBe("ellipsis");
        expect(f.labelRight).toBeLessThanOrEqual(f.rootRight + 0.5);
        expect(f.docSw).toBeLessThanOrEqual(f.docCw);
      });
    }
  }

  test("P1 FLD-06 [viewport]: help stays within 2 lines at 640px", async ({
    page,
  }) => {
    await open(page, "wrap-help", 640 + 32);
    const f = await facts(page);
    expect(f.msgLines).toBeLessThanOrEqual(2);
    expect(f.msgLines).toBeGreaterThanOrEqual(2);
  });

  // P2 FLD-06, G-78: 200% zoom is a 160 css px viewport.
  test("P2 FLD-06 G-78 [viewport]: no clipping at 200% zoom", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      viewport: { width: 160, height: 284 },
    });
    const page = await ctx.newPage();
    for (const stateId of ["wrap-help", "wrap-error"]) {
      await open(page, stateId, 158);
      const f = await facts(page);
      expect(f.labelAbove).toBe(true);
      expect(f.label.sw).toBeLessThanOrEqual(f.label.cw);
      expect(f.msg.sw).toBeLessThanOrEqual(f.msg.cw);
      expect(f.labelLines).toBeGreaterThan(1);
      expect(f.msgLines).toBeGreaterThan(2);
    }
    await ctx.close();
  });

  // P3 FLD-03, FLD-07: the error uses the block color with glyph and text; a valid field has no green.
  for (const theme of ["light", "dark"] as const) {
    test(`P3 FLD-03 FLD-07 [visual]: error glyph, text and no success styling (${theme})`, async ({
      page,
    }) => {
      await open(page, "error-replaces-help", 840, theme);
      const err = page.locator('[data-slot="field-error"]');
      await expect(err.locator("svg")).toBeVisible();
      await expect(err).toContainText("Names can't contain spaces");
      const block = await page.evaluate(() =>
        getComputedStyle(document.documentElement).getPropertyValue(
          "--verdict-block",
        ),
      );
      expect(
        await rgbOf(
          page,
          await err.evaluate((el) => getComputedStyle(el).color),
        ),
      ).toEqual(await rgbOf(page, block));
      await open(page, "default-with-help", 840, theme);
      const allow = await page.evaluate(() =>
        getComputedStyle(document.documentElement).getPropertyValue(
          "--verdict-allow",
        ),
      );
      const border = await page
        .locator("input")
        .evaluate((el) => getComputedStyle(el).borderTopColor);
      expect(await rgbOf(page, border)).not.toEqual(await rgbOf(page, allow));
      await expect(page.locator('[data-slot="field"] svg')).toHaveCount(0);
    });
  }

  // P4 G-07, G-08: forced colors and more contrast keep glyph and text.
  test("P4 G-07 G-08 [visual]: forced colors and contrast more keep the error glyph and text", async ({
    page,
  }) => {
    await open(page, "error-replaces-help");
    const err = page.locator('[data-slot="field-error"]');
    await page.emulateMedia({ forcedColors: "active" });
    await page.waitForTimeout(100);
    await expect(err).toBeVisible();
    await expect(err.locator("svg")).toBeVisible();
    const info = await err.evaluate((el) => {
      const svg = el.querySelector("svg")!;
      return {
        stroke: getComputedStyle(svg).stroke,
        color: getComputedStyle(el).color,
        text: el.textContent,
      };
    });
    expect(info.stroke).toBe(info.color);
    expect(info.text).toContain("Names can't contain spaces");
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    await page.waitForTimeout(100);
    await expect(err.locator("svg")).toBeVisible();
    await expect(err).toContainText("Try ci-token");
  });

  // P5 G-32: reduced motion leaves no running animation or transition in the field.
  test("P5 G-32 [visual]: reduced motion", async ({ page }) => {
    await open(page, "validating-async");
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.waitForTimeout(100);
    const info = await page.evaluate(() => {
      const els = [
        ...document.querySelectorAll<HTMLElement>(
          '[data-slot="field"], [data-slot="field"] *',
        ),
      ];
      return els.map((el) => {
        const cs = getComputedStyle(el);
        return {
          anim: cs.animationName,
          trans: parseFloat(cs.transitionDuration) || 0,
        };
      });
    });
    for (const i of info) {
      expect(i.anim).toBe("none");
      expect(i.trans).toBe(0);
    }
  });

  // P6 G-27 to G-30: label click focuses the control with a ring; Tab order; blur timing in a real browser.
  test("P6 G-27 G-30 [keyboard]: clicking the label focuses the control with a ring", async ({
    page,
  }) => {
    await open(page, "demo");
    await page.locator('[data-slot="field-label"]').click();
    const input = page.locator("input");
    await expect(input).toBeFocused();
    const outline = await input.evaluate(
      (el) => getComputedStyle(el).outlineWidth,
    );
    expect(parseFloat(outline)).toBeGreaterThan(0);
  });

  test("P6 G-31 [keyboard]: Tab goes to the control, then the next control, never to the label", async ({
    page,
  }) => {
    await open(page, "demo");
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(page.locator("input")).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(
      page.getByRole("button", { name: "Next control" }),
    ).toBeFocused();
  });

  test("P6 FLD-04 [keyboard]: no error while typing, error on blur, live afterwards", async ({
    page,
  }) => {
    await open(page, "demo");
    const input = page.locator("input");
    const err = page.locator('[data-slot="field-error"]');
    await input.click();
    await page.keyboard.type("ci token");
    await expect(err).toHaveCount(0);
    await page.keyboard.press("Tab");
    await expect(err).toBeVisible();
    await expect(input).toHaveAttribute("aria-invalid", "true");
    await input.click();
    await page.keyboard.press("End");
    for (let i = 0; i < 6; i++) await page.keyboard.press("Backspace");
    await page.keyboard.type("-x");
    await expect(err).toHaveCount(0);
    await expect(input).not.toHaveAttribute("aria-invalid", "true");
  });

  // P7 G-21, G-82: coarse pointer, control 44px, message below the control and reachable with a short viewport.
  test("P7 G-21 G-82 [viewport]: touch control is 44px and the message stays below it", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      hasTouch: true,
      viewport: { width: 390, height: 300 },
    });
    const page = await ctx.newPage();
    await open(page, "wrap-error", 390);
    const input = page.locator('[data-slot="text-input"]');
    const box = (await input.boundingBox())!;
    expect(box.height).toBe(44);
    await page.locator("input").focus();
    const msg = page.locator('[data-slot="field-error"]');
    await msg.scrollIntoViewIfNeeded();
    const m = (await msg.boundingBox())!;
    const c = (await input.boundingBox())!;
    expect(m.y).toBeGreaterThanOrEqual(c.y + c.height);
    await expect(msg).toBeInViewport();
    await ctx.close();
  });

  // P8 axe on the browser fixtures in both themes.
  for (const theme of ["light", "dark"] as const) {
    for (const stateId of ["demo", "wrap-error", "group", "check-row"]) {
      test(`P8 FLD-01 FLD-02 FLD-05 [axe]: ${stateId} (${theme})`, async ({
        page,
      }) => {
        await open(page, stateId, 840, theme);
        await expectNoAxeViolations(page);
      });
    }
  }

  // P9 5.3 pairs on --bg-surface and --bg-raised.
  for (const theme of ["light", "dark"] as const) {
    test(`P9 FLD-08 5.3 [contrast]: label, help and error pairs (${theme})`, async ({
      page,
    }) => {
      const pairs = [
        ['[data-slot="field-label"]', 15, "default-with-help"],
        ['[data-slot="field-description"]', 6.9, "default-with-help"],
        ['[data-slot="field-error"]', 6.5, "error-replaces-help"],
      ] as const;
      for (const [sel, min, stateId] of pairs) {
        await open(page, stateId, 840, theme);
        const fg = await rgbOf(
          page,
          await page.locator(sel).evaluate((el) => getComputedStyle(el).color),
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
          expect(
            ratio(fg, bg),
            `${sel} on ${token} ${theme}`,
          ).toBeGreaterThanOrEqual(token === "--bg-surface" ? min : 4.5);
        }
      }
    });
  }

  // Group and check-row layout facts.
  test("FLD-01 variants: group is a fieldset with a legend; check-row puts the label beside the control", async ({
    page,
  }) => {
    await open(page, "group");
    await expect(
      page.getByRole("group", { name: "Access scope" }),
    ).toBeVisible();
    await open(page, "check-row");
    const c = (await page.getByRole("checkbox").boundingBox())!;
    const l = (await page.locator('[data-slot="field-label"]').boundingBox())!;
    expect(l.x).toBeGreaterThan(c.x + c.width);
  });
});
