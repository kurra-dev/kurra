import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("list");

// Browser cases for the rows a screenshot of the specimen cannot show. They drive the harness states
// (list.states.tsx) so tokens, density, pointer and container are the real ones.
const opacity = (page: Page, sel: string) =>
  page.locator(sel).evaluate((el) => Number(getComputedStyle(el).opacity));

const ACTION = '[data-slot="list-item-action"]';

// The harness cell shrinks to its content unless given a width (cw); pin it for container-dependent cases.
const pinWidth = (page: Page, px: number) =>
  page.evaluate((w) => {
    document.querySelector<HTMLElement>(".harness .state")!.style.width =
      `${w}px`;
  }, px);

test.describe("list browser behavior", () => {
  test("P2 LST-04 [viewport]: meta is hidden under 720 of container content width, at 719 and 720", async ({
    page,
  }) => {
    await openState(page, { slug: "list", stateId: "wide-plain", width: 1280 });
    const meta = page.locator('[data-slot="list-item-meta"]').first();
    // The list has a 1px border each side: content width = border box - 2.
    const setContent = (content: number) =>
      page.evaluate((w) => {
        const state = document.querySelector<HTMLElement>(".harness .state")!;
        state.style.width = `${w + 2}px`;
      }, content);
    await setContent(720);
    await expect(meta).toBeVisible();
    await setContent(719);
    await expect(meta).toBeHidden();
    await setContent(721);
    await expect(meta).toBeVisible();
    // Under 720 only the action stays trailing, on the right edge of the row.
    await setContent(719);
    const row = await page
      .locator('[data-slot="list-item"]')
      .first()
      .boundingBox();
    const act = await page.locator(ACTION).first().boundingBox();
    expect(act!.x + act!.width).toBeLessThanOrEqual(row!.x + row!.width);
    expect(act!.x + act!.width).toBeGreaterThan(row!.x + row!.width - 24);
  });

  test("P2 LST-04 [viewport]: under 360 the second line is one fact plus N more, at 359 and 360", async ({
    page,
  }) => {
    await openState(page, { slug: "list", stateId: "facts", width: 840 });
    const more = page.getByRole("button", { name: "Show 2 more details" });
    const setContent = (content: number) =>
      page.evaluate((w) => {
        document.querySelector<HTMLElement>(".harness .state")!.style.width =
          `${w + 2}px`;
      }, content);
    await setContent(360);
    await expect(more).toBeHidden();
    await setContent(359);
    await expect(more).toBeVisible();
    await expect(more).toHaveText("2 more");
    await setContent(361);
    await expect(more).toBeHidden();
  });

  test("P2 LST-04 [viewport]: a long primary line end-truncates with the full text in a tooltip", async ({
    page,
  }) => {
    await openState(page, { slug: "list", stateId: "truncation", width: 360 });
    const primary = page.locator('[data-slot="list-item-primary"]').first();
    const style = await primary.evaluate((el) => {
      const cs = getComputedStyle(el);
      return [cs.textOverflow, cs.whiteSpace, el.scrollWidth > el.clientWidth];
    });
    expect(style).toEqual(["ellipsis", "nowrap", true]);
    await primary.hover();
    await expect(page.getByRole("tooltip")).toContainText(
      "a-very-long-package-name",
    );
    const secondary = page.locator('[data-slot="list-item-secondary"]').first();
    const h = await secondary.evaluate(
      (el) => el.getBoundingClientRect().height,
    );
    expect(h).toBe(16);
  });

  test("P3 LST-06 [keyboard][viewport]: the action is hidden at rest, shown on hover and on focus-within, at a wide container", async ({
    page,
  }) => {
    await openState(page, { slug: "list", stateId: "wide-plain", width: 1280 });
    await pinWidth(page, 1000);
    const first = '[data-slot="list-item"]:nth-child(1) ' + ACTION;
    const second = '[data-slot="list-item"]:nth-child(2) ' + ACTION;
    expect(await opacity(page, first)).toBe(0);
    await page.locator('[data-slot="list-item"]').nth(0).hover();
    expect(await opacity(page, first)).toBe(1);
    await page.mouse.move(0, 0);
    expect(await opacity(page, first)).toBe(0);
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(page.locator(first + " button")).toBeFocused();
    expect(await opacity(page, first)).toBe(1);
    expect(await opacity(page, second)).toBe(0);
  });

  test("P3 LST-06 [viewport]: the action is always visible under a coarse pointer", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await openState(page, { slug: "list", stateId: "wide-plain", width: 1280 });
    await pinWidth(page, 1000);
    expect(
      await opacity(page, '[data-slot="list-item"]:nth-child(1) ' + ACTION),
    ).toBe(1);
    await ctx.close();
  });

  test("P4 G-27 to G-30 [keyboard]: the focused option has a 2px inset ring, in both themes", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await openState(page, { slug: "list", stateId: "needs-review", theme });
      const row = page.locator(
        '[data-slot="list-item"][data-id="library/postgres"]',
      );
      await expect(row).toBeFocused();
      const ring = await row.evaluate((el) => {
        const cs = getComputedStyle(el);
        const probe = document.createElement("i");
        probe.style.color = "var(--brand)";
        document.body.appendChild(probe);
        const brand = getComputedStyle(probe).color;
        probe.remove();
        return {
          style: cs.outlineStyle,
          width: cs.outlineWidth,
          offset: cs.outlineOffset,
          color: cs.outlineColor,
          brand,
        };
      });
      expect(ring.style).toBe("solid");
      expect(ring.width).toBe("2px");
      expect(ring.offset).toBe("-2px");
      expect(ring.color).toBe(ring.brand);
    }
  });

  test("P5 G-32 [visual]: a live insert flashes for the flash duration, and not under reduced motion", async ({
    page,
  }) => {
    for (const reducedMotion of ["no-preference", "reduce"] as const) {
      await page.emulateMedia({ reducedMotion });
      await openState(page, { slug: "list", stateId: "lifecycle" });
      await page.getByRole("button", { name: "Add row" }).click();
      const added = page.locator('[data-slot="list-item"][data-id="added-1"]');
      await expect(added).toBeVisible();
      if (reducedMotion === "no-preference") {
        await expect(added).toHaveAttribute("data-flash", /in|out/);
        await expect(added).not.toHaveAttribute("data-flash", /.+/, {
          timeout: 2000,
        });
      } else {
        await expect(added).not.toHaveAttribute("data-flash", /.+/);
        const ms = await added.evaluate(
          (el) => getComputedStyle(el).transitionDuration,
        );
        expect(ms).toBe("0s");
      }
    }
  });

  test("P7 G-83 [visual]: skeleton rows and real rows have the same height, with no layout shift", async ({
    page,
  }) => {
    await openState(page, { slug: "list", stateId: "lifecycle" });
    await page.evaluate(() => {
      (window as unknown as { __cls: number }).__cls = 0;
      new PerformanceObserver((list) => {
        for (const e of list.getEntries() as unknown as {
          value: number;
          hadRecentInput: boolean;
        }[]) {
          if (!e.hadRecentInput)
            (window as unknown as { __cls: number }).__cls += e.value;
        }
      }).observe({ type: "layout-shift", buffered: false });
    });
    const heights = (sel: string) =>
      page
        .locator(sel)
        .evaluateAll((els) => els.map((e) => e.getBoundingClientRect().height));
    const list = page.locator('[data-slot="list"]');
    const real = await heights('[data-slot="list-item"]');
    const before = (await list.boundingBox())!.height;
    await page.getByRole("button", { name: "Start loading" }).click();
    await expect(
      page.locator('[data-slot="list-loading-row"]').first(),
    ).toBeVisible({ timeout: 2000 });
    const skeleton = await heights('[data-slot="list-loading-row"]');
    expect(skeleton).toEqual(real);
    expect((await list.boundingBox())!.height).toBe(before);
    await page.getByRole("button", { name: "Finish loading" }).click();
    await expect(page.locator('[data-slot="list-loading-row"]')).toHaveCount(
      0,
      { timeout: 3000 },
    );
    expect((await list.boundingBox())!.height).toBe(before);
    expect(
      await page.evaluate(() => (window as unknown as { __cls: number }).__cls),
    ).toBe(0);
  });

  test("P8 G-21 G-85 [viewport]: coarse rows are 52 (single-line) and 64 (two-line), the action target is at least 44", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await openState(page, {
      slug: "list",
      stateId: "single-line-action",
      width: 1280,
    });
    const single = await page
      .locator('[data-slot="list-item"]')
      .first()
      .boundingBox();
    expect(single!.height).toBe(52);
    const target = await page
      .locator(ACTION + " button")
      .first()
      .boundingBox();
    expect(target!.height).toBeGreaterThanOrEqual(44);
    await openState(page, { slug: "list", stateId: "wide-plain", width: 1280 });
    const two = await page
      .locator('[data-slot="list-item"]')
      .first()
      .boundingBox();
    expect(two!.height).toBe(64);
    await ctx.close();
  });

  test("P8 G-20 [viewport]: comfortable rows are 40 and 60, compact rows 36 and 52", async ({
    page,
  }) => {
    for (const [density, single, two] of [
      ["comfortable", 40, 60],
      ["compact", 36, 52],
    ] as const) {
      await openState(page, {
        slug: "list",
        stateId: "densities",
        width: 1280,
        density,
      });
      const rows = page.locator('[data-slot="list-item"]');
      expect((await rows.nth(0).boundingBox())!.height).toBe(single);
      expect((await rows.nth(1).boundingBox())!.height).toBe(two);
    }
  });

  test("P9 [viewport]: forced colors keep the selected row visible by outline and its box size", async ({
    page,
  }) => {
    await openState(page, { slug: "list", stateId: "needs-review" });
    const row = page.locator('[data-slot="list-item"][aria-selected="true"]');
    const before = await row.boundingBox();
    await page.emulateMedia({ forcedColors: "active" });
    const forced = await row.boundingBox();
    expect(forced!.height).toBe(before!.height);
    expect(forced!.width).toBe(before!.width);
    const outline = await row.evaluate(
      (el) => getComputedStyle(el).outlineStyle,
    );
    expect(outline).toBe("solid");
  });

  test("P9 [layering]: the list creates no layer: no z-index, no fixed descendants", async ({
    page,
  }) => {
    await openState(page, { slug: "list", stateId: "needs-review" });
    const info = await page.locator('[data-slot="list"]').evaluate((root) => {
      const all = [root, ...root.querySelectorAll("*")];
      return {
        z: all
          .map((e) => getComputedStyle(e).zIndex)
          .filter((z) => z !== "auto"),
        fixed: all.filter((e) => getComputedStyle(e).position === "fixed")
          .length,
      };
    });
    expect(info).toEqual({ z: [], fixed: 0 });
  });

  test("V5 [keyboard][viewport]: a virtualized listbox mounts a window, keeps focus mounted and scrolls to the last option on End", async ({
    page,
  }) => {
    await openState(page, { slug: "list", stateId: "virtualized" });
    const options = page.getByRole("option");
    const mounted = await options.count();
    expect(mounted).toBeGreaterThan(3);
    expect(mounted).toBeLessThan(60);
    await options.first().focus();
    await page.keyboard.press("End");
    const last = page.locator('[role="option"][data-id="v999"]');
    await expect(last).toBeFocused();
    await expect(last).toHaveAttribute("aria-posinset", "1000");
    await expect(last).toHaveAttribute("aria-setsize", "1000");
    expect(await options.count()).toBeLessThan(60);
  });
});
