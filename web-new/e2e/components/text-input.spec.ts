import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("text-input");

const box = (page: Page) => page.locator('[data-slot="text-input"]').first();
const input = (page: Page) =>
  page.locator('[data-slot="text-input-control"]').first();

// Coarse pointer needs a touch context and the harness `pointer` param.
async function openCoarse(
  page: Page,
  stateId: string,
  { width = 390, density = "comfortable" } = {},
) {
  const params = new URLSearchParams({
    c: "text-input",
    s: stateId,
    theme: "light",
    w: String(width),
    density,
    pointer: "coarse",
  });
  await page.goto(`/?${params.toString()}`);
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
}

// The harness lays states in a grid cell; `cw` sets the cell to the stage content width so the box meets the vp.
async function openAtContent(
  page: Page,
  stateId: string,
  width: number,
  density = "comfortable",
) {
  const params = new URLSearchParams({
    c: "text-input",
    s: stateId,
    theme: "light",
    w: String(width),
    density,
    pointer: "fine",
    cw: String(Math.max(width - 32, 100)),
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

test.describe("text-input browser behavior", () => {
  test("P1 TXT-08 [viewport]: width stays within 160 and 640 at every harness width and fills the vp up to --form-max", async ({
    page,
  }) => {
    for (const w of [359, 360, 479, 480, 719, 720, 1920, 2560]) {
      await openAtContent(page, "default", w);
      const b = await box(page).boundingBox();
      const content = w - 32;
      expect(b?.width, `width ${w}`).toBeGreaterThanOrEqual(160);
      expect(b?.width, `width ${w}`).toBeLessThanOrEqual(640);
      expect(b?.width, `width ${w}`).toBeCloseTo(Math.min(content, 640), 0);
    }
  });

  test("P1 TXT-08 [viewport]: compact caps at 360px, lifted while the vp content is under 480 wide", async ({
    page,
  }) => {
    // Stage width includes 32px of padding: 511 gives 479 of content (fills), 512 gives 480 (capped).
    await openAtContent(page, "default", 511, "compact");
    const narrow = await box(page).boundingBox();
    expect(narrow?.height).toBe(28);
    expect(narrow?.width).toBeCloseTo(479, 0);
    await openAtContent(page, "default", 512, "compact");
    expect((await box(page).boundingBox())?.width).toBe(360);
    await openAtContent(page, "default", 1280, "compact");
    expect((await box(page).boundingBox())?.width).toBe(360);
    await openAtContent(page, "default", 1280);
    expect((await box(page).boundingBox())?.width).toBe(640);
  });

  test("P2 TXT-07 [viewport]: on a coarse pointer the field is 44px tall with 16px text and focus keeps it in view", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      hasTouch: true,
      viewport: { width: 390, height: 500 },
    });
    const page = await ctx.newPage();
    await openCoarse(page, "default");
    expect((await box(page).boundingBox())?.height).toBe(44);
    expect(
      await input(page).evaluate((el) => getComputedStyle(el).fontSize),
    ).toBe("16px");
    await input(page).focus();
    const inView = await input(page).evaluate((el) => {
      const r = el.getBoundingClientRect();
      const vv = window.visualViewport;
      return r.top >= 0 && r.bottom <= (vv?.height ?? window.innerHeight);
    });
    expect(inView).toBe(true);
    await ctx.close();
  });

  test("P3 TXT-02 TXT-03 [visual]: box height is 32 in every state without a glyph slot, and typing or clearing the placeholder never shifts it", async ({
    page,
  }) => {
    for (const id of ["default", "hover", "filled", "error", "disabled"]) {
      await openState(page, { slug: "text-input", stateId: id });
      expect((await box(page).boundingBox())?.height, id).toBe(32);
    }
    await openState(page, { slug: "text-input", stateId: "default" });
    const before = await box(page).boundingBox();
    await input(page).fill("x");
    const typed = await box(page).boundingBox();
    await input(page).fill("");
    const cleared = await box(page).boundingBox();
    expect(typed).toEqual(before);
    expect(cleared).toEqual(before);
  });

  test("P3 [visual]: the lock and spinner glyph slots are control-h square and the specimen box is 2px taller with one (spec conflict, see HANDOFFS)", async ({
    page,
  }) => {
    await openState(page, { slug: "text-input", stateId: "read-only" });
    const lock = page.locator('[data-slot="text-input-lock"]');
    await expect(lock).toBeVisible();
    const lb = await lock.boundingBox();
    expect(lb?.width).toBe(32);
    expect(lb?.height).toBe(32);
    expect((await box(page).boundingBox())?.height).toBe(34);
  });

  test("P4 G-07 G-08 [visual]: forced colors keep an outline on focus; prefers-contrast more makes the ring 3px", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, { slug: "text-input", stateId: "default" });
    await page.keyboard.press("Tab");
    await expect(input(page)).toBeFocused();
    expect(
      await box(page).evaluate((el) => getComputedStyle(el).outlineStyle),
    ).toBe("solid");
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    await openState(page, { slug: "text-input", stateId: "default" });
    await page.keyboard.press("Tab");
    expect(
      await box(page).evaluate((el) => getComputedStyle(el).outlineWidth),
    ).toBe("3px");
  });

  test("P5 G-32 [visual]: border transition is 0 under reduced motion and 100ms otherwise", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, { slug: "text-input", stateId: "default" });
    expect(
      await box(page).evaluate((el) => getComputedStyle(el).transitionDuration),
    ).toBe("0s");
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await openState(page, { slug: "text-input", stateId: "default" });
    expect(
      await box(page).evaluate((el) => getComputedStyle(el).transitionDuration),
    ).toBe("0.1s");
  });

  test("P6 G-27 to G-30 [keyboard]: Tab shows a 2px brand ring on the box and no ring while the input is unfocused", async ({
    page,
  }) => {
    await openState(page, { slug: "text-input", stateId: "default" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(input(page)).toBeFocused();
    const ring = await box(page).evaluate((el) => {
      const s = getComputedStyle(el);
      return { w: s.outlineWidth, st: s.outlineStyle, c: s.outlineColor };
    });
    expect(ring.st).toBe("solid");
    expect(ring.w).toBe("2px");
    expect(ring.c).toBe(await tokenRgb(page, "--brand"));

    // Chromium matches :focus-visible on a text field for pointer focus too (spec feedback in HANDOFFS).
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await expect(input(page)).not.toBeFocused();
    expect(
      await box(page).evaluate((el) => getComputedStyle(el).outlineStyle),
    ).toBe("none");
  });

  test("P7 TXT-02 [contrast]: the edge passes 3:1 on --bg-surface and --bg-raised; --border-strong-subtle applies under data-surface", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await openState(page, {
        slug: "text-input",
        stateId: "on-raised",
        theme,
      });
      const edge = await box(page).evaluate(
        (el) => getComputedStyle(el).borderTopColor,
      );
      expect(edge).toBe(await tokenRgb(page, "--border-strong"));
      expect(
        contrast(edge, await tokenRgb(page, "--bg-surface")),
      ).toBeGreaterThanOrEqual(3);
      expect(
        contrast(edge, await tokenRgb(page, "--bg-raised")),
      ).toBeGreaterThanOrEqual(3);
      for (const id of ["on-subtle", "on-inset"]) {
        await openState(page, { slug: "text-input", stateId: id, theme });
        expect(
          await box(page).evaluate((el) => getComputedStyle(el).borderTopColor),
          id,
        ).toBe(await tokenRgb(page, "--border-strong-subtle"));
      }
    }
  });

  test("TXT-04 FCC-06 [keyboard]: a real browser fires formdata, which trims the entry but never rewrites the field before blur", async ({
    page,
  }) => {
    await openState(page, { slug: "text-input", stateId: "in-form" });
    await input(page).fill("  ci-publish  ");
    const entry = await page.evaluate(() =>
      new FormData(
        document.getElementById("x-text-form") as HTMLFormElement,
      ).get("tokenName"),
    );
    expect(entry).toBe("ci-publish");
    await expect(input(page)).toHaveValue("  ci-publish  ");
    await page.keyboard.press("Tab");
    await expect(input(page)).toHaveValue("ci-publish");
  });

  test("TXT-10 G-49 [keyboard]: the permission-locked tooltip opens on hover and on keyboard focus", async ({
    page,
  }) => {
    await openState(page, { slug: "text-input", stateId: "permission-locked" });
    await input(page).hover();
    await expect(page.getByRole("tooltip")).toHaveText(
      "Requires upstreams:write",
    );
    await page.mouse.move(700, 500);
    await page.mouse.move(760, 540, { steps: 3 });
    await expect(page.getByRole("tooltip")).toHaveCount(0);
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(input(page)).toBeFocused();
    await expect(page.getByRole("tooltip")).toHaveText(
      "Requires upstreams:write",
    );
  });

  test("FCC-10 [viewport]: adornments do not change the box height", async ({
    page,
  }) => {
    await openState(page, { slug: "text-input", stateId: "adornments" });
    expect((await box(page).boundingBox())?.height).toBe(32);
    await expect(
      page.locator('[data-slot="text-input-adornment"]'),
    ).toHaveCount(2);
  });
});
