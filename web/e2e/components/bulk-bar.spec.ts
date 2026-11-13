import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("bulk-bar");

// Behavior that needs layout: the live state (a scrolling table with real selection) in the shared harness.
const bar = '[data-fixture="bar"]';
const row = '[data-fixture="row"]';

async function live(
  page: Page,
  {
    frame = 900,
    theme = "light",
    density = "comfortable",
  }: { frame?: number; theme?: "light" | "dark"; density?: string } = {},
) {
  await openState(page, { slug: "bulk-bar", stateId: "live", theme, density });
  await setFrame(page, frame);
}

async function setFrame(page: Page, width: number) {
  await page.evaluate((w) => {
    const el = document.querySelector<HTMLElement>('[data-fixture="frame"]');
    if (el) el.style.width = `${w}px`;
  }, width);
  await page.waitForTimeout(150);
}

const pick = (page: Page, n = 0) =>
  page.locator(`${row} input[type="checkbox"]`).nth(n).check();
const top = (page: Page) =>
  page.evaluate(() => {
    const scope = document.querySelector('[data-fixture="scope"]')!;
    const first = document.querySelector('[data-fixture="row"]')!;
    return (
      first.getBoundingClientRect().top - scope.getBoundingClientRect().top
    );
  });
const variant = (page: Page) => page.locator(bar).getAttribute("data-variant");
const actionCount = (page: Page) =>
  page.locator(`${bar} [data-slot="bulk-bar-action"]`).count();

const zero = /^(0|0px|calc\(0\s*\*\s*100%\)|)$/;

const lum = `
  const lum = (rgb) => {
    const m = rgb.match(/[\\d.]+/g).map(Number);
    const [r, g, b] = m.slice(0, 3).map((v) => {
      const s = v / 255;
      return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  };
  const ratio = (a, b) => {
    const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
    return (x + 0.05) / (y + 0.05);
  };`;

test.describe("bulk-bar browser behavior", () => {
  test("P1 BLK-01 [viewport][visual]: at 720 the bar replaces the header in the same 44px and the body does not move; at 719 it floats and the body does not move", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await live(page, { frame: 720 });
    const header = page.locator('[data-fixture="header"]');
    const headerHeight = await header.evaluate(
      (el) => el.getBoundingClientRect().height,
    );
    const before = await top(page);
    await pick(page);
    expect(await variant(page)).toBe("header");
    await expect(header).toHaveCount(0);
    const barHeight = await page
      .locator(bar)
      .evaluate((el) => el.getBoundingClientRect().height);
    expect(barHeight).toBe(headerHeight);
    expect(barHeight).toBe(44);
    expect(await top(page)).toBe(before);

    await page.locator(`${bar} input[type="checkbox"]`).click();
    await setFrame(page, 719);
    const before719 = await top(page);
    await pick(page);
    expect(await variant(page)).toBe("bottom");
    expect(await top(page)).toBe(before719);
  });

  test("P1 BLK-01 [viewport]: the bar keeps the 44px toolbar band in compact density too", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await live(page, { frame: 900, density: "compact" });
    await pick(page);
    const h = await page
      .locator(bar)
      .evaluate((el) => el.getBoundingClientRect().height);
    expect(h).toBe(44);
  });

  test("P2 BLK-06 [viewport]: 479 and 480, 719 and 720 switch exactly where the contract says", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await live(page, { frame: 900 });
    await pick(page);
    const seen: Record<number, [string | null, number]> = {};
    for (const w of [479, 480, 719, 720]) {
      await setFrame(page, w);
      seen[w] = [await variant(page), await actionCount(page)];
    }
    expect(seen[479]).toEqual(["bottom", 1]);
    expect(seen[480]).toEqual(["bottom", 2]);
    expect(seen[719]).toEqual(["bottom", 2]);
    expect(seen[720]).toEqual(["header", 2]);
    await setFrame(page, 479);
    await expect(
      page.locator(`${bar} button[aria-haspopup="menu"]`),
    ).toBeVisible();
  });

  test("P3 BLK-06 [viewport]: a 499px tall viewport gives the bottom bar at 1280 wide, 500px the header", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 499 });
    await live(page, { frame: 900 });
    await pick(page);
    expect(await variant(page)).toBe("bottom");
    await page.setViewportSize({ width: 1280, height: 500 });
    await expect.poll(() => variant(page)).toBe("header");
  });

  test("P3 BLK-06 [viewport]: the bottom bar is sticky at the container bottom, not fixed", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await live(page, { frame: 600 });
    await pick(page);
    const position = await page
      .locator(bar)
      .evaluate((el) => getComputedStyle(el).position);
    expect(position).toBe("sticky");
    const gap = () =>
      page.evaluate(() => {
        const s = document.querySelector('[data-fixture="scope"]')!;
        const b = document
          .querySelector('[data-fixture="bar"]')!
          .getBoundingClientRect();
        const r = s.getBoundingClientRect();
        return Math.round(r.bottom - 1 - b.bottom);
      });
    expect(await gap()).toBe(8);
    await page.locator('[data-fixture="scope"]').evaluate((el) => {
      el.scrollTop = 200;
    });
    expect(await gap()).toBe(8);
  });

  test("P4 BLK-06 [viewport]: with a safe-area inset the padding is the inset plus 8px", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await live(page, { frame: 340 });
    await page.evaluate(() =>
      document.documentElement.style.setProperty("--safe-b", "34px"),
    );
    await pick(page);
    expect(await variant(page)).toBe("bottom");
    const pad = await page
      .locator(bar)
      .evaluate((el) => getComputedStyle(el).paddingBottom);
    expect(pad).toBe("42px");
  });

  test("P5 BLK-10 [viewport][keyboard]: a 60 percent visual viewport hides the bottom bar while a field has focus and it returns on blur", async ({
    page,
  }) => {
    await page.addInitScript(() => {
      Object.defineProperty(window, "visualViewport", {
        configurable: true,
        value: {
          get height() {
            return window.innerHeight * 0.6;
          },
          addEventListener: () => undefined,
          removeEventListener: () => undefined,
        },
      });
    });
    await page.setViewportSize({ width: 390, height: 844 });
    await live(page, { frame: 340 });
    await pick(page);
    await expect(page.locator(bar)).toBeVisible();
    await page.getByRole("textbox", { name: "Filter versions" }).focus();
    await expect(page.locator(bar)).toBeHidden();
    await page.getByRole("textbox", { name: "Filter versions" }).blur();
    await expect(page.locator(bar)).toBeVisible();
  });

  test("P7 BLK-01 [contrast]: count, link, danger action, action edge and top edge meet the contract pairs in both themes", async ({
    page,
  }) => {
    const min = {
      light: { count: 17.92, link: 5.82, danger: 6.55, edge: 3.18, top: 5.82 },
      dark: { count: 15.17, link: 8.83, danger: 7.25, edge: 3.08, top: 8.83 },
    } as const;
    for (const theme of ["light", "dark"] as const) {
      await openState(page, {
        slug: "bulk-bar",
        stateId: "page-selected",
        theme,
        width: 1280,
      });
      const got = (await page.evaluate(`(() => {${lum}
        const q = (s) => document.querySelector(s);
        const root = q('[data-slot="bulk-bar"]');
        const bg = getComputedStyle(root).backgroundColor;
        const count = getComputedStyle(q('[data-slot="bulk-bar-count"]'));
        const link = getComputedStyle(q('[data-slot="bulk-bar-select-all"]'));
        const buttons = [...root.querySelectorAll('[data-slot="button"]')];
        const danger = getComputedStyle(buttons.find((b) => b.getAttribute('data-variant') === 'danger'));
        const secondary = getComputedStyle(buttons.find((b) => b.getAttribute('data-variant') === 'secondary'));
        return {
          count: ratio(count.color, bg),
          link: ratio(link.color, bg),
          danger: ratio(danger.color, danger.backgroundColor),
          edge: ratio(secondary.borderTopColor, bg),
          top: ratio(getComputedStyle(root).borderTopColor, bg),
        };
      })()`)) as Record<string, number>;
      for (const key of ["count", "link", "danger", "edge", "top"] as const) {
        expect(got[key], `${theme} ${key}`).toBeGreaterThanOrEqual(
          min[theme][key] - 0.01,
        );
      }
    }
  });

  test("P8 G-21 [viewport]: on a coarse pointer the actions reach the control height token and sit 8px apart", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      hasTouch: true,
      viewport: { width: 1280, height: 800 },
    });
    const page = await ctx.newPage();
    await live(page, { frame: 900 });
    await pick(page);
    const data = await page.evaluate(() => {
      const probe = document.createElement("div");
      probe.style.height = "var(--control-h)";
      document.body.appendChild(probe);
      const control = probe.getBoundingClientRect().height;
      probe.remove();
      const buttons = [
        ...document.querySelectorAll<HTMLElement>(
          '[data-fixture="bar"] [data-slot="button"]',
        ),
      ].map((b) => b.getBoundingClientRect());
      return {
        control,
        heights: buttons.map((b) => b.height),
        gaps: buttons.slice(1).map((b, i) => b.left - buttons[i]!.right),
      };
    });
    expect(data.control).toBeGreaterThanOrEqual(44);
    for (const h of data.heights) expect(h).toBe(data.control);
    for (const g of data.gaps) expect(g).toBe(8);
    await ctx.close();
  });

  test("P9 BLK-06 [viewport]: on an 844 by 390 landscape phone the bottom bar is 56px, inside the 156px cap", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 844, height: 390 });
    await live(page, { frame: 800 });
    await pick(page);
    expect(await variant(page)).toBe("bottom");
    const h = await page
      .locator(bar)
      .evaluate((el) => el.getBoundingClientRect().height);
    expect(h).toBe(56);
    expect(h).toBeLessThanOrEqual(156);
  });

  test("P10 G-08 [visual]: forced colors keep the 2px top edge and drop the shadow; contrast more widens the focus ring to 3px", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await live(page, { frame: 600 });
    await pick(page);
    await page.emulateMedia({ forcedColors: "active" });
    const forced = await page.locator(bar).evaluate((el) => {
      const c = getComputedStyle(el);
      return { top: c.borderTopWidth, shadow: c.boxShadow };
    });
    expect(forced.top).toBe("2px");
    expect(forced.shadow).toBe("none");
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    await page.locator(`${bar} [data-slot="button"]`).first().focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    const ring = await page
      .locator(`${bar} [data-slot="button"]`)
      .first()
      .evaluate((el) => getComputedStyle(el).outlineWidth);
    expect(ring).toBe("3px");
  });

  test("G-32 [visual]: the bottom bar slides in 8px, opacity only under reduced motion", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const enter = async () => {
      await live(page, { frame: 600 });
      await pick(page);
      return page.locator(bar).evaluate((el) => {
        const c = getComputedStyle(el);
        return {
          name: c.animationName,
          y: c.getPropertyValue("--tw-enter-translate-y").trim(),
        };
      });
    };
    // The harness context runs with reduced motion on; turn it off for the motion case.
    await page.emulateMedia({ reducedMotion: "no-preference" });
    const normal = await enter();
    expect(normal.name).not.toBe("none");
    expect(normal.y).not.toMatch(zero);
    await page.emulateMedia({ reducedMotion: "reduce" });
    const reduced = await enter();
    expect(reduced.y).toMatch(zero);
  });

  test("BLK-08 [keyboard]: selecting with the keyboard keeps focus on the row; Escape in the bar clears it", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await live(page, { frame: 900 });
    const first = page.locator(`${row} input[type="checkbox"]`).first();
    await first.focus();
    await page.keyboard.press("Space");
    await expect(page.locator(bar)).toBeVisible();
    await expect(first).toBeFocused();
    await page.locator(`${bar} [data-slot="button"]`).first().focus();
    await page.keyboard.press("Escape");
    await expect(page.locator(bar)).toHaveCount(0);
  });
});
