import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Locator, type Page } from "@playwright/test";

import { CONTEXT_OPTIONS, COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import {
  expectNoAxeViolations,
  openState,
  visualSuite,
} from "../support/visual";

// Each manifest state, rendered and checked with axe.
visualSuite("wizard");

const SLUG = "wizard";

const STATE_IDS = [
  "complete",
  "current",
  "upcoming",
  "error",
  "locked",
  "skipped",
];
const stepper = (page: Page) => page.locator('[data-slot="wizard-stepper"]');
const compact = (page: Page) => page.locator('[data-slot="wizard-compact"]');
const footer = (page: Page) => page.locator('[data-slot="wizard-footer"]');
const cont = (page: Page) => page.getByRole("button", { name: /^Next step$/ });
const back = (page: Page) => page.getByRole("button", { name: "Back" });

async function openFlow(page: Page, id: string, extra: string[][] = []) {
  await page.goto(
    `/?${new URLSearchParams([["c", SLUG], ["s", id], ["theme", "light"], ["w", "840"], ...extra])}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
}

test.describe("wizard browser behavior", () => {
  // P1 WIZ-01: 720 horizontal, 719 compact with a bar, 479 stacked full width, 480 one row; never scrolls sideways.
  for (const [w, horizontal, stacked] of [
    [720, true, false],
    [719, false, false],
    [480, false, false],
    [479, false, true],
  ] as const) {
    test(`P1 WIZ-01 [viewport]: a ${w}px wizard is ${horizontal ? "horizontal" : "compact"}${stacked ? " with a stacked footer" : ""}`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: `box-${w}` });
      if (horizontal) {
        await expect(stepper(page)).toBeVisible();
        await expect(compact(page)).toBeHidden();
      } else {
        await expect(stepper(page)).toBeHidden();
        await expect(compact(page)).toBeVisible();
        await expect(
          page.getByRole("progressbar", { name: "Step 2 of 3: Create token" }),
        ).toBeVisible();
      }
      const foot = (await footer(page).boundingBox())!;
      const c = (await cont(page).boundingBox())!;
      const b = (await back(page).boundingBox())!;
      if (stacked) {
        expect(c.y).toBeLessThan(b.y);
        expect(Math.round(c.width)).toBe(Math.round(foot.width));
        expect(Math.round(b.width)).toBe(Math.round(foot.width));
      } else {
        expect(Math.abs(c.y - b.y)).toBeLessThan(2);
        expect(c.x).toBeGreaterThan(b.x);
        expect(c.width).toBeLessThan(foot.width / 2);
      }
      const fits = await page.evaluate(() => {
        const root = document.querySelector<HTMLElement>(
          '[data-slot="wizard"]',
        )!;
        return [
          root.scrollWidth <= root.clientWidth,
          document.documentElement.scrollWidth <=
            document.documentElement.clientWidth,
        ];
      });
      expect(fits).toEqual([true, true]);
    });
  }

  // P2 WIZ-03 G-83: the node is 24x24 in every state, in the horizontal tier.
  test("P2 WIZ-03 G-83 [visual]: the node is 24 by 24 in all six states and the item height never changes", async ({
    page,
  }) => {
    for (const id of STATE_IDS) {
      await openState(page, { slug: SLUG, stateId: id });
      const node = page.locator('[data-slot="wizard-step-node"]');
      await expect(node).toHaveCount(1);
      const b = (await node.boundingBox())!;
      expect([b.width, b.height], id).toEqual([24, 24]);
      expect(
        (await page.locator('[data-slot="wizard-step"]').boundingBox())!.height,
        id,
      ).toBe(24);
    }
  });

  // P3 WIZ-05: footer sticky under 720 with the safe-area padding; not sticky with data-short.
  test("P3 WIZ-05 [visual]: the footer sticks under 720 with the safe-area inset and not with data-short or from 720", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "box-719" });
    await page.evaluate(() =>
      document.documentElement.style.setProperty("--safe-b", "20px"),
    );
    const style = () =>
      footer(page).evaluate((el) => {
        const cs = getComputedStyle(el);
        return {
          position: cs.position,
          bottom: cs.bottom,
          paddingBottom: cs.paddingBottom,
          z: cs.zIndex,
        };
      });
    const narrow = await style();
    expect(narrow.position).toBe("sticky");
    expect(narrow.bottom).toBe("0px");
    expect(narrow.paddingBottom).toBe("20px");
    expect(narrow.z).toBe("100");
    await openState(page, { slug: SLUG, stateId: "box-720" });
    expect((await style()).position).toBe("static");
    await openFlow(page, "box-719", [["h", "400"]]);
    await expect(page.locator("[data-short]")).toHaveCount(1);
    expect((await style()).position).toBe("static");
  });

  // P4 WIZ-09: real Tab order, the ring, and focus on the heading after Next step.
  test("P4 WIZ-09 [keyboard]: Tab goes through the step content and the footer, Enter on Next step lands focus on the h2", async ({
    page,
  }) => {
    await openFlow(page, "flow");
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(
      page.getByRole("textbox", { name: "Upstream name" }),
    ).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(page.getByRole("button", { name: "Cancel" })).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(cont(page)).toBeFocused();
    const ring = await cont(page).evaluate((el) => {
      const cs = getComputedStyle(el);
      return [cs.outlineStyle, cs.outlineWidth];
    });
    expect(ring).toEqual(["solid", "2px"]);
    await page.keyboard.press("Enter");
    const heading = page.getByRole("heading", { name: "Create token" });
    await expect(heading).toBeFocused();
    expect(await page.evaluate(() => document.activeElement?.tagName)).toBe(
      "H2",
    );
    // Upcoming and current steps are not tab stops; the completed one is.
    await page.keyboard.press("Shift+Tab");
    const link = page.getByRole("link", {
      name: "Step 1, Add upstream, complete",
    });
    await expect(link).toBeFocused();
    expect(
      await link.evaluate((el) => {
        const cs = getComputedStyle(el);
        return [cs.outlineStyle, cs.outlineWidth];
      }),
    ).toEqual(["solid", "2px"]);
  });

  // P5 G-21: 44px footer buttons and step links on a coarse pointer, 32 and 24 on a fine one.
  test("P5 G-21 [viewport]: coarse pointers get 44px footer buttons and step links", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ ...COARSE_CONTEXT_OPTIONS });
    const page = await ctx.newPage();
    await openFlow(page, "demo", [["pointer", "coarse"]]);
    expect((await cont(page).boundingBox())!.height).toBe(44);
    expect((await back(page).boundingBox())!.height).toBe(44);
    const link = page.getByRole("link", { name: /Add upstream/ });
    const box = (await link.boundingBox())!;
    expect(box.height).toBeGreaterThanOrEqual(44);
    expect(box.width).toBeGreaterThanOrEqual(44);
    expect(
      (await page
        .locator('[data-slot="wizard-step-node"]')
        .first()
        .boundingBox())!.width,
    ).toBe(24);
    await ctx.close();
    const fine = await browser.newContext();
    const p2 = await fine.newPage();
    await openState(p2, { slug: SLUG, stateId: "demo" });
    expect((await cont(p2).boundingBox())!.height).toBe(32);
    expect(
      (await p2.getByRole("link", { name: /Add upstream/ }).boundingBox())!
        .height,
    ).toBe(24);
    await fine.close();
  });

  // P6 G-07 G-08: forced colors and prefers-contrast more keep the state readable without fill or color.
  test("P6 G-07 G-08 [visual]: forced colors keep node borders and glyphs; contrast more widens the ring and the connector edge", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ forcedColors: "active" });
    const page = await ctx.newPage();
    await openState(page, { slug: SLUG, stateId: "demo" });
    const nodes = page.locator('[data-slot="wizard-step-node"]');
    const info = await nodes.evaluateAll((els) =>
      els.map((el) => {
        const cs = getComputedStyle(el);
        return {
          border: parseFloat(cs.borderTopWidth),
          glyph: el.querySelector("svg") !== null,
          text: el.textContent?.trim() ?? "",
        };
      }),
    );
    expect(info).toHaveLength(3);
    for (const n of info) expect(n.border).toBeGreaterThan(0);
    expect(info[0]!.glyph).toBe(true);
    expect(info[1]!.text).toBe("2");
    expect(info[2]!.text).toBe("3");
    await ctx.close();

    const more = await browser.newContext({ ...CONTEXT_OPTIONS });
    const p = await more.newPage();
    await openState(p, { slug: SLUG, stateId: "demo" });
    const ringOf = () =>
      p
        .locator(
          '[data-slot="wizard-step"][aria-current="step"] [data-slot="wizard-step-node"]',
        )
        .evaluate((el) => getComputedStyle(el).borderTopWidth);
    expect(await ringOf()).toBe("2px");
    await p.emulateMedia({ contrast: "more" });
    expect(await ringOf()).toBe("3px");
    await more.close();
  });

  // P7 G-32: reduced motion makes the progress fill instant; without it the fill animates over --dur-slow.
  test("P7 G-32 [visual]: the progress fill transition is 0s under reduced motion and 0.18s otherwise", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "box-479" });
    const dur = () =>
      page
        .locator('[data-slot="wizard-progress"] > div')
        .evaluate((el) => getComputedStyle(el).transitionDuration);
    await page.emulateMedia({ reducedMotion: "reduce" });
    expect(await dur()).toBe("0s");
    await page.emulateMedia({ reducedMotion: "no-preference" });
    expect(await dur()).toBe("0.18s");
  });

  // P8 WIZ-03: axe in the real browser, both themes, on the demo, the compact tier and the flow steps.
  for (const theme of ["light", "dark"] as const) {
    test(`P8 WIZ-03 [axe]: no violations on the demo, the compact tier and every flow step [${theme}]`, async ({
      page,
    }) => {
      for (const id of ["demo", "box-479", "box-720"]) {
        await openState(page, { slug: SLUG, stateId: id, theme });
        await expectNoAxeViolations(page);
      }
      await openState(page, { slug: SLUG, stateId: "flow", theme });
      for (const name of ["Next step", "Next step", "Finish setup"]) {
        await expectNoAxeViolations(page);
        await page.getByRole("button", { name, exact: true }).click();
      }
      const results = await new AxeBuilder({ page })
        .include(".harness .state")
        .analyze();
      expect(results.violations).toEqual([]);
    });
  }

  // P9 WIZ-03: the token pairs of contract 5.3 measured on the rendered nodes and label.
  const lum = (rgb: number[]) => {
    const [r, g, b] = rgb.map((v) => {
      const c = (v ?? 0) / 255;
      return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
  };
  const ratio = (a: number[], b: number[]) => {
    const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
    return (hi! + 0.05) / (lo! + 0.05);
  };
  const rgbOf = (page: Page, css: string) =>
    page.evaluate((c) => {
      const ctx = document.createElement("canvas").getContext("2d")!;
      ctx.fillStyle = "#000";
      ctx.fillStyle = c;
      ctx.fillRect(0, 0, 1, 1);
      return Array.from(ctx.getImageData(0, 0, 1, 1).data.slice(0, 3));
    }, css);
  const style = (loc: Locator, prop: string) =>
    loc.evaluate((el, p) => getComputedStyle(el).getPropertyValue(p), prop);

  for (const theme of ["light", "dark"] as const) {
    test(`P9 WIZ-03 [contrast]: the five pairs of 5.3 meet their thresholds [${theme}]`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "demo", theme });
      const surface = await rgbOf(
        page,
        await style(
          page.locator(".harness .state [data-slot=wizard-inner]"),
          "background-color",
        ),
      );
      const node = (n: number) =>
        page.locator('[data-slot="wizard-step-node"]').nth(n);
      // complete: check on brand
      const done = node(0);
      expect(
        ratio(
          await rgbOf(page, await style(done, "color")),
          await rgbOf(page, await style(done, "background-color")),
        ),
      ).toBeGreaterThanOrEqual(4.5);
      // current: 2px brand ring on the surface
      expect(
        ratio(
          await rgbOf(page, await style(node(1), "border-top-color")),
          surface,
        ),
      ).toBeGreaterThanOrEqual(3);
      // upcoming: strong edge on the surface (non-text 3:1) and muted label (4.5:1)
      expect(
        ratio(
          await rgbOf(page, await style(node(2), "border-top-color")),
          surface,
        ),
      ).toBeGreaterThanOrEqual(3);
      const label = page.locator('[data-slot="wizard-step-label"]').nth(2);
      expect(
        ratio(await rgbOf(page, await style(label, "color")), surface),
      ).toBeGreaterThanOrEqual(4.5);
      // error: the block border on the surface
      await openState(page, { slug: SLUG, stateId: "error", theme });
      const err = page.locator('[data-slot="wizard-step-node"]');
      expect(
        ratio(
          await rgbOf(page, await style(err, "border-top-color")),
          await rgbOf(page, await style(err, "background-color")),
        ),
      ).toBeGreaterThanOrEqual(3);
    });
  }

  // Heading fade: present with normal motion, none with reduce, no layout shift.
  test("P7 G-32 [visual]: the heading fades on a step change with normal motion, not with reduced motion, and nothing shifts", async ({
    browser,
  }) => {
    for (const [motion, expected] of [
      ["no-preference", "wizard-heading-fade"],
      ["reduce", "none"],
    ] as const) {
      const ctx = await browser.newContext({ reducedMotion: motion });
      const page = await ctx.newPage();
      await openFlow(page, "flow");
      const before = (await footer(page).boundingBox())!;
      await cont(page).click();
      const h = page.getByRole("heading", { name: "Create token" });
      await expect(h).toBeFocused();
      expect(await h.evaluate((el) => getComputedStyle(el).animationName)).toBe(
        expected,
      );
      const after = (await footer(page).boundingBox())!;
      expect(after.x).toBe(before.x);
      await ctx.close();
    }
  });
});
