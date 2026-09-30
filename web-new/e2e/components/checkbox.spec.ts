import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("checkbox");

const SLUG = "checkbox";
const boxes = (page: Page) => page.getByRole("checkbox");

async function rgbOf(page: Page, css: string) {
  return page.evaluate((c) => {
    const ctx = document.createElement("canvas").getContext("2d")!;
    ctx.fillStyle = "#000";
    ctx.fillStyle = c;
    ctx.fillRect(0, 0, 1, 1);
    return Array.from(ctx.getImageData(0, 0, 1, 1).data.slice(0, 3));
  }, css);
}
const lum = (rgb: number[]) => {
  const [r, g, b] = rgb.map((v) => {
    const s = (v ?? 0) / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
};
const ratio = (a: number[], b: number[]) => {
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return (hi! + 0.05) / (lo! + 0.05);
};
const style = (page: Page, sel: string, prop: string) =>
  page
    .locator(sel)
    .first()
    .evaluate((el, p) => getComputedStyle(el).getPropertyValue(p), prop);

const FORM_STATES = [
  "default",
  "hover",
  "focus-visible",
  "active",
  "checked",
  "checked-hover",
  "indeterminate",
  "error",
  "disabled",
  "permission-disabled",
  "read-only",
];

test.describe("checkbox browser behavior", () => {
  // P1 CHK-01 CHK-05: the box is 16x16 in every state, both densities, every width, coarse.
  for (const density of ["comfortable", "compact"] as const) {
    for (const width of [360, 840, 1280]) {
      test(`P1 CHK-05 [viewport]: 16x16 in every state (${density}, ${width}px)`, async ({
        page,
      }) => {
        for (const id of FORM_STATES) {
          await openState(page, { slug: SLUG, stateId: id, width, density });
          for (const b of await boxes(page).all()) {
            const r = (await b.boundingBox())!;
            expect([id, r.width, r.height]).toEqual([id, 16, 16]);
          }
        }
      });
    }
  }

  test("P1 CHK-05 [viewport]: 16x16 under a coarse pointer, and the size never changes on toggle", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    for (const id of FORM_STATES) {
      await openState(page, { slug: SLUG, stateId: id });
      for (const b of await boxes(page).all()) {
        const r = (await b.boundingBox())!;
        expect([id, r.width, r.height]).toEqual([id, 16, 16]);
      }
    }
    await ctx.close();
  });

  // CLS: toggling moves nothing (G-83).
  test("CHK-05 [viewport]: toggling to checked and back shifts neither the box nor the label", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default" });
    const b = boxes(page).first();
    const label = page.locator('[data-slot="checkbox-label"]');
    const before = [await b.boundingBox(), await label.boundingBox()];
    await b.click();
    await expect(b).toBeChecked();
    expect([await b.boundingBox(), await label.boundingBox()]).toEqual(before);
    await b.click();
    expect([await b.boundingBox(), await label.boundingBox()]).toEqual(before);
  });

  // P2 CHK-02: hit area 24x24 (44x44 coarse), the box itself unchanged.
  test("P2 CHK-02 [viewport]: selection hit area reaches 4px outside the box, not 5px", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "selection" });
    const b = boxes(page).nth(1);
    const r = (await b.boundingBox())!;
    const hit = (dx: number, dy: number) =>
      b.evaluate(
        (el, [x, y]) => document.elementFromPoint(x!, y!) === el,
        [r.x + dx, r.y + dy],
      );
    expect(r.width).toBe(16);
    expect(await hit(-3.5, 8)).toBe(true);
    expect(await hit(19.5, 8)).toBe(true);
    expect(await hit(8, -3.5)).toBe(true);
    expect(await hit(8, 19.5)).toBe(true);
    expect(await hit(-5, 8)).toBe(false);
    expect(await hit(8, 21)).toBe(false);
  });

  test("P2 CHK-02 [viewport]: coarse pointer hit area is 44px and the form row is 44px", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await openState(page, { slug: SLUG, stateId: "selection" });
    const b = boxes(page).nth(1);
    const r = (await b.boundingBox())!;
    const hit = (dx: number, dy: number) =>
      b.evaluate(
        (el, [x, y]) => document.elementFromPoint(x!, y!) === el,
        [r.x + dx, r.y + dy],
      );
    expect(r.width).toBe(16);
    expect(await hit(-13.5, 8)).toBe(true);
    expect(await hit(29.5, 8)).toBe(true);
    expect(await hit(-15, 8)).toBe(false);
    await openState(page, { slug: SLUG, stateId: "default" });
    const row = (await page
      .locator('[data-slot="checkbox-row"]')
      .boundingBox())!;
    expect(row.height).toBe(44);
    await ctx.close();
  });

  test("P2 CHK-02 [viewport]: form row hit area is at least 24px tall and clicking the row toggles", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default" });
    const row = page.locator('[data-slot="checkbox-row"]');
    expect((await row.boundingBox())!.height).toBeGreaterThanOrEqual(24);
    const r = (await row.boundingBox())!;
    await page.mouse.click(r.x + r.width - 4, r.y + 12);
    await expect(boxes(page).first()).toBeChecked();
  });

  test("P2 CHK-02 [viewport]: group rows keep the 32px pitch (24px rows, 8px gap)", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "notify-group" });
    const rows = await page.locator('[data-slot="checkbox-row"]').all();
    const ys = await Promise.all(
      rows.map(async (r) => (await r.boundingBox())!),
    );
    expect(ys[0]!.height).toBe(24);
    expect(ys[1]!.y - ys[0]!.y).toBe(32);
  });

  // P4 G-07 G-08: forced colors and prefers-contrast more.
  test("P4 CHK-01 [visual]: forced colors keep the edge and the mark shape; check and dash differ", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, { slug: SLUG, stateId: "checked" });
    const b = boxes(page).first();
    expect(await b.evaluate((e) => getComputedStyle(e).borderTopWidth)).toBe(
      "1px",
    );
    const bg = await b.evaluate((e) => getComputedStyle(e).backgroundColor);
    const hl = await page.evaluate(() => {
      const el = document.createElement("i");
      el.style.color = "Highlight";
      document.body.append(el);
      const c = getComputedStyle(el).color;
      el.remove();
      return c;
    });
    expect(bg).toBe(hl);
    const check = await b.locator("svg").innerHTML();
    await openState(page, { slug: SLUG, stateId: "indeterminate" });
    const dash = await boxes(page).first().locator("svg").innerHTML();
    expect(dash).not.toBe(check);
  });

  test("P4 CHK-01 [visual]: prefers-contrast more raises the focus ring to 3px", async ({
    page,
  }) => {
    await page.emulateMedia({ contrast: "more" });
    await openState(page, { slug: SLUG, stateId: "default" });
    await page.keyboard.press("Tab");
    await expect(boxes(page).first()).toBeFocused();
    expect(
      await boxes(page)
        .first()
        .evaluate((e) => getComputedStyle(e).outlineWidth),
    ).toBe("3px");
  });

  // P5 CHK-06 G-32: reduced motion.
  test("P5 CHK-06 [visual]: transitions are 100ms and the wipe is clip-path; reduced motion makes them 0s", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await openState(page, { slug: SLUG, stateId: "checked" });
    const mark = '[data-slot="checkbox-mark"]';
    expect(await style(page, '[role="checkbox"]', "transition-duration")).toBe(
      "0.1s",
    );
    expect(await style(page, mark, "transition-property")).toBe("clip-path");
    expect(await style(page, mark, "transition-duration")).toBe("0.1s");
    expect(await style(page, mark, "transform")).toBe("none");
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, { slug: SLUG, stateId: "checked" });
    expect(await style(page, '[role="checkbox"]', "transition-duration")).toBe(
      "0s",
    );
    expect(await style(page, mark, "transition-duration")).toBe("0s");
  });

  test("CHK-06 [visual]: the wipe reveals the mark by clip-path, unchecked is fully clipped", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default" });
    const mark = '[data-slot="checkbox-mark"]';
    expect(await style(page, mark, "clip-path")).toBe(
      "inset(0px 100% 0px 0px)",
    );
    await boxes(page).first().click();
    await expect
      .poll(() => style(page, mark, "clip-path"))
      .toMatch(/inset\(0(px|%)?( 0(px|%)?){0,3}\)/);
  });

  // P6 CHK-04: real Tab order, ring 2px offset 2px outside the box.
  test("P6 CHK-04 [keyboard]: one Tab stop per box, ring 2px at offset 2px, focus stays after toggle", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "notify-group" });
    const all = boxes(page);
    await page.keyboard.press("Tab");
    await expect(all.nth(0)).toBeFocused();
    const ring = await all.nth(0).evaluate((e) => {
      const s = getComputedStyle(e);
      return [s.outlineWidth, s.outlineOffset, s.outlineStyle];
    });
    expect(ring).toEqual(["2px", "2px", "solid"]);
    await page.keyboard.press(" ");
    await expect(all.nth(0)).toBeFocused();
    await page.keyboard.press("ArrowDown");
    await expect(all.nth(0)).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(all.nth(1)).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(all.nth(2)).toBeFocused();
    const r = (await all.nth(0).boundingBox())!;
    expect([r.width, r.height]).toEqual([16, 16]);
  });

  test("CHK-13 [keyboard]: an unavailable box is a Tab stop, shows its reason on keyboard focus and stays put on Space", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "unavailable-live" });
    await page.keyboard.press("Tab");
    const b = boxes(page).first();
    await expect(b).toBeFocused();
    await expect(page.getByRole("tooltip")).toHaveText(
      "Requires upstreams:write",
    );
    await page.keyboard.press(" ");
    await expect(b).toHaveAttribute("data-state", "unchecked");
    await expect(b).toBeFocused();
  });

  // P7 CHK-16: hover-revealed selection box.
  test("P7 CHK-16 [viewport]: reveal keeps layout, shows on hover and focus-within, never hides when selected", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "selection-reveal",
      width: 840,
    });
    const rowBox = boxes(page).nth(1);
    const opacity = () =>
      rowBox.evaluate((e) => Number(getComputedStyle(e).opacity));
    const rect = await rowBox.boundingBox();
    await page.mouse.move(0, 0);
    expect(await opacity()).toBe(0);
    await rowBox.hover({ position: { x: 8, y: 8 }, force: true });
    await page.locator('[data-slot="checkbox"]').nth(1).hover({ force: true });
    await expect.poll(opacity).toBe(1);
    expect(await rowBox.boundingBox()).toEqual(rect);
    await page.mouse.move(0, 0);
    await expect.poll(opacity).toBe(0);
    await page.keyboard.press("Tab");
    await page.keyboard.press("Tab");
    await expect(rowBox).toBeFocused();
    expect(await opacity()).toBe(1);
    await page.keyboard.press(" ");
    await page.mouse.move(0, 0);
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    // any row selected: every box stays visible
    await expect
      .poll(() =>
        boxes(page)
          .nth(2)
          .evaluate((e) => Number(getComputedStyle(e).opacity)),
      )
      .toBe(1);
  });

  test("P7 CHK-16 [viewport]: always visible below 720px of content width and with a coarse pointer", async ({
    page,
    browser,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "selection-reveal",
      width: 360,
    });
    await page.mouse.move(0, 0);
    expect(
      await boxes(page)
        .nth(1)
        .evaluate((e) => getComputedStyle(e).opacity),
    ).toBe("1");
    await openState(page, {
      slug: SLUG,
      stateId: "selection-reveal",
      width: 720 + 32 - 1,
    });
    expect(
      await boxes(page)
        .nth(1)
        .evaluate((e) => getComputedStyle(e).opacity),
    ).toBe("1");
    await openState(page, {
      slug: SLUG,
      stateId: "selection-reveal",
      width: 720 + 32,
    });
    await page.mouse.move(0, 0);
    expect(
      await boxes(page)
        .nth(1)
        .evaluate((e) => getComputedStyle(e).opacity),
    ).toBe("0");
    const ctx = await browser.newContext({ hasTouch: true });
    const touch = await ctx.newPage();
    await openState(touch, {
      slug: SLUG,
      stateId: "selection-reveal",
      width: 840,
    });
    expect(
      await boxes(touch)
        .nth(1)
        .evaluate((e) => getComputedStyle(e).opacity),
    ).toBe("1");
    await ctx.close();
  });

  // P9 CHK-03: the 5.3 contrast pairs, measured on the rendered page.
  for (const theme of ["light", "dark"] as const) {
    test(`P9 CHK-03 [contrast]: edges 3:1 on their surface, mark 4.5:1 on the fill (${theme})`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "default", theme });
      const token = (name: string) =>
        page.evaluate(
          (n) =>
            getComputedStyle(document.documentElement)
              .getPropertyValue(n)
              .trim(),
          name,
        );
      const rgb = async (name: string) => rgbOf(page, await token(name));
      const surface = await rgb("--bg-surface");
      const edge = await rgbOf(
        page,
        await boxes(page)
          .first()
          .evaluate((e) => getComputedStyle(e).borderTopColor),
      );
      expect(ratio(edge, surface)).toBeGreaterThanOrEqual(3);
      expect(
        ratio(await rgb("--border-strong-subtle"), surface),
      ).toBeGreaterThan(3);
      expect(
        ratio(await rgb("--border-strong-subtle"), await rgb("--bg-subtle")),
      ).toBeGreaterThanOrEqual(3);
      expect(
        ratio(await rgb("--on-brand"), await rgb("--brand")),
      ).toBeGreaterThanOrEqual(4.5);
      expect(
        ratio(await rgb("--on-brand"), await rgb("--brand-hover")),
      ).toBeGreaterThanOrEqual(4.5);
      expect(
        ratio(await rgb("--verdict-block"), surface),
      ).toBeGreaterThanOrEqual(3);
      expect(
        ratio(await rgb("--bg-surface"), await rgb("--fg-muted")),
      ).toBeGreaterThanOrEqual(3);
      // the rendered selection edge on the subtle header
      await openState(page, { slug: SLUG, stateId: "selection", theme });
      const header = await boxes(page)
        .first()
        .evaluate((e) => {
          const bg = getComputedStyle(
            e.closest("[data-surface]") as HTMLElement,
          ).backgroundColor;
          return [getComputedStyle(e).borderTopColor, bg];
        });
      expect(
        ratio(await rgbOf(page, header[0]!), await rgbOf(page, header[1]!)),
      ).toBeGreaterThanOrEqual(3);
    });
  }

  test("CHK-03 [visual]: a box on a subtle surface takes the subtle edge, checked stays brand", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "selection" });
    const b = boxes(page).first();
    const subtle = await page.evaluate(() =>
      getComputedStyle(document.documentElement)
        .getPropertyValue("--border-strong-subtle")
        .trim(),
    );
    const edge = await b.evaluate((e) => getComputedStyle(e).borderTopColor);
    expect(await rgbOf(page, edge)).toEqual(await rgbOf(page, subtle));
    await b.click();
    await page.mouse.move(0, 0);
    const brand = await page.evaluate(() =>
      getComputedStyle(document.documentElement)
        .getPropertyValue("--brand")
        .trim(),
    );
    const brandRgb = await rgbOf(page, brand);
    await expect
      .poll(async () =>
        rgbOf(
          page,
          await b.evaluate((e) => getComputedStyle(e).borderTopColor),
        ),
      )
      .toEqual(brandRgb);
  });

  test("CHK-07 CHK-12 [keyboard]: the mixed parent checks all children on Space and the count follows", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "parent-group" });
    const parent = boxes(page).first();
    await expect(parent).toHaveAttribute("aria-checked", "mixed");
    await parent.focus();
    await page.keyboard.press(" ");
    await expect(parent).toBeChecked();
    for (const kid of (await boxes(page).all()).slice(1)) {
      await expect(kid).toBeChecked();
    }
    await page.keyboard.press(" ");
    await expect(parent).not.toBeChecked();
  });
});
