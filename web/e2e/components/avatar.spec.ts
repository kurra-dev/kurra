import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("avatar");

const size = async (page: Page, sel: string) =>
  page
    .locator(sel)
    .first()
    .evaluate((el) => {
      const r = el.getBoundingClientRect();
      return { w: r.width, h: r.height };
    });

test.describe("avatar browser behavior", () => {
  test("P1 AVT-03 [visual]: the four sizes measure 16, 20, 24 and 32 (human and machine)", async ({
    page,
  }) => {
    await openState(page, { slug: "avatar", stateId: "sizes" });
    const boxes = await page
      .locator('[data-slot="avatar"]')
      .evaluateAll((els) =>
        els.map((el) => [
          el.getBoundingClientRect().width,
          el.getBoundingClientRect().height,
        ]),
      );
    expect(boxes).toEqual([16, 20, 24, 32, 16, 20, 24, 32].map((n) => [n, n]));
    const machine = page.locator('[data-variant="machine"]').nth(1);
    expect(
      await machine.evaluate((el) => getComputedStyle(el).borderRadius),
    ).toBe("6px");
    const human = page.locator('[data-variant="human"]').nth(1);
    expect(
      await human.evaluate((el) => getComputedStyle(el).borderTopLeftRadius),
    ).not.toBe("6px");
  });

  test("P2 AVT-04 [viewport]: the stack shows 2 avatars at 359px and 3 at 360px, +N matches", async ({
    page,
  }) => {
    await openState(page, { slug: "avatar", stateId: "stack-tiers" });
    const count = async (id: string) => {
      const root = page.getByTestId(id);
      const avatars = await root
        .locator('[data-slot="avatar"]')
        .evaluateAll(
          (els) =>
            els.filter((e) => (e as HTMLElement).offsetParent !== null).length,
        );
      const more = await root
        .locator('[data-slot="avatar-overflow"]')
        .evaluateAll((els) =>
          els
            .filter((e) => (e as HTMLElement).offsetParent !== null)
            .map((e) => e.textContent),
        );
      return { avatars, more };
    };
    expect(await count("narrow")).toEqual({ avatars: 2, more: ["+3"] });
    expect(await count("wide")).toEqual({ avatars: 3, more: ["+2"] });
  });

  test("P3 AVT-06 [visual]: no presence dot or status element on an avatar or its button", async ({
    page,
  }) => {
    await openState(page, { slug: "avatar", stateId: "button-hover" });
    const btn = page.locator('[data-slot="avatar-button"]');
    expect(await btn.evaluate((el) => el.children.length)).toBe(1);
    const av = page.locator('[data-slot="avatar"]');
    expect(
      await av.evaluate((el) =>
        [...el.children].map((c) => c.getAttribute("data-slot")),
      ),
    ).toEqual(["avatar-fallback"]);
    for (const pseudo of ["::before", "::after"]) {
      expect(
        await av.evaluate((el, p) => getComputedStyle(el, p).content, pseudo),
      ).toMatch(/none|normal/);
    }
  });

  test("P4 G-27 to G-30 [keyboard]: Tab shows a 2px brand ring on the account button", async ({
    page,
  }) => {
    await openState(page, { slug: "avatar", stateId: "button-focus" });
    await page.keyboard.press("Tab");
    const btn = page.locator('[data-slot="avatar-button"]');
    await expect(btn).toBeFocused();
    const o = await btn.evaluate((el) => {
      const s = getComputedStyle(el);
      return [s.outlineStyle, s.outlineWidth, s.outlineOffset];
    });
    expect(o).toEqual(["solid", "2px", "2px"]);
  });

  test("P5 AVT-07, G-21 [viewport]: 32px visual, target at least 24px fine and 44px coarse", async ({
    page,
    browser,
  }) => {
    await openState(page, { slug: "avatar", stateId: "button-hover" });
    const fine = await size(page, '[data-slot="avatar-button"]');
    expect(fine.w).toBeGreaterThanOrEqual(24);
    expect(await size(page, '[data-slot="avatar"]')).toEqual({ w: 32, h: 32 });
    const touch = await browser.newContext({ hasTouch: true });
    const tp = await touch.newPage();
    await openState(tp, { slug: "avatar", stateId: "button-hover" });
    const coarse = await size(tp, '[data-slot="avatar-button"]');
    expect(coarse.w).toBeGreaterThanOrEqual(44);
    expect(coarse.h).toBeGreaterThanOrEqual(44);
    expect(await size(tp, '[data-slot="avatar"]')).toEqual({ w: 32, h: 32 });
    await touch.close();
  });

  test("P5 AVT-07: an interactive +N has a target of at least 24px fine and 44px coarse", async ({
    page,
    browser,
  }) => {
    await openState(page, { slug: "avatar", stateId: "stack-interactive" });
    const sel = '[data-slot="avatar-overflow"][data-limit="3"] button';
    const fine = await size(page, sel);
    expect(fine.w).toBeGreaterThanOrEqual(24);
    expect(fine.h).toBeGreaterThanOrEqual(24);
    const touch = await browser.newContext({ hasTouch: true });
    const tp = await touch.newPage();
    await openState(tp, { slug: "avatar", stateId: "stack-interactive" });
    const coarse = await size(tp, sel);
    expect(coarse.w).toBeGreaterThanOrEqual(44);
    expect(coarse.h).toBeGreaterThanOrEqual(44);
    await touch.close();
  });

  test("P6 G-09 [visual]: in dark an image avatar keeps its 1px ring and no filter", async ({
    page,
  }) => {
    await openState(page, { slug: "avatar", stateId: "image", theme: "dark" });
    const av = page.locator('[data-slot="avatar"]').first();
    const s = await av.evaluate((el) => {
      const c = getComputedStyle(el);
      const img = el.querySelector("img");
      return {
        border: c.borderTopWidth,
        filter: img ? getComputedStyle(img).filter : "no-img",
        hasImg: !!img,
      };
    });
    expect(s.border).toBe("1px");
    expect(s.filter === "none" || s.filter === "no-img").toBe(true);
  });

  test("P7 G-07 G-08 G-32 [visual]: forced colors and reduced motion keep shape and glyph", async ({
    page,
  }) => {
    await page.emulateMedia({
      forcedColors: "active",
      reducedMotion: "reduce",
    });
    await openState(page, { slug: "avatar", stateId: "sizes" });
    const machine = page.locator('[data-variant="machine"]').nth(1);
    expect(
      await machine.evaluate((el) => getComputedStyle(el).borderTopWidth),
    ).toBe("1px");
    expect(await machine.locator("svg").count()).toBe(1);
    const human = page.locator('[data-variant="human"]').nth(1);
    expect(
      await human.evaluate((el) =>
        parseFloat(getComputedStyle(el).borderTopLeftRadius),
      ),
    ).toBeGreaterThanOrEqual(10);
    await openState(page, { slug: "avatar", stateId: "button-hover" });
    expect(
      await page
        .locator('[data-slot="avatar-button"]')
        .evaluate((el) => getComputedStyle(el).transitionDuration),
    ).toMatch(/^0s$/);
  });

  test("CC-42 CLS: the loading avatar keeps its box when the skeleton appears", async ({
    page,
  }) => {
    await openState(page, { slug: "avatar", stateId: "loading-live" });
    const root = page.locator('[data-slot="avatar"]');
    const before = await root.boundingBox();
    await expect(root.locator('[data-slot="skeleton"]')).toBeVisible();
    const after = await root.boundingBox();
    expect(after).toEqual(before);
    expect(before?.width).toBe(20);
  });

  test("layering: the unavailable button tooltip opens above the page on keyboard focus", async ({
    page,
  }) => {
    await openState(page, { slug: "avatar", stateId: "button-unavailable" });
    await page.keyboard.press("Tab");
    await expect(page.getByRole("tooltip")).toContainText("Sign in again");
  });
});
