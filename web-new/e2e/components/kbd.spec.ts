import { expect, test } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("kbd");

// Behavior that a screenshot of the fine-pointer specimen cannot show (KBD-06, R-34). The pattern for
// non-visual browser cases: open the harness URL of a state, assert on the DOM. The touch context makes
// `(pointer: coarse)` and `(hover: none)` match.
test.describe("kbd browser behavior", () => {
  test("KBD-06 [viewport]: a hint chip is display:none on a coarse pointer, visible on a fine one", async ({
    browser,
  }) => {
    const fine = await browser.newContext();
    const finePage = await fine.newPage();
    await openState(finePage, { slug: "kbd", stateId: "md" });
    await expect(finePage.locator('[data-slot="kbd"]')).toBeVisible();
    await fine.close();

    const touch = await browser.newContext({ hasTouch: true });
    const touchPage = await touch.newPage();
    await openState(touchPage, { slug: "kbd", stateId: "md" });
    await expect(touchPage.locator('[data-slot="kbd"]')).toBeHidden();
    await touch.close();
  });

  test("KBD-06 [viewport]: the host hint hides under 240px of host width, at 239 and 240 exactly", async ({
    page,
  }) => {
    await openState(page, { slug: "kbd", stateId: "host-widths" });
    const hostWidth = async (w: number) => {
      // The second host is 240px wide in the state; resize it to probe the threshold.
      await page.evaluate((px) => {
        const host = document.querySelectorAll<HTMLElement>(
          ".\\@container\\/x-kbd-host",
        )[1];
        if (host) host.style.width = `${px}px`;
      }, w);
      return page
        .locator(".\\@container\\/x-kbd-host")
        .nth(1)
        .locator('[data-slot="kbd"]')
        .isVisible();
    };
    expect(await hostWidth(240)).toBe(true);
    expect(await hostWidth(239)).toBe(false);
  });
});
