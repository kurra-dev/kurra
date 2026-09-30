import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("search-field");

const SLUG = "search-field";
const box = (page: Page) => page.locator('[data-slot="text-input"]').first();
const input = (page: Page) =>
  page.locator('[data-slot="text-input-control"]').first();
const hint = (page: Page) => page.locator('[data-slot="kbd"]').first();

// Touch context plus the harness `pointer` param (see text-input.spec.ts).
async function openCoarse(page: Page, stateId: string, width = 390) {
  const params = new URLSearchParams({
    c: SLUG,
    s: stateId,
    theme: "light",
    w: String(width),
    density: "comfortable",
    pointer: "coarse",
  });
  await page.goto(`/?${params.toString()}`);
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
}

const tokenRgb = (page: Page, token: string) =>
  page.evaluate((t) => {
    const probe = document.createElement("i");
    probe.style.color = `var(${t})`;
    document.body.append(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    return c;
  }, token);

const luminance = (rgb: string) => {
  const [r, g, b] = (rgb.match(/[\d.]+/g) ?? []).slice(0, 3).map((v) => {
    const c = Number(v) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  }) as [number, number, number];
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
const contrast = (a: string, b: string) => {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [
    number,
    number,
  ];
  return (hi + 0.05) / (lo + 0.05);
};

// True when the point (dx, dy) from the element's top-left still hits the element itself.
const hitTest = (
  page: Page,
  name: string,
  points: [number, number][],
): Promise<boolean[]> =>
  page.getByRole("button", { name }).evaluate((el, pts) => {
    const r = el.getBoundingClientRect();
    return pts.map(
      ([dx, dy]) => document.elementFromPoint(r.left + dx, r.top + dy) === el,
    );
  }, points);

test.describe("search-field browser behavior", () => {
  test("P1 SRC-04 [viewport]: the hint shows only when the field container is 240px or wider, at 239, 240, 479 and 480", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "container-widths" });
    for (const [w, shown] of [
      [239, false],
      [240, true],
      [479, true],
      [480, true],
      [200, false],
    ] as const) {
      await page.evaluate((px) => {
        document.querySelector<HTMLElement>("[data-host]")!.style.width =
          `${px}px`;
      }, w);
      expect(await hint(page).isVisible(), `container ${w}`).toBe(shown);
    }
    // The shortcut still works with the hint hidden.
    await page.evaluate(() => {
      document.querySelector<HTMLElement>("[data-host]")!.style.width = "200px";
    });
    await page.keyboard.press("/");
    await expect(input(page)).toBeFocused();
  });

  test("P1 SRC-04 SRC-10 [viewport]: matrix 320x568 to 2560x1080, the field is visible and at least 200px wide, the hint follows the container", async ({
    page,
  }) => {
    for (const [vw, vh] of [
      [320, 568],
      [375, 667],
      [768, 1024],
      [1280, 800],
      [1920, 1080],
      [2560, 1080],
    ] as const) {
      await page.setViewportSize({ width: vw, height: vh });
      await openState(page, { slug: SLUG, stateId: "interactive", width: vw });
      const field = page.locator('[data-slot="search-field"]').first();
      const w = (await field.boundingBox())?.width ?? 0;
      expect(w, `${vw}`).toBeGreaterThanOrEqual(200);
      await expect(input(page)).toBeVisible();
      expect(await hint(page).isVisible(), `${vw}`).toBe(w >= 240);
    }
  });

  test("P2 SRC-08 [viewport]: the trigger is a labelled icon button under 768 of vp content and a field-like button at 768", async ({
    page,
  }) => {
    // Stage width includes 32px of padding: 799 gives 767 of vp content, 800 gives 768.
    await openState(page, {
      slug: SLUG,
      stateId: "top-bar-trigger",
      width: 799,
    });
    const trigger = page.getByRole("button", { name: "Search" });
    expect(await trigger.boundingBox()).toMatchObject({
      width: 32,
      height: 32,
    });
    await expect(hint(page)).toBeHidden();
    await openState(page, {
      slug: SLUG,
      stateId: "top-bar-trigger",
      width: 800,
    });
    expect((await trigger.boundingBox())?.width).toBe(220);
    await expect(hint(page)).toBeVisible();
  });

  test("P2 SRC-08 [viewport]: on a coarse pointer the collapsed trigger is 44px square", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      hasTouch: true,
      viewport: { width: 390, height: 700 },
    });
    const page = await ctx.newPage();
    await openCoarse(page, "top-bar-trigger");
    const trigger = page.getByRole("button", { name: "Search" });
    expect(await trigger.boundingBox()).toMatchObject({
      width: 44,
      height: 44,
    });
    await ctx.close();
  });

  test("P3 SRC-13 G-83 [visual]: leading icon 12px from the left border, hint and spinner 12px from the right border, equal across states", async ({
    page,
  }) => {
    const gaps = async (stateId: string, trailing: string) => {
      await openState(page, { slug: SLUG, stateId });
      return page.evaluate((sel) => {
        const b = document
          .querySelector('[data-slot="text-input"]')!
          .getBoundingClientRect();
        const lead = document
          .querySelector('[data-slot="text-input-adornment"] svg')!
          .getBoundingClientRect();
        const t = document.querySelector(sel)!.getBoundingClientRect();
        return { left: lead.left - b.left - 1, right: b.right - 1 - t.right };
      }, trailing);
    };
    const withHint = await gaps("hover", '[data-slot="kbd"]');
    expect(withHint.left).toBe(12);
    expect(withHint.right).toBeCloseTo(12, 5);
    const spinner = await gaps("searching", "svg.animate-spin");
    expect(spinner.left).toBe(12);
    expect(spinner.right).toBeCloseTo(12, 5);
    const filter = await gaps("filter-bar", '[data-slot="kbd"]');
    expect(filter.right).toBeCloseTo(withHint.right, 5);
    const section = await gaps("section-default", '[data-slot="kbd"]');
    expect(section.right).toBeCloseTo(withHint.right, 5);
  });

  test("P3 SRC-13 R-12 [visual]: Clear is 24px visual with a 32px hit area 4px from the border", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "filled" });
    const clear = page.getByRole("button", { name: "Clear search" });
    const c = await clear.boundingBox();
    const b = await box(page).boundingBox();
    expect(c).toMatchObject({ width: 24, height: 24 });
    // Hit area: 4px beyond the visual on every side (probes 3.2px in, 5.5px out: hit testing snaps to whole pixels), and 4px from the inner border edge.
    expect(
      await hitTest(page, "Clear search", [
        [-3.2, 12],
        [27.2, 12],
        [12, -3.2],
        [12, 27.2],
      ]),
    ).toEqual([true, true, true, true]);
    expect(
      await hitTest(page, "Clear search", [
        [-5.5, 12],
        [29.5, 12],
        [12, -5.5],
        [12, 29.5],
      ]),
    ).toEqual([false, false, false, false]);
    expect((b?.x ?? 0) + (b?.width ?? 0) - 1 - ((c?.x ?? 0) + 24)).toBe(8);
  });

  test("G-83 [visual]: the box never changes size when typing, showing the hint, the spinner or Clear", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "interactive" });
    const before = await box(page).boundingBox();
    await input(page).fill("lodash");
    await expect(
      page.getByRole("button", { name: "Clear search" }),
    ).toBeVisible();
    expect(await box(page).boundingBox()).toEqual(before);
    await input(page).fill("");
    expect(await box(page).boundingBox()).toEqual(before);
    await openState(page, { slug: SLUG, stateId: "searching" });
    const searching = await box(page).boundingBox();
    await openState(page, { slug: SLUG, stateId: "hover" });
    expect(searching?.height).toBe((await box(page).boundingBox())?.height);
  });

  test("P4 SRC-09 [visual]: a match has a fill and weight 600, in both themes and in forced colors", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await openState(page, { slug: SLUG, stateId: "highlight", theme });
      const style = await page
        .locator('mark[data-slot="search-highlight"]')
        .evaluate((el) => {
          const cs = getComputedStyle(el);
          return { weight: cs.fontWeight, bg: cs.backgroundColor };
        });
      expect(style.weight).toBe("600");
      expect(style.bg).toBe(await tokenRgb(page, "--match-bg"));
    }
    await page.emulateMedia({ forcedColors: "active" });
    expect(
      await page
        .locator("mark")
        .evaluate((el) => getComputedStyle(el).fontWeight),
    ).toBe("600");
  });

  test("P5 G-27 to G-30 [keyboard]: real Tab reaches the field with a 2px brand ring, Clear is a tab stop, / focuses the field", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "interactive" });
    await page.getByRole("button", { name: "Before" }).focus();
    await page.keyboard.press("Tab");
    await expect(input(page)).toBeFocused();
    const ring = await box(page).evaluate((el) => {
      const cs = getComputedStyle(el);
      return { w: cs.outlineWidth, style: cs.outlineStyle, c: cs.outlineColor };
    });
    expect(ring.w).toBe("2px");
    expect(ring.style).toBe("solid");
    expect(ring.c).toBe(await tokenRgb(page, "--brand"));

    await page.keyboard.type("lodash");
    await page.keyboard.press("Tab");
    await expect(
      page.getByRole("button", { name: "Clear search" }),
    ).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(input(page)).toHaveValue("");
    await expect(input(page)).toBeFocused();

    await page.getByLabel("Other").focus();
    await page.keyboard.press("/");
    await expect(page.getByLabel("Other")).toHaveValue("/");
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("/");
    await expect(input(page)).toBeFocused();
    await expect(input(page)).toHaveValue("");
  });

  test("SRC-03 [keyboard]: Escape clears, then blurs, in a real browser", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "filled" });
    await input(page).focus();
    await page.keyboard.press("Escape");
    await expect(input(page)).toHaveValue("");
    await expect(input(page)).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(input(page)).not.toBeFocused();
  });

  test("P6 G-21 G-82 [viewport]: with touch the field is 44px tall with 16px text, no hint, and Clear has a 44px hit area", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      hasTouch: true,
      viewport: { width: 390, height: 500 },
    });
    const page = await ctx.newPage();
    await openCoarse(page, "interactive");
    expect((await box(page).boundingBox())?.height).toBe(44);
    expect(
      await input(page).evaluate((el) => getComputedStyle(el).fontSize),
    ).toBe("16px");
    await expect(hint(page)).toBeHidden();
    await input(page).fill("lodash");
    const clear = await page
      .getByRole("button", { name: "Clear search" })
      .boundingBox();
    expect(clear?.width).toBeGreaterThanOrEqual(24);
    // 44px hit area: 10px beyond a 24px visual on every side.
    const mid = (clear?.height ?? 0) / 2;
    expect(
      await hitTest(page, "Clear search", [
        [-9.2, mid],
        [(clear?.width ?? 0) + 9.2, mid],
      ]),
    ).toEqual([true, true]);
    expect(
      await hitTest(page, "Clear search", [
        [-11.5, mid],
        [(clear?.width ?? 0) + 11.5, mid],
      ]),
    ).toEqual([false, false]);
    await input(page).focus();
    const inView = await input(page).evaluate((el) => {
      const r = el.getBoundingClientRect();
      const vv = window.visualViewport;
      return r.top >= 0 && r.bottom <= (vv?.height ?? window.innerHeight);
    });
    expect(inView).toBe(true);
    await ctx.close();
  });

  test("P7 G-07 G-08 G-32 [visual]: forced colors draw the icon with currentColor; reduced motion removes the transition and the spin", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "filled" });
    await page.emulateMedia({ forcedColors: "active" });
    const icon = await page.evaluate(() => {
      const svg = document.querySelector(
        '[data-slot="text-input-adornment"] svg',
      )!;
      const cs = getComputedStyle(svg);
      return { stroke: cs.stroke, color: cs.color };
    });
    expect(icon.stroke).toBe(icon.color);
    await page.emulateMedia({ forcedColors: "none", reducedMotion: "reduce" });
    expect(
      await box(page).evaluate((el) => getComputedStyle(el).transitionDuration),
    ).toMatch(/^0(\.0+)?s$/);
    await openState(page, { slug: SLUG, stateId: "searching" });
    expect(
      await page
        .locator("svg.animate-spin")
        .evaluate((el) => getComputedStyle(el).animationName),
    ).toBe("none");
  });

  test("P9 G-14 [contrast]: the pairs of contract 5.3 meet their ratios in both themes", async ({
    page,
  }) => {
    const pairs = [
      ["--fg-muted", "--bg-surface", 6.9],
      ["--fg-subtle", "--bg-surface", 5.7],
      ["--border-strong", "--bg-surface", 3.1],
      ["--fg-subtle", "--bg-subtle", 5.0],
      ["--fg-default", "--match-bg", 8.6],
    ] as const;
    for (const theme of ["light", "dark"] as const) {
      await openState(page, { slug: SLUG, stateId: "filled", theme });
      for (const [fg, bg, min] of pairs) {
        const ratio = contrast(
          await tokenRgb(page, fg),
          await tokenRgb(page, bg),
        );
        expect(ratio, `${theme} ${fg} on ${bg}`).toBeGreaterThanOrEqual(min);
      }
    }
  });
});
