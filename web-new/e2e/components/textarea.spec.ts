import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("textarea");

const lines = (n: number) =>
  Array.from({ length: n }, (_, i) => `line ${i + 1}`).join("\n");
const control = (page: Page) => page.locator('[data-slot="textarea-control"]');
const height = async (page: Page) =>
  (await control(page).boundingBox())?.height ?? 0;
const fill = async (page: Page, text: string) => {
  await control(page).fill(text);
};

// Outer height in the specimen: 3 rows + 2 x space-2 padding + 2px border + the specimen's 2px (see the handoff notes).
const MIN = 80;
const MAX_10 = 218;
const MAX_6 = 138;

test.describe("textarea rows (TXA-02)", () => {
  test("P1 grows from 3 rows to 10 rows, then scrolls inside", async ({
    page,
  }) => {
    await openState(page, { slug: "textarea", stateId: "playground-plain" });
    await fill(page, lines(1));
    expect(await height(page)).toBe(MIN);
    await fill(page, lines(3));
    expect(await height(page)).toBe(MIN);
    await fill(page, lines(4));
    expect(await height(page)).toBe(98);
    await fill(page, lines(10));
    expect(await height(page)).toBe(MAX_10);
    await fill(page, lines(12));
    expect(await height(page)).toBe(MAX_10);
    const scrolls = await control(page).evaluate(
      (el) => el.scrollHeight > el.clientHeight,
    );
    expect(scrolls).toBe(true);
  });

  test("P1 the resize handle is vertical only", async ({ page }) => {
    await openState(page, { slug: "textarea", stateId: "playground-plain" });
    await expect(control(page)).toHaveCSS("resize", "vertical");
  });

  for (const [h, expected] of [
    [639, MAX_6],
    [640, MAX_10],
  ] as const) {
    test(`P2 viewport height ${h}: cap is ${expected === MAX_6 ? 6 : 10} rows (E-08)`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: 1280, height: h });
      await openState(page, { slug: "textarea", stateId: "playground-plain" });
      await fill(page, lines(14));
      expect(await height(page)).toBe(expected);
    });
  }

  test("P5 height never animates while typing, and colors transition only", async ({
    page,
  }) => {
    await openState(page, { slug: "textarea", stateId: "playground-plain" });
    const prop = await control(page).evaluate(
      (el) => getComputedStyle(el).transitionProperty,
    );
    expect(prop).not.toMatch(/height|all/);
    await fill(page, lines(6));
    expect(await height(page)).toBe(6 * 20 + 16 + 2);
  });

  test("CLS: the counter appears without moving the control or the row below", async ({
    page,
  }) => {
    await openState(page, { slug: "textarea", stateId: "playground" });
    const gap = () =>
      page.evaluate(() => {
        const root = document.querySelector('[data-slot="textarea"]')!;
        const el = root.querySelector("textarea")!;
        return (
          root.getBoundingClientRect().height -
          el.getBoundingClientRect().height
        );
      });
    const before = await gap();
    await fill(page, "a".repeat(400));
    await expect(page.locator('[data-slot="textarea-counter"]')).toHaveText(
      "400 / 500",
    );
    expect(await gap()).toBe(before);
  });
});

test.describe("textarea loading and example (FCC-08, TXA-08)", () => {
  test("P3 TXA-08 the default state shows the consumer's example placeholder and no prefill", async ({
    page,
  }) => {
    await openState(page, { slug: "textarea", stateId: "default" });
    await expect(control(page)).toHaveValue("");
    await expect(control(page)).toHaveAttribute(
      "placeholder",
      "Approved for internal build tooling",
    );
  });

  test("loading: the spinner appears after 300 ms without moving anything, and stops spinning under reduced motion", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, { slug: "textarea", stateId: "playground-loading" });
    const rect = () =>
      page.evaluate(() => {
        const r = document
          .querySelector('[data-slot="textarea"]')!
          .getBoundingClientRect();
        return [r.width, r.height];
      });
    const before = await rect();
    const spinner = page.locator('[data-slot="textarea-spinner"]');
    await expect(spinner).toBeVisible();
    expect(await rect()).toEqual(before);
    await expect(spinner.locator("svg")).toHaveCSS("animation-name", "none");
    await expect(control(page)).toHaveAttribute("aria-busy", "true");
  });
});

test.describe("textarea container widths (TXA §11)", () => {
  for (const cw of [479, 480, 719, 720]) {
    test(`P4 container ${cw}: full width up to 640, never narrower than the container`, async ({
      page,
    }) => {
      await openState(page, {
        slug: "textarea",
        stateId: "playground-plain",
        width: cw + 32,
      });
      // The state cell is shrink-wrapped without a measured cell width: make it the stage content box.
      await page.locator(".state").evaluate((el, w) => {
        (el as HTMLElement).style.width = `${w}px`;
      }, cw);
      const box = await control(page).boundingBox();
      expect(box?.width).toBe(Math.min(cw, 640));
    });
  }
});

test.describe("textarea limit and live region (TXA-03)", () => {
  test("announces once at the limit through the polite live region, never per keystroke", async ({
    page,
  }) => {
    await openState(page, { slug: "textarea", stateId: "playground" });
    const polite = page.locator('[aria-live="polite"]').first();
    await control(page).click();
    await page.keyboard.insertText("a".repeat(499));
    await expect(polite).not.toContainText("Character limit reached");
    await page.keyboard.insertText("a");
    await expect(polite).toContainText("Character limit reached");
    await expect(
      page.locator('[data-slot="textarea-counter"]'),
    ).toHaveAttribute("data-state", "warn");
  });
});

test.describe("textarea focus and motion", () => {
  test("P6 keyboard focus shows the 2px brand outline, in forced colors too", async ({
    page,
  }) => {
    await openState(page, { slug: "textarea", stateId: "playground-plain" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(control(page)).toBeFocused();
    await expect(control(page)).toHaveCSS("outline-style", "solid");
    await expect(control(page)).toHaveCSS("outline-width", "2px");
    await page.emulateMedia({ forcedColors: "active" });
    await expect(control(page)).toHaveCSS("outline-style", "solid");
    const width = await control(page).evaluate((el) =>
      parseFloat(getComputedStyle(el).outlineWidth),
    );
    expect(width).toBeGreaterThanOrEqual(2);
  });

  test("P5 reduced motion: the border transition duration is 0", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, { slug: "textarea", stateId: "playground-plain" });
    await expect(control(page)).toHaveCSS("transition-duration", "0s");
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await expect(control(page)).toHaveCSS("transition-duration", "0.1s");
  });

  test("P5 prefers-contrast more: the ring is 3px", async ({ page }) => {
    await page.emulateMedia({ contrast: "more" });
    await openState(page, { slug: "textarea", stateId: "playground-plain" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(control(page)).toHaveCSS("outline-width", "3px");
  });
});

test.describe("textarea coarse pointer", () => {
  test("16px text with the same 3 and 10 rows", async ({ browser }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await openState(page, { slug: "textarea", stateId: "playground-plain" });
    await expect(control(page)).toHaveCSS("font-size", "16px");
    const min = await height(page);
    expect(min).toBe(3 * 24 + 16 + 4);
    await fill(page, lines(14));
    expect(await height(page)).toBe(10 * 24 + 16 + 2);
    await ctx.close();
  });
});

test.describe("textarea unavailable", () => {
  test("focus shows the reason tooltip above the control and keeps the value", async ({
    page,
  }) => {
    await openState(page, {
      slug: "textarea",
      stateId: "playground-unavailable",
    });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(control(page)).toBeFocused();
    await expect(page.getByRole("tooltip")).toHaveText(
      "Requires compliance:write",
    );
    await page.keyboard.type("zz");
    await expect(control(page)).toHaveValue(
      "Approved for internal build tooling.",
    );
  });
});

// P6: contrast pairs computed from the rendered colors (edge 3:1, text and counters 4.5:1).
const luminance = ([r, g, b]: number[]) => {
  const c = [r, g, b].map((v) => {
    const s = v! / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * c[0]! + 0.7152 * c[1]! + 0.0722 * c[2]!;
};
const ratio = (a: number[], b: number[]) => {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi! + 0.05) / (lo! + 0.05);
};

for (const theme of ["light", "dark"] as const) {
  test(`P6 contrast pairs pass in ${theme}`, async ({ page }) => {
    const colors = async (stateId: string, selector: string) => {
      await openState(page, { slug: "textarea", stateId, theme });
      return page.evaluate((sel) => {
        const parse = (v: string) =>
          (v.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
        const el = document.querySelector(sel) as HTMLElement;
        const cs = getComputedStyle(el);
        return {
          fg: parse(cs.color),
          bg: parse(cs.backgroundColor),
          edge: parse(cs.borderTopColor),
        };
      }, selector);
    };
    const surface = await colors("default", "textarea");
    expect(ratio(surface.edge, surface.bg)).toBeGreaterThanOrEqual(3);
    const filled = await colors("focus-filled", "textarea");
    expect(ratio(filled.fg, filled.bg)).toBeGreaterThanOrEqual(4.5);
    for (const [id, want] of [
      ["near-limit", 4.5],
      ["at-limit", 4.5],
      ["over-limit-error", 4.5],
    ] as const) {
      const c = await colors(id, '[data-slot="textarea-counter"]');
      expect(ratio(c.fg, surface.bg)).toBeGreaterThanOrEqual(want);
    }
  });
}
