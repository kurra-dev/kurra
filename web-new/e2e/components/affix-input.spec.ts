import { expect, test, type Locator, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("affix-input");

const box = (page: Page) => page.locator('[data-slot="text-input"]').first();
const input = (page: Page) =>
  page.locator('[data-slot="text-input-control"]').first();
const lead = (page: Page) =>
  page.locator('[data-slot="affix-input-leading"]').first();

async function openAt(
  page: Page,
  stateId: string,
  width: number,
  extra: Record<string, string> = {},
  theme = "light",
) {
  const params = new URLSearchParams({
    c: "affix-input",
    s: stateId,
    theme,
    w: String(width),
    density: "comfortable",
    pointer: "fine",
    cw: String(Math.max(width - 32, 100)),
    ...extra,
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

const css = (loc: Locator, prop: string) =>
  loc.evaluate((el, p) => getComputedStyle(el).getPropertyValue(p), prop);

test.describe("affix-input browser behavior", () => {
  test("P1 AFX-01 [visual][contrast]: one outer 1px --border-strong edge, square inner corners, 1px divider, edge contrast on --bg-surface in both themes", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await openState(page, {
        slug: "affix-input",
        stateId: "prefix-default",
        theme,
      });
      const edge = await css(box(page), "border-top-color");
      expect(edge).toBe(await tokenRgb(page, "--border-strong"));
      expect(await css(box(page), "border-top-width")).toBe("1px");
      expect(await css(box(page), "border-top-style")).toBe("solid");
      expect(await css(box(page), "overflow")).toBe("hidden");
      expect(
        parseFloat(await css(box(page), "border-top-left-radius")),
      ).toBeGreaterThan(0);
      // Segments carry no radius of their own: inner corners are square, the box clips the outer ones.
      expect(await css(lead(page), "border-top-right-radius")).toBe("0px");
      expect(await css(lead(page), "border-top-left-radius")).toBe("0px");
      expect(await css(lead(page), "border-right-width")).toBe("1px");
      expect(await css(lead(page), "border-right-color")).toBe(
        await tokenRgb(page, "--border-default"),
      );
      expect(await css(lead(page), "background-color")).toBe(
        await tokenRgb(page, "--bg-subtle"),
      );
      expect(
        contrast(edge, await tokenRgb(page, "--bg-surface")),
      ).toBeGreaterThanOrEqual(3);
    }
  });

  test("P1 AFX-01 [visual]: hover, error and disabled edges follow the group; the disabled segment is transparent", async ({
    page,
  }) => {
    await openState(page, { slug: "affix-input", stateId: "prefix-default" });
    await box(page).hover();
    expect(await css(box(page), "border-top-color")).toBe(
      await tokenRgb(page, "--fg-muted"),
    );
    await openState(page, { slug: "affix-input", stateId: "error" });
    expect(await css(box(page), "border-top-color")).toBe(
      await tokenRgb(page, "--verdict-block"),
    );
    await openState(page, { slug: "affix-input", stateId: "disabled" });
    expect(await css(box(page), "border-top-style")).toBe("dashed");
    expect(await css(box(page), "background-color")).toBe(
      await tokenRgb(page, "--bg-disabled"),
    );
    expect(await css(lead(page), "background-color")).toBe("rgba(0, 0, 0, 0)");
    expect(await css(lead(page), "color")).toBe(
      await tokenRgb(page, "--fg-disabled"),
    );
  });

  test("P2 AFX-04 [visual]: the longest allowed affixes at container 359 and 360 are not truncated, the input keeps 96px and nothing wraps", async ({
    page,
  }) => {
    for (const w of [359 + 32, 360 + 32]) {
      await openAt(page, "longest-affixes", w);
      for (const slot of ["leading", "trailing"]) {
        const seg = page.locator(`[data-slot="affix-input-${slot}"]`);
        const dims = await seg.evaluate((el) => ({
          sw: el.scrollWidth,
          cw: el.clientWidth,
          ws: getComputedStyle(el).whiteSpace,
        }));
        expect(dims.sw, `${slot} ${w}`).toBeLessThanOrEqual(dims.cw);
        expect(dims.ws).toBe("nowrap");
      }
      const boxes = page.locator('[data-slot="text-input"]');
      for (let i = 0; i < 2; i++) {
        const b = boxes.nth(i);
        const inp = b.locator("input");
        expect(
          (await inp.boundingBox())?.width,
          `input ${w}`,
        ).toBeGreaterThanOrEqual(96);
        expect((await b.boundingBox())?.height, `height ${w}`).toBe(32);
        expect((await b.boundingBox())?.width).toBeCloseTo(w - 32, 0);
      }
    }
  });

  test("P2 AFX-04 [visual]: a narrow box still keeps the input at 96px and the group on one line", async ({
    page,
  }) => {
    await openAt(page, "longest-affixes", 260);
    const b = page.locator('[data-slot="text-input"]').first();
    expect(
      (await b.locator("input").boundingBox())?.width,
    ).toBeGreaterThanOrEqual(96);
    expect((await b.boundingBox())?.height).toBe(32);
    expect(await css(b, "flex-wrap")).toBe("nowrap");
  });

  test("P3 AFX-05 [viewport]: on a coarse pointer the Copy target is 44px and sits 8px from the input", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      hasTouch: true,
      viewport: { width: 390, height: 500 },
    });
    const page = await ctx.newPage();
    await openAt(page, "icon-button-affix-copy", 390, { pointer: "coarse" });
    const copy = page.getByRole("button", { name: "Copy upstream URL" });
    const cb = await copy.boundingBox();
    expect(cb?.width).toBeGreaterThanOrEqual(44);
    expect(cb?.height).toBeGreaterThanOrEqual(44);
    const ib = await input(page).boundingBox();
    expect(cb!.x - (ib!.x + ib!.width)).toBe(8);
    await ctx.close();
  });

  test("P3 AFX-05 [viewport]: on a fine pointer the Copy target is at least 24px", async ({
    page,
  }) => {
    await openState(page, {
      slug: "affix-input",
      stateId: "icon-button-affix-copy",
    });
    const cb = await page
      .getByRole("button", { name: "Copy upstream URL" })
      .boundingBox();
    expect(cb?.width).toBeGreaterThanOrEqual(24);
    expect(cb?.height).toBeGreaterThanOrEqual(24);
  });

  test("P4 AFX-06 [visual]: a suffix unit sits inside the group beside a help line that can state it (composition baseline is owned by number-input)", async ({
    page,
  }) => {
    await openState(page, { slug: "affix-input", stateId: "suffix" });
    const b = await box(page).boundingBox();
    const s = await page
      .locator('[data-slot="affix-input-trailing"]')
      .boundingBox();
    expect(s!.x + s!.width).toBeLessThanOrEqual(b!.x + b!.width);
    expect(s!.y).toBeGreaterThanOrEqual(b!.y);
    expect(s!.y + s!.height).toBeLessThanOrEqual(b!.y + b!.height);
  });

  test("P5 G-27 to G-30 [keyboard]: real Tab puts a 2px --brand outline on the group, never a box-shadow; Copy is the second stop", async ({
    page,
  }) => {
    await openState(page, {
      slug: "affix-input",
      stateId: "icon-button-affix-copy",
    });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(input(page)).toBeFocused();
    expect(await css(box(page), "outline-style")).toBe("solid");
    expect(await css(box(page), "outline-width")).toBe("2px");
    expect(await css(box(page), "outline-color")).toBe(
      await tokenRgb(page, "--brand"),
    );
    expect(await css(box(page), "box-shadow")).toBe("none");
    await page.keyboard.press("Tab");
    await expect(
      page.getByRole("button", { name: "Copy upstream URL" }),
    ).toBeFocused();
    await page.keyboard.press("Tab");
    // Nothing else in the group takes a tab stop.
    expect(
      await page.evaluate(() =>
        document.activeElement?.closest('[data-slot="text-input"]'),
      ),
    ).toBeNull();
  });

  test("P6 G-07 G-08 G-32 [visual]: forced colors keep the edge and the divider, and reduced motion removes the border transition", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, { slug: "affix-input", stateId: "prefix-default" });
    expect(await css(box(page), "border-top-style")).toBe("solid");
    expect(await css(box(page), "border-top-width")).toBe("1px");
    expect(await css(lead(page), "border-right-style")).toBe("solid");
    expect(await css(lead(page), "border-right-width")).toBe("1px");
    const borderColor = await css(box(page), "border-top-color");
    expect(borderColor).not.toBe("rgba(0, 0, 0, 0)");
    await page.emulateMedia({ forcedColors: "none", reducedMotion: "reduce" });
    await openState(page, { slug: "affix-input", stateId: "prefix-default" });
    expect(await css(box(page), "transition-duration")).toBe("0s");
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await openState(page, { slug: "affix-input", stateId: "prefix-default" });
    expect(await css(box(page), "transition-duration")).toBe("0.1s");
  });

  test("clicking a segment focuses the input and box height never changes with or without affixes", async ({
    page,
  }) => {
    await openState(page, { slug: "affix-input", stateId: "prefix-default" });
    await lead(page).click();
    await expect(input(page)).toBeFocused();
    expect((await box(page).boundingBox())?.height).toBe(32);
    await input(page).fill("x");
    expect((await box(page).boundingBox())?.height).toBe(32);
  });
});
