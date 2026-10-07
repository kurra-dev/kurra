import { expect, type Locator, type Page } from "@playwright/test";

/** The one open anchored popup (Radix popper wrapper) on the page. */
export const anchoredPopup = (page: Page) =>
  page.locator("[data-radix-popper-content-wrapper]");

/**
 * An anchored popup opened from `trigger` inside `panel` (a drawer or dialog): it is a popper
 * placed against the trigger, not a viewport-wide bottom sheet. Width no wider than the panel
 * plus the trigger, inside the viewport, adjacent to the trigger on the vertical axis, and its
 * left edge near the trigger's left edge.
 */
export async function openAnchoredAndExpect(
  page: Page,
  trigger: Locator,
  panel: Locator,
) {
  // The panel animates in: wait until its box stops moving.
  let last = "";
  await expect
    .poll(async () => {
      const now = JSON.stringify(await panel.boundingBox());
      const settled = now === last;
      last = now;
      return settled;
    })
    .toBe(true);
  // Measure first: an open modal popup hides its trigger from the accessibility tree.
  const [tBox, dBox] = await Promise.all([
    trigger.boundingBox(),
    panel.boundingBox(),
  ]);
  await trigger.click();
  const popup = anchoredPopup(page);
  await expect(popup).toHaveCount(1);
  await expect(popup).toBeVisible();
  await expect(page.locator(".rounded-t-sheet")).toHaveCount(0);
  const vp = page.viewportSize()!;
  const p = await popup.locator("> *").first().boundingBox();
  const t = tBox;
  const d = dBox;
  expect(p && t && d).toBeTruthy();
  expect(p!.width).toBeLessThanOrEqual(d!.width + t!.width);
  expect(p!.width).toBeLessThan(vp.width - 40);
  expect(p!.x).toBeGreaterThanOrEqual(0);
  expect(p!.x + p!.width).toBeLessThanOrEqual(vp.width + 1);
  expect(p!.y).toBeGreaterThanOrEqual(0);
  expect(p!.y + p!.height).toBeLessThanOrEqual(vp.height + 1);
  expect(Math.abs(p!.x - t!.x)).toBeLessThanOrEqual(6);
  const below = p!.y >= t!.y + t!.height - 2;
  const above = p!.y + p!.height <= t!.y + 2;
  expect(below || above).toBe(true);
}
