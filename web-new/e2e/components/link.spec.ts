import { visualSuite } from "../support/visual";

visualSuite("link");

import { expect, test } from "@playwright/test";

import { openState } from "../support/visual";

const link = 'a[data-slot="link"]';

test.describe("link browser behavior", () => {
  test("LNK-06 P1: standalone is at least 24px tall on a fine pointer, 44px with touch; inline keeps the line height", async ({
    browser,
  }) => {
    const fine = await browser.newContext();
    const fp = await fine.newPage();
    await openState(fp, { slug: "link", stateId: "standalone" });
    expect(
      (await fp.locator(link).boundingBox())!.height,
    ).toBeGreaterThanOrEqual(24);
    await openState(fp, { slug: "link", stateId: "default" });
    expect((await fp.locator(link).boundingBox())!.height).toBeLessThan(24);
    await fine.close();

    const touch = await browser.newContext({ hasTouch: true });
    const tp = await touch.newPage();
    await openState(tp, { slug: "link", stateId: "standalone" });
    const box = (await tp.locator(link).boundingBox())!;
    expect(box.height).toBeGreaterThanOrEqual(44);
    expect(box.width).toBeGreaterThanOrEqual(44);
    await openState(tp, { slug: "link", stateId: "default" });
    expect((await tp.locator(link).boundingBox())!.height).toBeLessThan(24);
    await touch.close();
  });

  test("P2 [viewport]: at 359 and 360 a long standalone link wraps without truncating or scrolling", async ({
    page,
  }) => {
    for (const width of [359, 360]) {
      await openState(page, {
        slug: "link",
        stateId: "standalone-wrap",
        width,
      });
      const a = page.locator(link);
      const box = (await a.boundingBox())!;
      expect(box.height).toBeGreaterThan(30);
      expect(await a.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(
        true,
      );
      expect(
        await page.evaluate(
          () =>
            document.documentElement.scrollWidth <=
            document.documentElement.clientWidth,
        ),
      ).toBe(true);
    }
  });

  test("P3 hover does not change the box (G-83)", async ({ page }) => {
    await openState(page, { slug: "link", stateId: "default" });
    const before = (await page.locator(link).boundingBox())!;
    await page.locator(link).hover();
    const after = (await page.locator(link).boundingBox())!;
    expect(after.height).toBe(before.height);
    expect(after.width).toBe(before.width);
  });

  test("LNK-01 P3: inline underlines at rest with 1px, 2px on hover; identity has none at rest and 600 weight", async ({
    page,
  }) => {
    await openState(page, { slug: "link", stateId: "default" });
    const a = page.locator(link);
    const css = () =>
      a.evaluate((el) => {
        const c = getComputedStyle(el);
        return [
          c.textDecorationLine,
          c.textDecorationThickness,
          c.textUnderlineOffset,
        ];
      });
    expect(await css()).toEqual(["underline", "1px", "2px"]);
    await a.hover();
    expect((await css())[1]).toBe("2px");

    await openState(page, { slug: "link", stateId: "identity" });
    const id = page.locator(link);
    expect(
      await id.evaluate((el) => getComputedStyle(el).textDecorationLine),
    ).toBe("none");
    expect(await id.evaluate((el) => getComputedStyle(el).fontWeight)).toBe(
      "600",
    );
    await id.hover();
    expect(
      await id.evaluate((el) => getComputedStyle(el).textDecorationLine),
    ).toBe("underline");
  });

  test("P4 [forced colors]: LinkText is used and the underline is retained for every variant", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    for (const stateId of ["default", "identity", "muted"]) {
      await openState(page, { slug: "link", stateId });
      const r = await page.locator(link).evaluate((el) => {
        const probe = document.createElement("span");
        probe.style.color = "LinkText";
        document.body.append(probe);
        const expected = getComputedStyle(probe).color;
        probe.remove();
        const c = getComputedStyle(el);
        return { color: c.color, expected, line: c.textDecorationLine };
      });
      expect(r.line).toBe("underline");
      if (stateId === "default") expect(r.color).toBe(r.expected);
    }
  });

  test("P5 [reduced motion]: the color transition is instant", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, { slug: "link", stateId: "default" });
    expect(
      await page
        .locator(link)
        .evaluate((el) => getComputedStyle(el).transitionDuration),
    ).toBe("0s");
    await page.emulateMedia({ reducedMotion: "no-preference" });
    expect(
      await page
        .locator(link)
        .evaluate((el) => getComputedStyle(el).transitionDuration),
    ).not.toBe("0s");
  });

  test("P6 [keyboard]: the ring shows on keyboard focus, not on a mouse click", async ({
    page,
  }) => {
    await openState(page, { slug: "link", stateId: "default" });
    const a = page.locator(link);
    const outline = () => a.evaluate((el) => getComputedStyle(el).outlineStyle);
    await page.keyboard.press("Tab");
    await expect(a).toBeFocused();
    expect(await outline()).toBe("solid");
    await a.evaluate((el) => (el as HTMLElement).blur());
    await a.click();
    expect(await outline()).toBe("none");
  });

  test("LNK-07 P7 [keyboard]: a truncated link shows its full value on hover and focus; a short one shows none", async ({
    page,
  }) => {
    await openState(page, { slug: "link", stateId: "truncate" });
    const a = page.locator(link);
    const full = "@kurra/a-very-long-package-name";
    expect(await a.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(
      true,
    );
    await a.hover();
    await expect(page.locator('[data-slot="tooltip-content"]')).toHaveText(
      full,
      { timeout: 3000 },
    );
    await page.mouse.move(700, 700);
    await page.mouse.move(760, 740, { steps: 3 });
    await expect(page.locator('[data-slot="tooltip-content"]')).toHaveCount(0);
    await page.keyboard.press("Tab");
    await expect(a).toBeFocused();
    await expect(page.locator('[data-slot="tooltip-content"]')).toHaveText(
      full,
    );

    await openState(page, { slug: "link", stateId: "no-truncate" });
    await page.locator(link).hover();
    await page.waitForTimeout(800);
    await expect(page.locator('[data-slot="tooltip-content"]')).toHaveCount(0);
    await page.keyboard.press("Tab");
    await page.waitForTimeout(300);
    await expect(page.locator('[data-slot="tooltip-content"]')).toHaveCount(0);
  });

  test("LNK-09 P8: an unavailable link keeps its muted color on hover and shows its reason on focus", async ({
    page,
  }) => {
    await openState(page, { slug: "link", stateId: "unavailable-live" });
    const a = page.locator(link);
    const color = () => a.evaluate((el) => getComputedStyle(el).color);
    const rest = await color();
    await a.hover();
    expect(await color()).toBe(rest);
    expect(
      await a.evaluate((el) => getComputedStyle(el).textDecorationStyle),
    ).toBe("dotted");
    await page.mouse.move(600, 400);
    await page.keyboard.press("Tab");
    await expect(page.locator('[data-slot="tooltip-content"]')).toHaveText(
      "Requires governance:write",
    );
  });

  test("P9 [contrast]: brand, identity and muted text pass 4.5:1 on the surface in both themes", async ({
    page,
  }) => {
    const ratio = (a: number[], b: number[]) => {
      const lum = ([r, g, bl]: number[]) => {
        const f = (v: number) => {
          const s = v / 255;
          return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
        };
        return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(bl!);
      };
      const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
      return (hi! + 0.05) / (lo! + 0.05);
    };
    for (const theme of ["light", "dark"] as const) {
      for (const stateId of ["default", "identity", "muted"]) {
        await openState(page, { slug: "link", stateId, theme });
        const { fg, bg } = await page.locator(link).evaluate((el) => {
          const parse = (v: string) =>
            v
              .match(/[\d.]+/g)!
              .slice(0, 3)
              .map(Number);
          const surface = document.createElement("div");
          surface.style.background = "var(--bg-surface)";
          document.body.append(surface);
          const bg = parse(getComputedStyle(surface).backgroundColor);
          surface.remove();
          return { fg: parse(getComputedStyle(el).color), bg };
        });
        expect(ratio(fg, bg)).toBeGreaterThanOrEqual(4.5);
      }
    }
  });
});
