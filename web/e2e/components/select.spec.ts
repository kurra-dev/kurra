import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("select");

const trigger = (page: Page) => page.getByRole("combobox").first();
const popup = (page: Page) => page.locator('[data-slot="select-content"]');
const box = async (_page: Page, sel: ReturnType<typeof popup>) => {
  const b = await sel.boundingBox();
  if (!b) throw new Error("no box");
  return b;
};

test.describe("select browser behavior", () => {
  test("P1 [viewport]: trigger fills the container, 176px minimum, no overflow", async ({
    page,
  }) => {
    await openState(page, { slug: "select", stateId: "live-form", width: 360 });
    const t = await trigger(page).boundingBox();
    expect(t?.height).toBe(32);
    expect(t?.width).toBeGreaterThanOrEqual(176);
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth > window.innerWidth,
    );
    expect(overflow).toBe(false);
    await openState(page, {
      slug: "select",
      stateId: "live-long",
      width: 1280,
    });
    const narrow = await trigger(page).boundingBox();
    expect(narrow?.width).toBe(176);
  });

  test("P2 [visual][viewport]: popup 4px below, left aligned, trigger width, layer menu", async ({
    page,
  }) => {
    await openState(page, { slug: "select", stateId: "live-form" });
    const t = (await trigger(page).boundingBox())!;
    await trigger(page).click();
    await expect(popup(page)).toBeVisible();
    await page.waitForTimeout(400);
    const p = await box(page, popup(page));
    expect(Math.round(p.y - (t.y + t.height))).toBe(4);
    expect(Math.abs(p.x - t.x)).toBeLessThan(1);
    expect(Math.abs(p.width - t.width)).toBeLessThan(1);
    expect(
      await popup(page).evaluate((el) => getComputedStyle(el).zIndex),
    ).not.toBe("auto");
  });

  test("P2: flips above with a 4px gap near the bottom", async ({ page }) => {
    await openState(page, { slug: "select", stateId: "live-bottom" });
    const t = (await trigger(page).boundingBox())!;
    await trigger(page).click();
    await expect(popup(page)).toBeVisible();
    await page.waitForTimeout(400);
    const p = await box(page, popup(page));
    expect(Math.round(t.y - (p.y + p.height))).toBe(4);
    await expect(popup(page)).toHaveAttribute("data-side", "top");
  });

  test("P2: unchanged inside clipped and scaled ancestors (portaled)", async ({
    page,
  }) => {
    await openState(page, { slug: "select", stateId: "live-clipped" });
    const t = (await trigger(page).boundingBox())!;
    await trigger(page).click();
    await expect(popup(page)).toBeVisible();
    await page.waitForTimeout(400);
    const p = await box(page, popup(page));
    expect(Math.abs(p.x - t.x)).toBeLessThan(1);
    expect(p.y).toBeGreaterThan(t.y + t.height);
    expect(
      await popup(page).evaluate((el) => !!el.closest("[data-overlay-root]")),
    ).toBe(true);
  });

  test("P3 [visual]: popup tokens, semibold check on the selected option, trigger box equal across states", async ({
    page,
  }) => {
    await openState(page, { slug: "select", stateId: "live-form" });
    const closed = (await trigger(page).boundingBox())!;
    await trigger(page).click();
    await expect(popup(page)).toBeVisible();
    const st = await popup(page).evaluate((el) => {
      const s = getComputedStyle(el);
      const item = el.querySelector('[data-state="checked"]')!;
      const is = getComputedStyle(item);
      return {
        radius: s.borderRadius,
        pad: s.padding,
        border: s.borderTopWidth,
        max: s.maxHeight,
        rowH: item.getBoundingClientRect().height,
        weight: is.fontWeight,
        check: !!item.querySelector("svg"),
      };
    });
    expect(st.pad).toBe("4px");
    expect(st.border).toBe("1px");
    expect(st.max).toBe("320px");
    expect(st.rowH).toBe(32);
    expect(st.weight).toBe("600");
    expect(st.check).toBe(true);
    await page.keyboard.press("Escape");
    await expect(popup(page)).toHaveCount(0);
    const after = (await trigger(page).boundingBox())!;
    expect(after.height).toBe(closed.height);
    expect(after.width).toBe(closed.width);
  });

  test("P4 [visual]: a dark scope opens a dark popup on a light page", async ({
    page,
  }) => {
    await openState(page, { slug: "select", stateId: "live-dark-scope" });
    await trigger(page).click();
    await expect(popup(page)).toHaveAttribute("data-theme", "dark");
    const bg = await popup(page).evaluate(
      (el) => getComputedStyle(el).backgroundColor,
    );
    const light = await page.evaluate(() =>
      getComputedStyle(document.documentElement).getPropertyValue(
        "--bg-raised",
      ),
    );
    expect(bg).not.toBe(light);
    const [r, g, b] = bg.match(/\d+/g)!.map(Number);
    expect((r! + g! + b!) / 3).toBeLessThan(80);
  });

  test("P5 [keyboard]: Tab focus ring is 2px with a 1px offset and a brand edge", async ({
    page,
  }) => {
    await openState(page, { slug: "select", stateId: "live-form" });
    await page.keyboard.press("Tab");
    const s = await trigger(page).evaluate((el) => {
      const c = getComputedStyle(el);
      return { w: c.outlineWidth, o: c.outlineOffset, st: c.outlineStyle };
    });
    expect(s).toEqual({ w: "2px", o: "1px", st: "solid" });
  });

  test("P6 [visual]: a touch context renders a native 44px select and no Radix popup", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await openState(page, { slug: "select", stateId: "live-form" });
    const sel = page.locator('select[data-slot="select-native"]');
    await expect(sel).toBeVisible();
    expect((await sel.boundingBox())?.height).toBe(44);
    await expect(page.locator('[data-slot="select-trigger"]')).toHaveCount(0);
    await expect(popup(page)).toHaveCount(0);
    await ctx.close();
  });

  test("P7 [visual]: forced colors and contrast more keep the ring visible", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, { slug: "select", stateId: "live-form" });
    await page.keyboard.press("Tab");
    const fc = await trigger(page).evaluate(
      (el) => getComputedStyle(el).outlineStyle,
    );
    expect(fc).toBe("solid");
    await page.emulateMedia({ forcedColors: "none" });
    await page.evaluate(() =>
      document.documentElement.setAttribute("data-contrast", "more"),
    );
    const w = await trigger(page).evaluate(
      (el) => getComputedStyle(el).outlineWidth,
    );
    expect(w).toBe("3px");
  });

  test("P8 [visual]: reduced motion, no rise", async ({ page }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, { slug: "select", stateId: "live-form" });
    await trigger(page).click();
    const t = await popup(page).evaluate(
      (el) => getComputedStyle(el).transitionDuration,
    );
    expect(t.split(",").every((d) => parseFloat(d) === 0)).toBe(true);
  });

  test("P10 [axe]: closed and open, both themes", async ({ page }) => {
    for (const theme of ["light", "dark"] as const) {
      await openState(page, { slug: "select", stateId: "live-form", theme });
      const closed = await new AxeBuilder({ page })
        .disableRules(["region", "landmark-one-main", "page-has-heading-one"])
        .analyze();
      expect(closed.violations).toEqual([]);
      await trigger(page).click();
      await expect(popup(page)).toBeVisible();
      // Radix marks the rest of the page aria-hidden while open (modal, R-02): scan the popup only.
      const open = await new AxeBuilder({ page })
        .include('[data-slot="select-content"]')
        .disableRules(["region", "landmark-one-main", "page-has-heading-one"])
        .analyze();
      expect(open.violations).toEqual([]);
    }
  });

  test("P12 [visual]: inside a dialog the popup uses the dialog-menu layer above the dialog", async ({
    page,
  }) => {
    await openState(page, { slug: "select", stateId: "live-dialog" });
    await page.getByRole("combobox").click();
    await expect(popup(page)).toBeVisible();
    const z = await popup(page).evaluate((el) => getComputedStyle(el).zIndex);
    expect(z).toBe("430");
    await expect(popup(page)).toHaveAttribute("data-layer", "dialog-menu");
  });

  test("P-truncation: a long value is end-truncated and the trigger keeps its width", async ({
    page,
  }) => {
    await openState(page, { slug: "select", stateId: "live-long" });
    const cut = await page
      .locator('[data-slot="select-value"]')
      .evaluate((el) => el.scrollWidth > el.clientWidth);
    expect(cut).toBe(true);
    expect((await trigger(page).boundingBox())?.width).toBe(176);
  });
});
