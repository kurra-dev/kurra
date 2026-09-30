import { expect, test, type Locator, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { openState, visualSuite } from "../support/visual";

visualSuite("dropdown-menu");

// Browser cases P1, P2, P4 to P8 of the contract against the real component (dropdown-menu.demo.tsx, live-* states).
const SLUG = "dropdown-menu";
const CONTENT = '[data-slot="dropdown-menu-content"]';
const ROW = "Actions for lodash-es 4.17.22";

type Box = { x: number; y: number; w: number; h: number; b: number };
async function box(loc: Locator): Promise<Box> {
  return loc.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return { x: r.x, y: r.y, w: r.width, h: r.height, b: r.bottom };
  });
}
async function scene(
  page: Page,
  stateId: string,
  opts: { width?: number; height?: number; density?: string } = {},
) {
  const { width = 1280, height = 900, density } = opts;
  await page.setViewportSize({ width: Math.max(width + 32, 360), height });
  await openState(page, { slug: SLUG, stateId, width, density });
}
const settled = async (page: Page, selector = CONTENT) => {
  await expect(page.locator(selector).first()).toBeVisible();
  await expect
    .poll(() =>
      page
        .locator(selector)
        .first()
        .evaluate((el) => getComputedStyle(el).visibility),
    )
    .toBe("visible");
  await page.evaluate(
    () =>
      new Promise<void>((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
      ),
  );
};
const rowTrigger = (page: Page) =>
  page.getByRole("button", { name: ROW }).first();

test.describe("dropdown-menu browser behavior", () => {
  test("P1 MNU-11 [viewport]: vp 479 with 5 items is a bottom sheet with 44px items, safe-area padding and 60dvh at most; vp 480 is a popover", async ({
    page,
  }) => {
    await scene(page, "live-row", { width: 511, height: 844 });
    await rowTrigger(page).click();
    const sheet = page.locator(CONTENT);
    await expect(sheet).toBeVisible();
    await expect(sheet).toHaveAttribute("role", "dialog");
    await page.waitForTimeout(400);
    const s = await box(sheet);
    expect(Math.abs(s.b - 844)).toBeLessThanOrEqual(1);
    const items = page.getByRole("menuitem");
    const heights = await items.evaluateAll((els) =>
      els.map((el) => el.getBoundingClientRect().height),
    );
    expect(heights.length).toBe(5);
    for (const h of heights) expect(h).toBeGreaterThanOrEqual(44);
    expect(s.h).toBeLessThanOrEqual(844 * 0.6 + 1);
    const safe = await sheet.evaluate((el) => {
      const cs = getComputedStyle(el);
      return {
        pb: parseFloat(cs.paddingBottom),
        cls: el.className,
      };
    });
    expect(safe.pb).toBeGreaterThanOrEqual(8);
    expect(safe.cls).toContain("pb-safe-2");
    await page.keyboard.press("Escape");

    await scene(page, "live-row", { width: 512, height: 844 });
    await rowTrigger(page).click();
    await settled(page);
    await expect(page.locator(CONTENT)).toHaveAttribute("role", "menu");
    await expect(page.getByRole("dialog")).toHaveCount(0);
  });

  test("P2 MNU-10 [viewport]: a long label truncates at 320px with a tooltip; the menu is never wider than 320px", async ({
    page,
  }) => {
    await scene(page, "live-truncate");
    await page.getByRole("button", { name: "Long labels" }).click();
    await settled(page);
    const s = await box(page.locator(CONTENT));
    expect(s.w).toBeLessThanOrEqual(320.5);
    const label = page
      .locator('[data-slot="dropdown-menu-item-label"]')
      .first();
    const cut = await label.evaluate((el) => el.scrollWidth > el.clientWidth);
    expect(cut).toBe(true);
    await label.hover();
    await expect(page.getByRole("tooltip")).toContainText(
      "Approve every quarantined version",
    );
    // A short label has no tooltip.
    await page
      .getByRole("menuitem", { name: "Copy digest" })
      .locator("span")
      .first()
      .hover();
    await expect(page.getByRole("tooltip")).toHaveCount(0);
  });

  test("P2 MNU-10 [viewport]: the shortcut hint is hidden on a touch device", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ ...COARSE_CONTEXT_OPTIONS });
    const page = await ctx.newPage();
    await scene(page, "live-row", { width: 840 });
    await rowTrigger(page).tap();
    await expect(page.getByRole("dialog")).toBeVisible();
    await expect(
      page.locator('[data-slot="dropdown-menu-shortcut"] [data-slot="kbd"]'),
    ).toBeHidden();
    await ctx.close();
    const fine = await browser.newContext();
    const finePage = await fine.newPage();
    await scene(finePage, "live-row", { width: 840 });
    await rowTrigger(finePage).click();
    await settled(finePage);
    await expect(
      finePage.locator(
        '[data-slot="dropdown-menu-shortcut"] [data-slot="kbd"]',
      ),
    ).toBeVisible();
    await fine.close();
  });

  for (const width of [390, 1280]) {
    test(`P4 MNU-04 [viewport]: the row trigger is visible without hover at ${width}px and 32px comfortable, 28px compact`, async ({
      page,
    }) => {
      await scene(page, "live-row", { width });
      await expect(rowTrigger(page)).toBeVisible();
      const opacity = await rowTrigger(page).evaluate(
        (el) => getComputedStyle(el).opacity,
      );
      expect(opacity).toBe("1");
      const b = await box(rowTrigger(page));
      expect(b.w).toBe(32);
      expect(b.h).toBe(32);
      await scene(page, "live-row", { width, density: "compact" });
      const c = await box(rowTrigger(page));
      expect(c.w).toBe(28);
      expect(c.h).toBe(28);
    });
  }

  test("P4 MNU-04 [viewport]: the row trigger is 44px on a touch device", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ ...COARSE_CONTEXT_OPTIONS });
    const page = await ctx.newPage();
    await scene(page, "live-row", { width: 390 });
    const b = await box(rowTrigger(page));
    expect(b.w).toBe(44);
    expect(b.h).toBe(44);
    await ctx.close();
  });

  test("P5 MNU-06 [viewport]: with touch the submenu is a drill-in list; Back pops and focus returns to the sub trigger", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ ...COARSE_CONTEXT_OPTIONS });
    const page = await ctx.newPage();
    await scene(page, "live-view", { width: 840 });
    await page.getByRole("button", { name: "View options" }).tap();
    await expect(page.getByRole("dialog")).toBeVisible();
    await page.getByRole("menuitem", { name: "Move to tenant" }).tap();
    const back = page.getByRole("button", { name: "Back" });
    await expect(back).toBeFocused();
    await expect(
      page.getByRole("menuitem", { name: "platform-team" }),
    ).toBeVisible();
    await expect(
      page.getByRole("menuitem", { name: "Copy digest" }),
    ).toHaveCount(0);
    await back.tap();
    await expect(
      page.getByRole("menuitem", { name: "Move to tenant" }),
    ).toBeFocused();
    await ctx.close();
  });

  test("P6 MNU-07 [visual]: the layer is 300 outside a dialog, 430 inside; only one menu is open", async ({
    page,
  }) => {
    await scene(page, "live-row");
    await rowTrigger(page).click();
    await settled(page);
    expect(
      await page.locator(CONTENT).evaluate((el) => getComputedStyle(el).zIndex),
    ).toBe("300");
    await page.keyboard.press("Escape");

    await scene(page, "live-dialog");
    await page.getByRole("button", { name: "Dialog menu" }).click();
    await settled(page);
    expect(
      await page.locator(CONTENT).evaluate((el) => getComputedStyle(el).zIndex),
    ).toBe("430");

    await scene(page, "live-pair");
    await page.getByRole("button", { name: "First menu" }).click();
    await settled(page);
    await page.getByRole("button", { name: "Second menu" }).click();
    await expect(
      page.getByRole("menuitem", { name: "Block version" }),
    ).toBeVisible();
    await expect(page.locator(CONTENT)).toHaveCount(1);
  });

  test("P7 G-07 G-08 [visual]: forced colors give the highlighted item an outline", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await scene(page, "live-row");
    await rowTrigger(page).click();
    await settled(page);
    await page.keyboard.press("ArrowDown");
    const outline = await page
      .getByRole("menuitem", { name: "Approve version" })
      .evaluate((el) => {
        const cs = getComputedStyle(el);
        return { w: cs.outlineWidth, s: cs.outlineStyle };
      });
    expect(outline.s).toBe("solid");
    expect(outline.w).toBe("2px");
  });

  test("P8 G-32 [visual]: under reduced motion the menu does not animate", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await scene(page, "live-row");
    await rowTrigger(page).click();
    await settled(page);
    const name = await page
      .locator(CONTENT)
      .evaluate((el) => getComputedStyle(el).animationName);
    expect(name).toBe("none");
  });

  test("P9 MNU-08 [viewport]: an unavailable item stays focusable and shows its reason on arrow focus", async ({
    page,
  }) => {
    await scene(page, "live-row");
    await rowTrigger(page).focus();
    await page.keyboard.press("Enter");
    await settled(page);
    await expect(
      page.getByRole("menuitem", { name: "Approve version" }),
    ).toBeFocused();
    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("ArrowDown");
    await expect(
      page.getByRole("menuitem", { name: "Revoke token" }),
    ).toBeFocused();
    await expect(page.getByRole("tooltip")).toContainText(
      "Requires versions:write",
    );
  });

  test("P10 MNU-02 [viewport]: the search filters and the menu scrolls inside at 60dvh", async ({
    page,
  }) => {
    await scene(page, "live-search", { height: 400 });
    await page.getByRole("button", { name: "Filter ecosystems" }).click();
    await settled(page);
    const s = await box(page.locator(CONTENT));
    expect(s.h).toBeLessThanOrEqual(400 * 0.6 + 1);
    await page.keyboard.type("py");
    await expect(page.getByRole("menuitem")).toHaveCount(1);
  });
});
