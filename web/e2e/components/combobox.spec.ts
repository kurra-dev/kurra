import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite, type Theme } from "../support/visual";

visualSuite("combobox");

const input = (page: Page) => page.getByRole("combobox").first();
const content = (page: Page) => page.locator('[data-slot="combobox-content"]');
const list = (page: Page) => page.locator('[data-slot="combobox-list"]');
const field = (page: Page) => page.locator('[data-slot="combobox-field"]');

async function box(loc: ReturnType<Page["locator"]>) {
  const b = await loc.boundingBox();
  if (!b) throw new Error("no box");
  return b;
}
async function open(page: Page) {
  await input(page).click();
  await input(page).press("ArrowDown");
  await expect(content(page)).toBeVisible();
  // Placement settles after the first frame.
  await page.waitForTimeout(350);
}
const READY = "window.__KURRA_READY__ === true";
async function touchPage(
  browser: import("@playwright/test").Browser,
  stateId: string,
  width = 840,
) {
  const ctx = await browser.newContext({
    hasTouch: true,
    viewport: { width: 900, height: 720 },
  });
  const page = await ctx.newPage();
  await page.goto(
    `/?c=combobox&s=${stateId}&theme=light&w=${width}&density=comfortable&pointer=coarse`,
  );
  await page.waitForFunction(READY);
  return { ctx, page };
}

test.describe("combobox browser behavior", () => {
  test("P1 CMB-05 [viewport]: 8 rows are visible, then the list scrolls: 256px comfortable, 224 compact", async ({
    page,
  }) => {
    await openState(page, { slug: "combobox", stateId: "live-ecosystem" });
    await open(page);
    expect((await box(list(page))).height).toBe(256);
    expect(
      await list(page).evaluate((el) => el.scrollHeight > el.clientHeight),
    ).toBe(true);
    await openState(page, {
      slug: "combobox",
      stateId: "live-ecosystem",
      density: "compact",
    });
    await open(page);
    expect((await box(list(page))).height).toBe(224);
  });

  test("P1 CMB-05 [viewport]: on a coarse pointer the sheet shows 6 rows of 44px: 264px", async ({
    browser,
  }) => {
    const { ctx, page } = await touchPage(browser, "live-ecosystem");
    await input(page).tap();
    await expect(page.getByRole("dialog")).toBeVisible();
    await page.waitForTimeout(400);
    expect((await box(list(page))).height).toBe(264);
    expect((await box(page.getByRole("option").first())).height).toBe(44);
    await ctx.close();
  });

  test("P2 spec 11 [viewport]: overlay vp 479 is a full-width sheet with 6 rows, 480 is a 240 to 360 popper", async ({
    page,
  }) => {
    // The stage border box is the vp content box plus 32px of padding.
    await page.setViewportSize({ width: 700, height: 720 });
    await openState(page, {
      slug: "combobox",
      stateId: "live-ecosystem",
      width: 511,
    });
    await input(page).click();
    await input(page).press("ArrowDown");
    await expect(page.getByRole("dialog")).toBeVisible();
    await page.waitForTimeout(400);
    const sheet = await box(content(page));
    expect(sheet.width).toBe(700);
    expect((await box(list(page))).height).toBe(264);
    await openState(page, {
      slug: "combobox",
      stateId: "live-ecosystem",
      width: 512,
    });
    await open(page);
    await expect(page.getByRole("dialog")).toHaveCount(0);
    const pop = await box(content(page));
    expect(pop.width).toBeGreaterThanOrEqual(240);
    expect(pop.width).toBeLessThanOrEqual(360);
    expect((await box(list(page))).height).toBe(256);
  });

  test("P2 [viewport]: the field fills a narrow container and stops at 320px in a wide one", async ({
    page,
  }) => {
    await openState(page, {
      slug: "combobox",
      stateId: "live-ecosystem",
      width: 360,
    });
    expect((await box(field(page))).width).toBe(328);
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth > window.innerWidth,
      ),
    ).toBe(false);
    await openState(page, {
      slug: "combobox",
      stateId: "live-wide",
      width: 1280,
    });
    expect((await box(field(page))).width).toBe(320);
  });

  test("P3 CMB-09, CMB-11 [visual]: ecosystem options carry a glyph tile and the field box never changes size", async ({
    page,
  }) => {
    await openState(page, { slug: "combobox", stateId: "live-ecosystem" });
    const closed = await box(field(page));
    await open(page);
    const first = page.getByRole("option").first();
    expect(
      await first.evaluate((el) => {
        const tile = el.querySelector("svg");
        return tile ? tile.getBoundingClientRect().width : 0;
      }),
    ).toBe(16);
    expect((await box(first.locator("span").first())).width).toBe(24);
    await page.getByRole("option", { name: "Cargo" }).click();
    await expect(input(page)).toHaveValue("Cargo");
    // A committed value adds the clear button in a reserved slot: no reflow.
    const chosen = await box(field(page));
    expect(chosen.width).toBe(closed.width);
    expect(chosen.height).toBe(closed.height);
  });

  test("P3 [visual]: a mono option and the match mark use the mono family and semibold", async ({
    page,
  }) => {
    await openState(page, { slug: "combobox", stateId: "live-remote" });
    await input(page).click();
    await input(page).fill("plat");
    await page.waitForTimeout(1200);
    const row = page.getByRole("option").first();
    const style = await row.evaluate((el) => {
      const text = el.querySelector('[data-slot="combobox-item-text"]')!;
      const mark = el.querySelector("mark")!;
      return {
        family: getComputedStyle(text).fontFamily,
        weight: getComputedStyle(mark).fontWeight,
        bg: getComputedStyle(mark).backgroundColor,
      };
    });
    expect(style.family.toLowerCase()).toContain("mono");
    expect(style.weight).toBe("600");
    expect(style.bg).not.toBe("rgba(0, 0, 0, 0)");
  });

  test("CMB-03, CMB-04, CMB-05 [viewport]: a remote search debounces, shows Searching after 300ms and a capped list with the exact count", async ({
    page,
  }) => {
    await openState(page, { slug: "combobox", stateId: "live-remote" });
    const closed = await box(field(page));
    await input(page).click();
    await input(page).pressSequentially("pl", { delay: 30 });
    await expect(page.locator('[data-slot="combobox-loading"]')).toBeVisible({
      timeout: 2000,
    });
    // Prior results stay visible while loading.
    expect(await page.getByRole("option").count()).toBeGreaterThan(0);
    expect((await box(field(page))).height).toBe(closed.height);
    await expect(page.getByText(/^Showing 50 of 248/)).toBeVisible({
      timeout: 3000,
    });
    expect(await page.getByRole("option").count()).toBe(50);
    await expect(page.locator('[data-slot="combobox-loading"]')).toHaveCount(
      0,
      { timeout: 3000 },
    );
    expect((await box(field(page))).height).toBe(closed.height);
    expect((await box(field(page))).width).toBe(closed.width);
  });

  test("CMB-06 [visual]: a failed search shows the error row and Retry runs the search again", async ({
    page,
  }) => {
    await openState(page, { slug: "combobox", stateId: "live-remote-error" });
    await input(page).click();
    await input(page).fill("pl");
    const row = page.locator('[data-slot="combobox-error"]');
    await expect(row).toBeVisible({ timeout: 3000 });
    await expect(row).toContainText("Could not load tenants.");
    await expect(row.getByRole("button", { name: "Try again" })).toBeVisible();
    await row.getByRole("button", { name: "Try again" }).click();
    await expect(
      page
        .locator('[data-slot="combobox-loading"], [data-slot="combobox-error"]')
        .first(),
    ).toBeVisible();
  });

  test("CMB-09 [visual]: an empty input shows Recent tenants above the list", async ({
    page,
  }) => {
    await openState(page, { slug: "combobox", stateId: "live-remote" });
    await open(page);
    await expect(page.locator('[data-slot="combobox-group"]')).toContainText(
      "Recent",
    );
    expect(
      await page
        .locator('[data-slot="combobox-group"]')
        .getByRole("option")
        .count(),
    ).toBe(2);
  });

  test("P4 CMB-09 [visual]: flips above near the viewport bottom, 4px clear of its field", async ({
    page,
  }) => {
    await openState(page, { slug: "combobox", stateId: "live-bottom" });
    await open(page);
    const f = await box(field(page));
    const c = await box(content(page));
    expect(c.y + c.height).toBeLessThanOrEqual(f.y);
    expect(Math.round(f.y - (c.y + c.height))).toBe(4);
    await expect(content(page)).toHaveAttribute("data-side", "top");
  });

  test("P4 CMB-09 [visual]: layer 300 in a page, 430 inside a dialog, and the list never covers its field", async ({
    page,
  }) => {
    await openState(page, { slug: "combobox", stateId: "live-ecosystem" });
    await open(page);
    expect(
      await content(page).evaluate((el) => getComputedStyle(el).zIndex),
    ).toBe("300");
    const f = await box(field(page));
    const c = await box(content(page));
    expect(c.y).toBeGreaterThanOrEqual(f.y + f.height);
    await openState(page, { slug: "combobox", stateId: "live-dialog" });
    await open(page);
    expect(
      await content(page).evaluate((el) => getComputedStyle(el).zIndex),
    ).toBe("430");
  });

  test("P5 G-27 [keyboard]: a real Tab draws the 2px brand ring on the field with a 1px offset", async ({
    page,
  }) => {
    await openState(page, { slug: "combobox", stateId: "live-ecosystem" });
    await page.mouse.click(1, 1);
    await page.keyboard.press("Tab");
    await expect(input(page)).toBeFocused();
    const s = await field(page).evaluate((el) => {
      const c = getComputedStyle(el);
      return {
        w: c.outlineWidth,
        o: c.outlineOffset,
        st: c.outlineStyle,
        edge: c.borderTopColor,
        brand: getComputedStyle(document.documentElement)
          .getPropertyValue("--brand")
          .trim(),
      };
    });
    expect({ w: s.w, o: s.o, st: s.st }).toEqual({
      w: "2px",
      o: "1px",
      st: "solid",
    });
    // Focus alone does not open the list.
    await expect(content(page)).toHaveCount(0);
  });

  test("P6 G-82 [viewport]: with a virtual keyboard the field scrolls into view above it and the sheet sits above it", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      hasTouch: true,
      viewport: { width: 400, height: 720 },
    });
    // A controllable visual viewport: the keyboard covers the bottom 300px.
    await ctx.addInitScript(() => {
      const vv = new EventTarget() as EventTarget & {
        height: number;
        offsetTop: number;
        width: number;
      };
      vv.height = 720;
      vv.offsetTop = 0;
      vv.width = 400;
      Object.defineProperty(window, "visualViewport", { value: vv });
      (window as unknown as { __keyboard: (h: number) => void }).__keyboard = (
        h,
      ) => {
        vv.height = 720 - h;
        vv.dispatchEvent(new Event("resize"));
      };
    });
    const page = await ctx.newPage();
    await page.goto(
      "/?c=combobox&s=live-low&theme=light&w=368&density=comfortable&pointer=coarse",
    );
    await page.waitForFunction(READY);
    // The field starts below the future keyboard line.
    await input(page).scrollIntoViewIfNeeded();
    await page.evaluate(() => window.scrollTo(0, 300));
    await input(page).tap();
    await expect(page.getByRole("dialog")).toBeVisible();
    await page.evaluate(() =>
      (window as unknown as { __keyboard: (h: number) => void }).__keyboard(
        300,
      ),
    );
    await page.waitForTimeout(400);
    const visible = 720 - 300;
    const f = await box(input(page));
    expect(f.y).toBeGreaterThanOrEqual(0);
    expect(f.y + f.height).toBeLessThanOrEqual(visible);
    const c = await box(content(page));
    expect(c.y + c.height).toBeLessThanOrEqual(visible + 1);
    await ctx.close();
  });

  test("G-41 [visual]: a truncated option label shows the full text as a tooltip on hover and on keyboard highlight, a short one does not", async ({
    page,
  }) => {
    const tip = page.locator('[data-slot="tooltip-content"]');
    const long = page.getByRole("option").nth(1);
    await openState(page, { slug: "combobox", stateId: "live-long" });
    await input(page).click();
    await expect(content(page)).toBeVisible();
    await page.waitForTimeout(350);
    // Highlight is on "react" (short): no tooltip.
    await expect(tip).toHaveCount(0);
    expect(
      await long
        .locator('[data-slot="combobox-item-text"]')
        .evaluate((el) => el.scrollWidth > el.clientWidth),
    ).toBe(true);
    await input(page).press("ArrowDown");
    await expect(tip).toHaveText(/@acme-corp\/platform-engineering/);
    await input(page).press("ArrowUp");
    await expect(tip).toHaveCount(0);
    await long.hover();
    await expect(tip).toHaveText(/@acme-corp\/platform-engineering/);
    // Escape dismisses the tooltip first and leaves the list open.
    await input(page).press("Escape");
    await expect(tip).toHaveCount(0);
    await expect(content(page)).toBeVisible();
  });

  for (const theme of ["light", "dark"] as Theme[]) {
    test(`G-27 [visual]: prefers-contrast more draws a 3px focus ring in ${theme}`, async ({
      page,
    }) => {
      await page.emulateMedia({ contrast: "more" });
      await openState(page, {
        slug: "combobox",
        stateId: "live-ecosystem",
        theme,
      });
      await page.mouse.click(1, 1);
      await page.keyboard.press("Tab");
      await expect(input(page)).toBeFocused();
      const w = await field(page).evaluate(
        (el) => getComputedStyle(el).outlineWidth,
      );
      expect(w).toBe("3px");
    });
  }

  test("P7 G-07, G-08 [visual]: forced colors mark the highlighted option with an outline", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, { slug: "combobox", stateId: "live-ecosystem" });
    await open(page);
    const s = await page
      .locator('[data-slot="combobox-item"][data-highlighted]')
      .evaluate((el) => {
        const c = getComputedStyle(el);
        return { w: c.outlineWidth, st: c.outlineStyle };
      });
    expect(s).toEqual({ w: "2px", st: "solid" });
  });

  test("P8 G-32 [visual]: reduced motion removes the list fade and the chevron turn", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, { slug: "combobox", stateId: "live-ecosystem" });
    await open(page);
    const r = await page.evaluate(() => {
      const list = document.querySelector('[data-slot="combobox-content"]')!;
      const chev = document.querySelector('[data-slot="combobox-icon"]')!;
      return {
        anim: getComputedStyle(list).animationName,
        prop: getComputedStyle(chev).transitionProperty,
      };
    });
    expect(r.anim).toBe("none");
    expect(r.prop).toBe("none");
  });

  for (const theme of ["light", "dark"] as Theme[]) {
    test(`P9 CMB-11 [contrast]: the pairs of section 5.3 in ${theme}`, async ({
      page,
    }) => {
      await openState(page, {
        slug: "combobox",
        stateId: "live-remote",
        theme,
      });
      await input(page).click();
      await input(page).fill("plat");
      await page.waitForTimeout(1200);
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
        const cs = (el: Element, pseudo?: string) =>
          getComputedStyle(el, pseudo);
        const pop = document.querySelector('[data-slot="combobox-content"]')!;
        const item = document.querySelector('[data-slot="combobox-item"]')!;
        const highlighted = document.querySelector(
          '[data-slot="combobox-item"][data-highlighted]',
        )!;
        const text = item.querySelector('[data-slot="combobox-item-text"]')!;
        const sec = item.querySelector(
          '[data-slot="combobox-item-secondary"]',
        )!;
        const mark = item.querySelector("mark")!;
        const f = document.querySelector('[data-slot="combobox-field"]')!;
        const inp = document.querySelector('[data-slot="combobox-input"]')!;
        const raised = cs(pop).backgroundColor;
        return {
          option: ratio(cs(text).color, raised),
          secondary: ratio(cs(sec).color, raised),
          highlight: ratio(cs(text).color, cs(highlighted).backgroundColor),
          match: ratio(cs(mark).color, cs(mark).backgroundColor),
          edge: ratio(cs(f).borderTopColor, cs(f).backgroundColor),
          placeholder: ratio(
            cs(inp, "::placeholder").color,
            cs(f).backgroundColor,
          ),
        };
      });
      const expected =
        theme === "light"
          ? {
              option: 17.92,
              secondary: 6.97,
              highlight: 15.7,
              match: 15.57,
              edge: 3.18,
              placeholder: 5.79,
            }
          : {
              option: 14.16,
              secondary: 6.63,
              highlight: 13.4,
              match: 8.67,
              edge: 3.68,
              placeholder: 6.45,
            };
      for (const k of Object.keys(expected) as (keyof typeof expected)[]) {
        expect(pairs[k], `${theme} ${k}`).toBeGreaterThan(expected[k] - 0.1);
      }
    });
  }

  for (const theme of ["light", "dark"] as Theme[]) {
    test(`P10 [axe]: no violations closed and open in ${theme}`, async ({
      page,
    }) => {
      await openState(page, {
        slug: "combobox",
        stateId: "live-ecosystem",
        theme,
      });
      // The component and its overlay root; page-level rules (landmarks, h1) are not the component's.
      const scan = () =>
        new AxeBuilder({ page })
          .include(".harness .state")
          .include("[data-overlay-root]")
          .analyze();
      const closed = await scan();
      expect(closed.violations).toEqual([]);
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
});
