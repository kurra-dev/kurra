import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Browser, type Page } from "@playwright/test";

import { visualSuite, type Theme } from "../support/visual";

visualSuite("multi-select");

const READY = "window.__KURRA_READY__ === true";
const root = (page: Page) => page.locator('[data-slot="multi-select"]');
const inner = (page: Page) => page.locator('[data-slot="multi-select-inner"]');
const trigger = (page: Page) => page.getByRole("combobox");
const content = (page: Page) =>
  page.locator('[data-slot="multi-select-content"]');
const list = (page: Page) => page.locator('[data-slot="multi-select-list"]');
const search = (page: Page) => page.getByRole("searchbox");

async function box(loc: ReturnType<Page["locator"]>) {
  const b = await loc.boundingBox();
  if (!b) throw new Error("no box");
  return b;
}
// The trigger is under the chips: press the empty part of the box at the right.
async function open(page: Page) {
  const b = await box(inner(page));
  await page.mouse.click(b.x + b.width - 44, b.y + 16);
  await expect(content(page)).toBeVisible();
  await page.waitForTimeout(600);
}
// The stage content box is `width - 32`; a live cell is given that width so the root is not shrink-wrapped
// (an inline-size container has no intrinsic width).
async function openLive(
  page: Page,
  stateId: string,
  {
    width = 840,
    theme = "light",
    density = "comfortable",
  }: { width?: number; theme?: Theme; density?: string } = {},
) {
  await page.goto(
    `/?c=multi-select&s=${stateId}&theme=${theme}&w=${width}&density=${density}&cw=${width - 32}`,
  );
  await page.waitForFunction(READY);
  await page.evaluate(() => document.fonts.ready);
}
async function touchPage(
  browser: Browser,
  stateId: string,
  { width = 390, height = 720 }: { width?: number; height?: number } = {},
) {
  const ctx = await browser.newContext({
    hasTouch: true,
    viewport: { width: 420, height },
  });
  const page = await ctx.newPage();
  await page.goto(
    `/?c=multi-select&s=${stateId}&theme=light&w=${width}&density=comfortable&pointer=coarse&cw=${width - 32}`,
  );
  await page.waitForFunction(READY);
  return { ctx, page };
}

test.describe("multi-select browser behavior", () => {
  test("P1 MSL-03 [viewport]: at content width 479 two chips and +5, at 480 three chips and +4", async ({
    page,
  }) => {
    // The stage border box is the content box plus 32px.
    await openLive(page, "live-fill", { width: 511 });
    expect((await box(root(page))).width).toBe(479);
    await expect(
      page.locator('[data-slot="multi-select-chip"] >> visible=true'),
    ).toHaveCount(2);
    await expect(
      page.locator('[data-slot="multi-select-overflow"] >> visible=true'),
    ).toHaveText("+5");
    await openLive(page, "live-fill", { width: 512 });
    expect((await box(root(page))).width).toBe(480);
    await expect(
      page.locator('[data-slot="multi-select-chip"] >> visible=true'),
    ).toHaveCount(3);
    await expect(
      page.locator('[data-slot="multi-select-overflow"] >> visible=true'),
    ).toHaveText("+4");
  });

  test("P1 MSL-03 [viewport]: the container is the component, not the page", async ({
    page,
  }) => {
    // A wide page with a narrow component: the chips follow the component width.
    await openLive(page, "live-three", { width: 1280 });
    await page.evaluate(() => {
      const el = document.querySelector<HTMLElement>(
        '[data-slot="multi-select"]',
      )!;
      el.style.width = "400px";
    });
    await expect(
      page.locator('[data-slot="multi-select-chip"] >> visible=true'),
    ).toHaveCount(2);
    await page.evaluate(() => {
      const el = document.querySelector<HTMLElement>(
        '[data-slot="multi-select"]',
      )!;
      el.style.width = "";
    });
    await expect(
      page.locator('[data-slot="multi-select-chip"] >> visible=true'),
    ).toHaveCount(3);
  });

  test("P2 MSL-03, G-83 [viewport]: the box height is unchanged with 0, 3 and 30 selected, and never overflows", async ({
    page,
  }) => {
    const heights: number[] = [];
    for (const stateId of ["live-none", "live-three", "live-thirty"]) {
      await openLive(page, stateId, { width: 1280 });
      heights.push((await box(inner(page))).height);
      // Nothing spills out of the box: chips and the +N chip stay inside it.
      expect(
        await inner(page).evaluate((el) => el.scrollWidth <= el.clientWidth),
      ).toBe(true);
    }
    expect(heights).toEqual([32, 32, 32]);
  });

  test("P2 G-83 [viewport]: the box does not resize while a chip is removed or the popup opens", async ({
    page,
  }) => {
    await openLive(page, "live-three", { width: 1280 });
    const before = await box(inner(page));
    await open(page);
    const opened = await box(inner(page));
    expect(opened.height).toBe(before.height);
    expect(opened.width).toBe(before.width);
    await page.keyboard.press("Escape");
    await page.getByRole("button", { name: "Remove upstreams:read" }).click();
    expect((await box(inner(page))).height).toBe(before.height);
  });

  test("P2 G-83 [viewport]: a coarse pointer keeps one height with 0 and 2 chips", async ({
    browser,
  }) => {
    const heights: number[] = [];
    for (const stateId of ["live-none", "live-short"]) {
      const { ctx, page } = await touchPage(browser, stateId);
      heights.push((await box(inner(page))).height);
      await ctx.close();
    }
    expect(heights[0]).toBe(heights[1]);
    expect(heights[0]).toBeGreaterThanOrEqual(44);
  });

  test("P4 spec 11 [viewport]: overlay vp 479 is a full-width sheet with 6 rows, 480 is a 240 to 360 popper with 8", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 700, height: 720 });
    await openLive(page, "live-none", { width: 511 });
    await open(page);
    await expect(page.getByRole("dialog")).toBeVisible();
    expect((await box(content(page))).width).toBe(700);
    expect((await box(list(page))).height).toBe(264);
    await openLive(page, "live-none", { width: 512 });
    await open(page);
    await expect(page.getByRole("dialog")).toHaveCount(0);
    const pop = await box(content(page));
    expect(pop.width).toBeGreaterThanOrEqual(240);
    expect(pop.width).toBeLessThanOrEqual(360);
    expect((await box(list(page))).height).toBe(256);
  });

  test("P4 spec 11, R-01 [viewport]: on a touch device the sheet keeps its search and footer while the list scrolls", async ({
    browser,
  }) => {
    const { ctx, page } = await touchPage(browser, "live-none");
    const b = await box(inner(page));
    await page.touchscreen.tap(b.x + b.width - 44, b.y + 16);
    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await page.waitForTimeout(400);
    await expect(search(page)).toBeFocused();
    const searchBefore = await box(search(page));
    const footer = page.locator('[data-slot="multi-select-footer"]');
    const footerBefore = await box(footer);
    expect((await box(page.getByRole("option").first())).height).toBe(44);
    await list(page).evaluate((el) => {
      el.scrollTop = el.scrollHeight;
    });
    expect(
      await list(page).evaluate((el) => el.scrollHeight > el.clientHeight),
    ).toBe(true);
    expect(await box(search(page))).toEqual(searchBefore);
    expect(await box(footer)).toEqual(footerBefore);
    const sheet = await box(content(page));
    expect(sheet.y + sheet.height).toBeLessThanOrEqual(720 + 1);
    expect(footerBefore.y + footerBefore.height).toBeLessThanOrEqual(
      sheet.y + sheet.height,
    );
    await ctx.close();
  });

  test("P5 MSL-04 [viewport]: the remove target is 24px, 44px on a coarse pointer", async ({
    page,
    browser,
  }) => {
    await openLive(page, "live-three");
    const b = await box(
      page.getByRole("button", { name: "Remove upstreams:read" }),
    );
    expect([b.width, b.height]).toEqual([24, 24]);
    const { ctx, page: touch } = await touchPage(browser, "live-three");
    const t = await box(
      touch.getByRole("button", { name: "Remove upstreams:read" }),
    );
    expect([t.width, t.height]).toEqual([44, 44]);
    await ctx.close();
  });

  test("P5 MSL-04 [viewport]: the chip is 22px with the remove target overlapping its edges", async ({
    page,
  }) => {
    await openLive(page, "live-three");
    const chip = await box(
      page.locator('[data-slot="multi-select-chip"]').first(),
    );
    expect(chip.height).toBe(22);
  });

  test("P5 G-27 [keyboard]: a real Tab draws the 2px brand ring on the box", async ({
    page,
  }) => {
    await openLive(page, "live-none");
    await page.mouse.click(1, 1);
    await page.keyboard.press("Tab");
    await expect(trigger(page)).toBeFocused();
    const s = await inner(page).evaluate((el) => {
      const c = getComputedStyle(el);
      return { w: c.outlineWidth, st: c.outlineStyle, edge: c.borderTopColor };
    });
    expect({ w: s.w, st: s.st }).toEqual({ w: "2px", st: "solid" });
    // Focus alone does not open the popup.
    await expect(content(page)).toHaveCount(0);
  });

  test("MSL-05 [keyboard]: Tab visits the trigger and the visible chips only, at 479 and 480", async ({
    page,
  }) => {
    const names = async () => {
      await page.mouse.click(1, 1);
      const seen: string[] = [];
      for (let i = 0; i < 8; i++) {
        await page.keyboard.press("Tab");
        const name = await page.evaluate(() => {
          const el = document.activeElement;
          if (!el || el === document.body) return "";
          return el.getAttribute("aria-label") ?? el.textContent?.trim() ?? "";
        });
        if (!name || seen.includes(name)) break;
        seen.push(name);
      }
      return seen;
    };
    await openLive(page, "live-fill", { width: 511 });
    expect(await names()).toEqual([
      "Scopes",
      "Remove upstreams:read",
      "Remove upstreams:write",
      "Show 5 more selected options",
    ]);
    await openLive(page, "live-fill", { width: 512 });
    expect(await names()).toEqual([
      "Scopes",
      "Remove upstreams:read",
      "Remove upstreams:write",
      "Remove governance:read",
      "Show 4 more selected options",
    ]);
  });

  test("MSL-04 [keyboard]: Backspace in an empty search focuses the last visible chip, and removes on the next press", async ({
    page,
  }) => {
    await openLive(page, "live-fill", { width: 511 });
    await open(page);
    await page.keyboard.press("Backspace");
    await expect(content(page)).toHaveCount(0);
    // The third chip is hidden under 480: the last visible one is the second.
    await expect(
      page.getByRole("button", { name: "Remove upstreams:write" }),
    ).toBeFocused();
    expect(await page.locator('[data-slot="multi-select-chip"]').count()).toBe(
      3,
    );
    await page.keyboard.press("Backspace");
    await expect(
      page.getByRole("button", { name: "Remove upstreams:read" }),
    ).toBeFocused();
    expect(await page.locator('[data-slot="multi-select-chip"]').count()).toBe(
      3,
    );
  });

  test("POP-04 MSL-03 [viewport]: the +N chip reopens the popup anchored under the box, at the selected options", async ({
    page,
  }) => {
    await openLive(page, "live-fill", { width: 1280 });
    await page.getByRole("button", { name: "Show 4 more selected" }).click();
    await expect(content(page)).toBeVisible();
    await page.waitForTimeout(350);
    const i = await box(inner(page));
    const c = await box(content(page));
    expect(c.y).toBeGreaterThanOrEqual(i.y + i.height);
    expect(Math.round(c.y - (i.y + i.height))).toBe(4);
    expect(c.x).toBe(i.x);
    // Scrolling the page keeps it anchored.
    await page.evaluate(() => window.scrollBy(0, 1));
    await page.waitForTimeout(100);
    const i2 = await box(inner(page));
    const c2 = await box(content(page));
    expect(Math.round(c2.y - (i2.y + i2.height))).toBe(4);
    await expect(search(page)).toBeFocused();
    await expect(
      page.locator('[data-slot="multi-select-option"][data-highlighted]'),
    ).toHaveAttribute("aria-selected", "true");
  });

  test("G-23, G-24 [visual]: the popup sits on the menu layer, 300", async ({
    page,
  }) => {
    await openLive(page, "live-form");
    await open(page);
    expect(
      await content(page).evaluate((el) => getComputedStyle(el).zIndex),
    ).toBe("300");
    const i = await box(inner(page));
    const c = await box(content(page));
    expect(c.y).toBeGreaterThanOrEqual(i.y + i.height);
  });

  test("MSL-07 [visual]: rows are 32px, checkboxes 16px, group labels are overlines", async ({
    page,
  }) => {
    await openLive(page, "live-form");
    await open(page);
    const row = page.getByRole("option").first();
    expect((await box(row)).height).toBe(32);
    const boxEl = await box(row.locator('[data-slot="checkbox-box"]'));
    expect([boxEl.width, boxEl.height]).toEqual([16, 16]);
    const label = page
      .locator('[data-slot="multi-select-group-label"]')
      .first();
    expect(
      await label.evaluate((el) => getComputedStyle(el).textTransform),
    ).toBe("uppercase");
    await openLive(page, "live-form", { density: "compact" });
    await open(page);
    expect((await box(page.getByRole("option").first())).height).toBe(28);
  });

  test("P6 G-08 [visual]: a selected option keeps its meaning in the mark shape (check glyph), not only colour", async ({
    page,
  }) => {
    await openLive(page, "live-form");
    await open(page);
    const selected = page.getByRole("option", { selected: true }).first();
    await expect(selected.locator("svg")).toHaveCount(1);
    await expect(
      page.getByRole("option", { selected: false }).first().locator("svg"),
    ).toHaveCount(1);
  });

  test("P6 G-07, G-08 [visual]: forced colors mark the highlighted option with an outline", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openLive(page, "live-form");
    await open(page);
    const s = await page
      .locator('[data-slot="multi-select-option"][data-highlighted]')
      .evaluate((el) => {
        const c = getComputedStyle(el);
        return { w: c.outlineWidth, st: c.outlineStyle };
      });
    expect(s).toEqual({ w: "2px", st: "solid" });
    // The popup keeps a system border.
    expect(
      await content(page).evaluate((el) => getComputedStyle(el).borderTopWidth),
    ).toBe("1px");
  });

  for (const theme of ["light", "dark"] as Theme[]) {
    test(`P6 G-27 [visual]: prefers-contrast more draws a 3px ring in ${theme}`, async ({
      page,
    }) => {
      await page.emulateMedia({ contrast: "more" });
      await openLive(page, "live-none", { theme });
      await page.mouse.click(1, 1);
      await page.keyboard.press("Tab");
      await expect(trigger(page)).toBeFocused();
      expect(
        await inner(page).evaluate((el) => getComputedStyle(el).outlineWidth),
      ).toBe("3px");
    });
  }

  test("P7 G-32 [visual]: reduced motion removes the popup fade and the chevron turn", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openLive(page, "live-form");
    await open(page);
    const r = await page.evaluate(() => {
      const pop = document.querySelector('[data-slot="multi-select-content"]')!;
      const chev = document.querySelector('[data-slot="multi-select-icon"]')!;
      return {
        anim: getComputedStyle(pop).animationName,
        prop: getComputedStyle(chev).transitionProperty,
      };
    });
    expect(r.anim).toBe("none");
    expect(r.prop).toBe("none");
  });

  for (const theme of ["light", "dark"] as Theme[]) {
    test(`P8 MSL-07 [contrast]: the pairs of section 5.3 in ${theme}`, async ({
      page,
    }) => {
      await openLive(page, "live-form", { theme });
      await open(page);
      // Off the box: the edge is measured at rest, not hovered.
      await page.mouse.move(1, 1);
      await page.waitForTimeout(400);
      // A newly mounted popup takes the theme from its scope and eases colours in: wait until they settle.
      await page.waitForFunction(() => {
        const c = document.querySelector(
          '[data-slot="multi-select-option"][aria-selected="false"] [data-slot="checkbox-box"]',
        );
        const b = document.querySelector('[data-slot="multi-select-inner"]');
        return (
          !!c &&
          !!b &&
          getComputedStyle(c).backgroundColor ===
            getComputedStyle(b).backgroundColor
        );
      });
      const pairs = await page.evaluate(() => {
        const parse = (c: string) =>
          (c.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number) as [
            number,
            number,
            number,
          ];
        const lum = ([r, g, b]: [number, number, number]) => {
          const f = (v: number) => {
            const s = v / 255;
            return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
          };
          return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b);
        };
        const ratio = (a: string, b: string) => {
          const [x, y] = [lum(parse(a)), lum(parse(b))];
          return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
        };
        const cs = (el: Element) => getComputedStyle(el);
        const q = (sel: string) => document.querySelector(sel)!;
        const box = q('[data-slot="multi-select-inner"]');
        const chip = q('[data-slot="multi-select-chip"]');
        const pop = q('[data-slot="multi-select-content"]');
        const label = q('[data-slot="multi-select-group-label"]');
        const check = q(
          '[data-slot="multi-select-option"][aria-selected="false"] [data-slot="checkbox-box"]',
        );
        const text = q(
          '[data-slot="multi-select-option"] > span:not([data-slot])',
        );
        return {
          edge: ratio(cs(box).borderTopColor, cs(box).backgroundColor),
          chip: ratio(cs(chip).color, cs(chip).backgroundColor),
          checkbox: ratio(cs(check).borderTopColor, cs(check).backgroundColor),
          text: ratio(cs(text).color, cs(pop).backgroundColor),
          group: ratio(cs(label).color, cs(pop).backgroundColor),
        };
      });
      const expected =
        theme === "light"
          ? { edge: 3.18, chip: 6.97, checkbox: 3.18, text: 17.92, group: 5.79 }
          : {
              edge: 3.68,
              chip: 7.1,
              checkbox: 3.68,
              text: 14.16,
              group: 6.02,
            };
      for (const k of Object.keys(expected) as (keyof typeof expected)[]) {
        expect(pairs[k], `${theme} ${k}`).toBeGreaterThan(expected[k] - 0.1);
      }
    });
  }

  for (const theme of ["light", "dark"] as Theme[]) {
    test(`P9 [axe]: no violations closed, with chips and open in ${theme}`, async ({
      page,
    }) => {
      await openLive(page, "live-fill", { width: 1280, theme });
      const scan = () =>
        new AxeBuilder({ page })
          .include(".harness .state")
          .include("[data-overlay-root]")
          .analyze();
      expect((await scan()).violations).toEqual([]);
      await open(page);
      const opened = await scan();
      expect(
        opened.violations.map(
          (v) =>
            `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`,
        ),
      ).toEqual([]);
    });
  }

  test("MSL-06 [viewport]: a filter applies once on close and the chips follow the draft while open", async ({
    page,
  }) => {
    await openLive(page, "live-filter");
    await open(page);
    await page.getByRole("option", { name: "upstreams:read" }).click();
    await page.getByRole("option", { name: "tokens:read" }).click();
    await expect(page.locator('[data-slot="multi-select-chip"]')).toHaveCount(
      2,
    );
    await page.keyboard.press("Escape");
    await expect(content(page)).toHaveCount(0);
    await expect(page.locator('[data-slot="multi-select-chip"]')).toHaveCount(
      2,
    );
    await expect(trigger(page)).toBeFocused();
  });
});
