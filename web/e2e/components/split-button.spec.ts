import { expect, test, type Page } from "@playwright/test";
import { PNG } from "pngjs";

import { openState, visualSuite } from "../support/visual";

visualSuite("split-button");

const SLUG = "split-button";
const root = '[data-slot="split-button"]';
const main = '[data-slot="split-button-main"]';
const trig = '[data-slot="split-button-trigger"]';
const menu = '[data-slot="dropdown-menu-content"]';
const open = (page: Page, stateId: string, extra = {}) =>
  openState(page, { slug: SLUG, stateId, ...extra });
type Box = { x: number; y: number; w: number; h: number; r: number; b: number };
const box = (page: Page, sel: string): Promise<Box> =>
  page
    .locator(sel)
    .first()
    .evaluate((el) => {
      const r = el.getBoundingClientRect();
      return {
        x: r.x,
        y: r.y,
        w: r.width,
        h: r.height,
        r: r.right,
        b: r.bottom,
      };
    });
const settled = async (page: Page) => {
  await expect(page.locator(menu)).toBeVisible();
  await expect
    .poll(() =>
      page.locator(menu).evaluate((el) => getComputedStyle(el).visibility),
    )
    .toBe("visible");
  await page.evaluate(
    () =>
      new Promise<void>((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
      ),
  );
};

test.describe("split-button browser behavior", () => {
  // P1 SPB-01: the box is identical open or closed, in both densities and themes.
  for (const theme of ["light", "dark"] as const) {
    for (const density of ["comfortable", "compact"]) {
      for (const stateId of ["live-primary", "live-secondary"]) {
        test(`P1 SPB-01 [visual]: ${stateId} box is equal open or closed [${theme}, ${density}]`, async ({
          page,
        }) => {
          await open(page, stateId, { theme, density });
          const closed = await box(page, root);
          const chevron = await box(page, trig);
          expect(closed.h).toBe(density === "compact" ? 28 : 32);
          expect(chevron.w).toBe(chevron.h);
          await page.locator(trig).click();
          await settled(page);
          const opened = await box(page, root);
          expect(opened).toEqual(closed);
          expect(await box(page, trig)).toEqual(chevron);
          await expect(page.locator(trig)).toHaveAttribute(
            "aria-expanded",
            "true",
          );
        });
      }
    }
  }

  // P2 fragment part 11: the root is full width under 480 (consumer class), the chevron keeps its square.
  for (const vp of [479, 480, 719, 720]) {
    test(`P2 [viewport]: vp ${vp} ${vp < 480 ? "is full width with a sheet menu" : "is inline with a popover menu"}`, async ({
      page,
    }) => {
      await open(page, "live-full", { width: vp + 32 });
      const g = await box(page, root);
      const c = await box(page, trig);
      if (vp < 480) expect(Math.abs(g.w - vp)).toBeLessThan(1);
      else expect(g.w).toBeLessThan(vp - 100);
      expect(c.w).toBe(c.h);
      await page.locator(trig).click();
      const popup = page.locator(menu);
      await expect(popup).toBeVisible();
      await expect(popup).toHaveAttribute("role", vp < 480 ? "dialog" : "menu");
      await page.keyboard.press("Escape");
    });
  }

  // P3 SPB-07, R-37: geometry of the menu against the whole control.
  test("P3 SPB-07 [visual]: the menu is at least as wide as the whole control, at most --menu-w, left edge on the control's outer edge, 4px below", async ({
    page,
  }) => {
    await open(page, "live-secondary");
    await page.locator(trig).click();
    await settled(page);
    const g = await box(page, root);
    const c = await box(page, trig);
    const m = await box(page, menu);
    const maxW = await page.evaluate(() =>
      parseFloat(
        getComputedStyle(document.documentElement).getPropertyValue("--menu-w"),
      ),
    );
    expect(c.x).toBeGreaterThan(g.x);
    expect(Math.abs(m.x - g.x)).toBeLessThanOrEqual(1);
    expect(m.w).toBeGreaterThanOrEqual(g.w - 0.5);
    expect(m.w).toBeLessThanOrEqual(maxW + 0.5);
    expect(Math.abs(m.y - (g.b + 4))).toBeLessThanOrEqual(1);
    const w = await page
      .locator(menu)
      .evaluate((el) => el.style.getPropertyValue("--x-split-button-w"));
    expect(parseFloat(w)).toBeCloseTo(g.w, 0);
  });

  test("P3 SPB-07 [visual]: with align end the menu's right edge is the control's right edge", async ({
    page,
  }) => {
    await open(page, "live-end");
    await page.locator(trig).click();
    await settled(page);
    const g = await box(page, root);
    const m = await box(page, menu);
    expect(Math.abs(m.r - g.r)).toBeLessThanOrEqual(1);
  });

  test("P3 SPB-07 [visual]: the menu is as wide as the control when its items are narrower", async ({
    page,
  }) => {
    await open(page, "live-secondary", { width: 1280 });
    await page.locator(root).evaluate((el) => {
      el.querySelector<HTMLElement>(
        '[data-slot="split-button-main"]',
      )!.style.minWidth = "260px";
    });
    await page.locator(trig).click();
    await settled(page);
    const g = await box(page, root);
    const m = await box(page, menu);
    expect(g.w).toBeGreaterThan(280);
    expect(Math.abs(m.w - g.w)).toBeLessThanOrEqual(1);
  });

  test("P3 SPB-07 [visual]: the menu flips upward near the bottom edge", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1000, height: 700 });
    await open(page, "live-bottom", { width: 968 });
    await page.locator(trig).click();
    await settled(page);
    const g = await box(page, root);
    const m = await box(page, menu);
    expect(m.b).toBeLessThanOrEqual(g.y + 1);
  });

  test("P3 SPB-07 [visual]: inside a dialog the menu sits above it", async ({
    page,
  }) => {
    await open(page, "live-dialog");
    await page.locator(trig).click();
    await settled(page);
    const z = await page.evaluate(() => {
      const zi = (sel: string) =>
        parseInt(getComputedStyle(document.querySelector(sel)!).zIndex, 10);
      return {
        menu: zi('[data-slot="dropdown-menu-content"]'),
        dialog: zi('[role="dialog"]'),
      };
    });
    expect(z.menu).toBeGreaterThan(z.dialog);
  });

  // P4 G-07, G-08: forced colors keep both segment borders and the divider.
  test("P4 G-07 G-08 [visual]: forced colors and contrast more keep segment borders, the divider and a 3px ring", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    for (const stateId of ["live-primary", "live-secondary"]) {
      await open(page, stateId);
      const r = await page.evaluate(
        ([m, t]) => {
          const read = (sel: string) => {
            const c = getComputedStyle(document.querySelector(sel)!);
            return {
              top: c.borderTopWidth,
              start: c.borderInlineStartWidth,
              end: c.borderInlineEndWidth,
              startStyle: c.borderInlineStartStyle,
              startColor: c.borderInlineStartColor,
            };
          };
          return { main: read(m!), trigger: read(t!) };
        },
        [main, trig],
      );
      expect(r.main.top, stateId).toBe("1px");
      expect(r.trigger.top, stateId).toBe("1px");
      expect(r.trigger.start, stateId).toBe("1px");
      expect(r.trigger.startStyle, stateId).toBe("solid");
      expect(r.trigger.startColor, stateId).not.toBe("rgba(0, 0, 0, 0)");
    }
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    await open(page, "live-secondary");
    await page.locator(main).focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    expect(
      await page
        .locator(main)
        .evaluate((el) => getComputedStyle(el).outlineWidth),
    ).toBe("3px");
  });

  // P5 G-32: reduced motion removes every transition and animation on the segments and the menu.
  test("P5 G-32 [visual]: reduced motion gives 0 ms transitions and no menu animation", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await open(page, "live-secondary");
    await page.locator(trig).click();
    await settled(page);
    const r = await page.evaluate(
      ([m, t, c]) => {
        const s = (sel: string) =>
          getComputedStyle(document.querySelector(sel)!);
        return {
          main: s(m!).transitionDuration,
          trigger: s(t!).transitionDuration,
          anim: s(c!).animationName,
          animDuration: s(c!).animationDuration,
        };
      },
      [main, trig, menu],
    );
    expect(r.main).toBe("0s");
    expect(r.trigger).toBe("0s");
    expect(r.anim === "none" || r.animDuration === "0s").toBe(true);
  });

  // P6 G-27 to G-30: real Tab order, a 2px ring per segment, neither clipped by its neighbour.
  test("P6 G-27 to G-30 [keyboard]: Tab reaches main then chevron, each with a 2px ring lifted over the neighbour; a click shows none", async ({
    page,
  }) => {
    await open(page, "live-secondary");
    const outline = (sel: string) =>
      page.locator(sel).evaluate((el) => {
        const c = getComputedStyle(el);
        return {
          w: c.outlineWidth,
          s: c.outlineStyle,
          o: parseFloat(c.outlineOffset),
          z: c.zIndex,
          pos: c.position,
        };
      });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(page.locator(main)).toBeFocused();
    const ringMain = await outline(main);
    expect([ringMain.w, ringMain.s, ringMain.pos]).toEqual([
      "2px",
      "solid",
      "relative",
    ]);
    expect(parseInt(ringMain.z, 10)).toBeGreaterThan(0);
    await page.keyboard.press("Tab");
    await expect(page.locator(trig)).toBeFocused();
    const ringTrig = await outline(trig);
    expect([ringTrig.w, ringTrig.s]).toEqual(["2px", "solid"]);
    expect(parseInt(ringTrig.z, 10)).toBeGreaterThan(0);

    // The ring shows over the main segment: a pixel in the ring band left of the chevron is not the surface colour.
    const c = await box(page, trig);
    const shot = PNG.sync.read(
      await page.screenshot({
        clip: { x: c.x - 8, y: c.y + c.h / 2 - 2, width: 8, height: 4 },
      }),
    );
    const at = (x: number) => {
      const i = (2 * shot.width + x) * 4;
      return [shot.data[i]!, shot.data[i + 1]!, shot.data[i + 2]!];
    };
    const brand = await page.evaluate(() => {
      const el = document.createElement("i");
      el.style.color = "var(--brand)";
      document.body.append(el);
      const rgb = getComputedStyle(el).color.match(/\d+/g)!.map(Number);
      el.remove();
      return rgb.slice(0, 3);
    });
    const hit = [0, 1, 2, 3, 4, 5, 6, 7].some((x) => {
      const p = at(x);
      return p.every((v, k) => Math.abs(v - brand[k]!) < 6);
    });
    expect(hit).toBe(true);

    await page.locator(main).click();
    expect((await outline(main)).s).toBe("none");
  });

  // P7 G-21: a touch device gets 44px height and a 44px chevron square.
  test("P7 G-21 [viewport]: hasTouch gives a 44px height and a 44px chevron square", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await open(page, "live-secondary");
    const g = await box(page, root);
    const c = await box(page, trig);
    expect(g.h).toBe(44);
    expect(c.w).toBe(44);
    expect(c.h).toBe(44);
    await ctx.close();
  });

  // P9 SPB-01: the contract's contrast pairs from computed colours.
  test("P9 SPB-01 [contrast]: primary label and divider, and the secondary edge meet the pairs of 5.3 in both themes", async ({
    page,
  }) => {
    const min = {
      light: { primary: 5.82, edge: 3.18 },
      dark: { primary: 9.03, edge: 3.08 },
    } as const;
    for (const theme of ["light", "dark"] as const) {
      const read = async (stateId: string) => {
        await open(page, stateId, { theme });
        return page.evaluate(
          ([m, t]) => {
            const lum = (rgb: string) => {
              const v = rgb.match(/[\d.]+/g)!.map(Number);
              const [r, g, b] = v.slice(0, 3).map((x) => {
                const s = x / 255;
                return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
              });
              return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
            };
            const ratio = (a: string, b: string) => {
              const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
              return (x! + 0.05) / (y! + 0.05);
            };
            const cm = getComputedStyle(document.querySelector(m!)!);
            const ct = getComputedStyle(document.querySelector(t!)!);
            return {
              label: ratio(cm.color, cm.backgroundColor),
              divider: ratio(ct.borderInlineStartColor, ct.backgroundColor),
              edge: ratio(cm.borderTopColor, cm.backgroundColor),
              trigEdge: ratio(ct.borderTopColor, ct.backgroundColor),
            };
          },
          [main, trig],
        );
      };
      const primary = await read("live-primary");
      expect(primary.label).toBeGreaterThanOrEqual(min[theme].primary - 0.01);
      expect(primary.divider).toBeGreaterThanOrEqual(min[theme].primary - 0.01);
      const secondary = await read("live-secondary");
      expect(secondary.edge).toBeGreaterThanOrEqual(min[theme].edge - 0.01);
      expect(secondary.trigEdge).toBeGreaterThanOrEqual(min[theme].edge - 0.01);
    }
  });

  // Only the hovered segment steps its fill (6.3).
  test("hover steps only the hovered segment's fill; open steps the chevron fill and swaps the glyph", async ({
    page,
  }) => {
    await open(page, "live-secondary");
    const fill = (sel: string) =>
      page.locator(sel).evaluate((el) => getComputedStyle(el).backgroundColor);
    const [m0, t0] = [await fill(main), await fill(trig)];
    await page.locator(main).hover();
    expect(await fill(main)).not.toBe(m0);
    expect(await fill(trig)).toBe(t0);
    await page.locator(trig).click();
    await settled(page);
    await page.mouse.move(600, 600);
    expect(await fill(trig)).not.toBe(t0);
    await expect(
      page.locator(`${trig} [data-slot="button-label"] svg`),
    ).toHaveClass(/chevron-up/);
  });

  // No layout shift on open, no page scroll.
  test("CLS: opening and closing the menu moves nothing on the page", async ({
    page,
  }) => {
    await open(page, "live-secondary");
    const before = await page.evaluate(() => ({
      root: document
        .querySelector('[data-slot="split-button"]')!
        .getBoundingClientRect()
        .toJSON(),
      sw: document.documentElement.scrollWidth,
    }));
    await page.locator(trig).click();
    await settled(page);
    await page.keyboard.press("Escape");
    await expect(page.locator(menu)).toHaveCount(0);
    const after = await page.evaluate(() => ({
      root: document
        .querySelector('[data-slot="split-button"]')!
        .getBoundingClientRect()
        .toJSON(),
      sw: document.documentElement.scrollWidth,
    }));
    expect(after).toEqual(before);
    await expect(page.locator(trig)).toBeFocused();
  });

  test("unavailable: both segments stay in Tab order and one tooltip shows the reason", async ({
    page,
  }) => {
    await open(page, "live-unavailable");
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(page.locator(main)).toBeFocused();
    await expect(page.getByRole("tooltip")).toContainText(
      "Requires governance:write",
    );
    await page.keyboard.press("Tab");
    await expect(page.locator(trig)).toBeFocused();
    await expect(page.getByRole("tooltip")).toHaveCount(1);
    await page.keyboard.press("Enter");
    await expect(page.locator(menu)).toHaveCount(0);
  });
});
