import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("tag");

const probe = (n: string) => `[data-probe="${n}"]`;
const open = (page: Page, stateId: string, theme: "light" | "dark" = "light") =>
  openState(page, { slug: "tag", stateId, theme });
const box = (page: Page, sel: string) =>
  page
    .locator(sel)
    .first()
    .evaluate((el) => {
      const r = el.getBoundingClientRect();
      return { x: r.x, y: r.y, width: r.width, height: r.height };
    });
const removeOf = (name: string) => `${probe(name)} [data-slot="icon-button"]`;

function lum(rgb: string): number {
  const [r, g, b] = (rgb.match(/[\d.]+/g) ?? [])
    .slice(0, 3)
    .map(Number) as number[];
  const f = (c: number) => {
    const v = c / 255;
    return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
}
const ratio = (a: string, b: string) => {
  const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
  return (x! + 0.05) / (y! + 0.05);
};

test.describe("tag browser behavior", () => {
  test("P2 TAG-02 [viewport]: a fine pointer has a 24 by 24 remove button in a 24 px tag", async ({
    page,
  }) => {
    await open(page, "live-tags");
    const tag = await box(page, probe("rest"));
    const rm = await box(page, removeOf("rest"));
    expect(tag.height).toBe(24);
    expect(rm.width).toBe(24);
    expect(rm.height).toBe(24);
  });

  test("P2 TAG-02 [viewport]: a coarse pointer has a 44 by 44 remove button in a 44 px tag", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await open(page, "live-tags");
    const tag = await box(page, probe("rest"));
    const rm = await box(page, removeOf("rest"));
    expect(tag.height).toBe(44);
    expect(rm.width).toBe(44);
    expect(rm.height).toBe(44);
    // One per line: the second tag sits below the first.
    const second = await box(page, probe("second"));
    expect(second.y).toBeGreaterThanOrEqual(tag.y + tag.height);
    await ctx.close();
  });

  test("P3 TAG-07 [visual]: a very long value wraps the row, the tag never truncates", async ({
    page,
  }) => {
    await open(page, "live-long");
    const short = await box(page, probe("short"));
    const long = await box(page, probe("long"));
    expect(long.y).toBeGreaterThan(short.y);
    const r = await page.locator(probe("long")).evaluate((el) => {
      const c = getComputedStyle(el);
      return {
        fits: el.scrollWidth <= el.clientWidth,
        overflow: c.overflow,
        ellipsis: c.textOverflow,
        white: c.whiteSpace,
        height: el.getBoundingClientRect().height,
      };
    });
    expect(r.fits).toBe(true);
    expect(r.ellipsis).toBe("clip");
    expect(r.overflow).toBe("visible");
    expect(r.white).toBe("nowrap");
    expect(r.height).toBe(24);
  });

  test("P4 G-27 to G-30 [keyboard]: a 2px brand ring on the remove button and on the tag stop", async ({
    page,
  }) => {
    await open(page, "live-tags");
    const ring = (sel: string) =>
      page
        .locator(sel)
        .first()
        .evaluate((el) => {
          const c = getComputedStyle(el);
          return { w: c.outlineWidth, s: c.outlineStyle, c: c.outlineColor };
        });
    const brand = await page.evaluate(() => {
      const d = document.createElement("i");
      d.style.color = "var(--brand)";
      document.body.append(d);
      const c = getComputedStyle(d).color;
      d.remove();
      return c;
    });
    await page.keyboard.press("Tab");
    await expect(page.locator(removeOf("rest"))).toBeFocused();
    const r = await ring(removeOf("rest"));
    expect(r).toEqual({ w: "2px", s: "solid", c: brand });
    // Tab order: rest, second, invalid, unavailable, then the tag stop (its remove is out of the order).
    for (let i = 0; i < 4; i++) await page.keyboard.press("Tab");
    await expect(page.locator(probe("stop"))).toBeFocused();
    const t = await ring(probe("stop"));
    expect(t).toEqual({ w: "2px", s: "solid", c: brand });
    await page.keyboard.press("Tab");
    await expect(page.locator(removeOf("stop"))).not.toBeFocused();
  });

  test("P5 G-83 [visual]: the tag box does not change across rest, hover, active, invalid, unavailable and loading", async ({
    page,
  }) => {
    await open(page, "live-tags");
    const rest = await box(page, probe("rest"));
    await page.locator(removeOf("rest")).hover();
    const hover = await box(page, probe("rest"));
    await page.mouse.down();
    const active = await box(page, probe("rest"));
    await page.mouse.up();
    expect(hover).toEqual(rest);
    expect(active).toEqual(rest);
    const un = await box(page, probe("unavailable"));
    expect(un.height).toBe(rest.height);
    // The specimen draws the dashed edge outside the padding: 2px wider, same height (HANDOFFS, spec feedback).
    expect(un.width - rest.width).toBe(2);
    const inv = await box(page, probe("invalid"));
    expect(inv.height).toBe(rest.height);
    await page.waitForTimeout(400);
    const load = await box(page, probe("loading"));
    expect(load.height).toBe(rest.height);
    expect(load.width).toBe(80);
  });

  test("P6 G-07 G-08 [visual]: forced colors keep the tag edge, the invalid glyph, the dashed edge and the ring", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await open(page, "live-tags");
    const edge = (sel: string) =>
      page
        .locator(sel)
        .first()
        .evaluate((el) => {
          const c = getComputedStyle(el);
          return {
            w: c.borderTopWidth,
            s: c.borderTopStyle,
            c: c.borderTopColor,
          };
        });
    const rest = await edge(probe("rest"));
    expect(rest.w).toBe("1px");
    expect(rest.c).not.toBe("rgba(0, 0, 0, 0)");
    const inv = await edge(probe("invalid"));
    expect(inv.w).toBe("1px");
    expect(inv.s).toBe("solid");
    const glyph = await page
      .locator(`${probe("invalid")} svg`)
      .first()
      .evaluate((el) => {
        const r = el.getBoundingClientRect();
        return { w: r.width, h: r.height, v: getComputedStyle(el).visibility };
      });
    expect(glyph).toEqual({ w: 12, h: 12, v: "visible" });
    expect((await edge(probe("unavailable"))).s).toBe("dashed");
    await page.keyboard.press("Tab");
    const ring = await page
      .locator(removeOf("rest"))
      .evaluate((el) => getComputedStyle(el).outlineStyle);
    expect(ring).toBe("solid");
  });

  test("P7 G-85 [viewport]: adjacent tags are 8px apart", async ({ page }) => {
    await open(page, "live-tags");
    const a = await box(page, probe("rest"));
    const b = await box(page, probe("second"));
    expect(b.x - (a.x + a.width)).toBe(8);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P8 contrast pairs (${theme}): label, remove glyph, remove hover, invalid edge`, async ({
      page,
    }) => {
      await open(page, "live-tags", theme);
      const colors = (sel: string) =>
        page
          .locator(sel)
          .first()
          .evaluate((el) => {
            const c = getComputedStyle(el);
            return {
              fg: c.color,
              bg: c.backgroundColor,
              edge: c.borderTopColor,
            };
          });
      const tag = await colors(probe("rest"));
      const label = tag;
      expect(ratio(label.fg, tag.bg)).toBeGreaterThanOrEqual(
        theme === "light" ? 15.7 - 0.05 : 13.4 - 0.05,
      );
      const rm = await colors(removeOf("rest"));
      expect(ratio(rm.fg, tag.bg)).toBeGreaterThanOrEqual(6.11 - 0.05);
      await page.locator(removeOf("rest")).hover();
      const hov = await colors(removeOf("rest"));
      expect(ratio(hov.fg, hov.bg)).toBeGreaterThanOrEqual(
        theme === "light" ? 15.13 - 0.05 : 16.45 - 0.05,
      );
      const inv = await colors(probe("invalid"));
      const surface = await colors(probe("surface"));
      expect(ratio(inv.edge, surface.bg)).toBeGreaterThanOrEqual(
        theme === "light" ? 6.55 - 0.05 : 7.25 - 0.05,
      );
    });
  }
});
