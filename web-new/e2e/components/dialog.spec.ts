import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { openState, visualSuite, type Theme } from "../support/visual";

visualSuite("dialog");

// Browser cases (P1 to P11): the real Dialog mounted through the overlay stack, opened from the live states.
async function openLive(
  page: Page,
  {
    viewport = { width: 1000, height: 800 },
    theme = "light",
    stateId = "live",
    short = false,
  }: {
    viewport?: { width: number; height: number };
    theme?: Theme;
    stateId?: string;
    short?: boolean;
  } = {},
) {
  await page.setViewportSize(viewport);
  await openState(page, { slug: "dialog", stateId, theme, width: 840 });
  // The shell writes data-short on the overlay root (R-23); the harness has no shell.
  if (short) {
    await page.evaluate(() =>
      document
        .querySelector("[data-overlay-root]")!
        .setAttribute("data-short", ""),
    );
  }
  await reopen(page);
}

async function reopen(page: Page) {
  await page.getByRole("button", { name: "Add upstream" }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.waitForFunction(
    () =>
      getComputedStyle(document.querySelector('[data-slot="dialog-content"]')!)
        .opacity === "1",
  );
}

const panel = (page: Page) => page.locator('[data-slot="dialog-content"]');
const footer = (page: Page) => page.locator('[data-slot="dialog-footer"]');

async function metrics(page: Page) {
  return page.evaluate(() => {
    const p = document.querySelector('[data-slot="dialog-content"]')!;
    const r = p.getBoundingClientRect();
    const cs = getComputedStyle(p);
    const f = getComputedStyle(
      document.querySelector('[data-slot="dialog-footer"]')!,
    );
    const b = document.querySelector('[data-slot="dialog-body"]')!;
    const html = document.documentElement;
    return {
      x: r.x,
      y: r.y,
      w: r.width,
      h: r.height,
      bottom: r.bottom,
      radiusTop: parseFloat(cs.borderTopLeftRadius),
      radiusBottom: parseFloat(cs.borderBottomLeftRadius),
      footerDirection: f.flexDirection,
      bodyScrolls: b.scrollHeight > b.clientHeight,
      htmlOverflow: getComputedStyle(html).overflow,
    };
  });
}

test.describe("dialog browser behavior", () => {
  test("P1 DLG-04 [viewport]: at 479 the panel is a full-width sheet with 16px top corners and a stacked footer; at 480 it is centered with an inline footer", async ({
    page,
  }) => {
    await openLive(page, { viewport: { width: 479, height: 800 } });
    const sheet = await metrics(page);
    expect(sheet.w).toBe(479);
    expect(sheet.x).toBe(0);
    expect(sheet.bottom).toBe(800);
    expect(sheet.radiusTop).toBe(16);
    expect(sheet.radiusBottom).toBe(0);
    expect(sheet.footerDirection).toBe("column");
    const buttons = await footer(page).getByRole("button").all();
    const boxes = await Promise.all(buttons.map((b) => b.boundingBox()));
    expect(boxes[0]!.width).toBeCloseTo(boxes[1]!.width, 0);
    expect(boxes[0]!.y).toBeLessThan(boxes[1]!.y);
    expect(await buttons[0]!.textContent()).toBe("Cancel");

    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await page.setViewportSize({ width: 480, height: 800 });
    await reopen(page);
    const centered = await metrics(page);
    expect(centered.w).toBe(448);
    expect(centered.x).toBe(16);
    expect(centered.radiusTop).toBe(12);
    expect(centered.radiusBottom).toBe(12);
    expect(centered.footerDirection).toBe("row");
  });

  test("P2 DLG-05 DLG-06 [viewport]: sheet at 320x568, short fills the viewport, landscape stays centered, the body scrolls and the page does not", async ({
    page,
  }) => {
    await openLive(page, { viewport: { width: 320, height: 568 } });
    let m = await metrics(page);
    expect(m.w).toBe(320);
    expect(m.bottom).toBe(568);
    expect(m.radiusTop).toBe(16);

    // 320 x 300: under 500 tall, so the shell sets data-short: the dialog fills the viewport.
    await openLive(page, {
      viewport: { width: 320, height: 300 },
      short: true,
    });
    m = await metrics(page);
    expect([m.x, m.y, m.w, m.h]).toEqual([0, 0, 320, 300]);
    expect(m.radiusTop).toBe(0);
    expect(m.bodyScrolls).toBe(true);
    // Header and footer stay in view while the body scrolls.
    const head = await page
      .locator('[data-slot="dialog-header"]')
      .boundingBox();
    const foot = await footer(page).boundingBox();
    expect(head!.y).toBe(0);
    expect(foot!.y + foot!.height).toBeCloseTo(300, 0);

    // 844 x 390: wide enough to stay centered even though it is short; the body scrolls.
    await openLive(page, {
      viewport: { width: 844, height: 390 },
      short: true,
    });
    m = await metrics(page);
    expect(m.w).toBe(480);
    expect(m.x).toBe((844 - 480) / 2);
    expect(m.h).toBeLessThanOrEqual(390 - 2 * 32);
    expect(m.radiusTop).toBe(12);
    expect(m.bodyScrolls).toBe(true);
    expect(m.htmlOverflow).toBe("hidden");
    await page.mouse.wheel(0, 400);
    expect(await page.evaluate(() => window.scrollY)).toBe(0);

    // 390 x 844, 768 x 1024, 1366 x 600 and 200 percent zoom (640 x 360 css px).
    for (const [width, height, sheet] of [
      [390, 844, true],
      [768, 1024, false],
      [1366, 600, false],
      [640, 360, false],
    ] as const) {
      await openLive(page, { viewport: { width, height } });
      m = await metrics(page);
      if (sheet) {
        expect(m.w).toBe(width);
        expect(m.bottom).toBe(height);
      } else {
        expect(m.w).toBe(480);
        expect(m.x).toBe((width - 480) / 2);
        expect(m.h).toBeLessThanOrEqual(height - 64);
      }
      expect(m.htmlOverflow).toBe("hidden");
    }
  });

  test("P3 DLG-01 DLG-03 [visual]: the panel box is identical open and busy; Cancel and close stay enabled", async ({
    page,
  }) => {
    await openLive(page);
    const open = await panel(page).boundingBox();
    await footer(page).getByRole("button", { name: "Add upstream" }).click();
    await expect(panel(page)).toHaveAttribute("aria-busy", "true");
    const busy = await panel(page).boundingBox();
    expect(busy).toEqual(open);
    await expect(
      footer(page).getByRole("button", { name: "Cancel" }),
    ).toBeEnabled();
    await expect(page.getByRole("button", { name: "Close" })).toBeEnabled();
  });

  test("P3 DLG-09 [visual]: typing makes the dialog dirty; a scrim press is ignored, Esc closes", async ({
    page,
  }) => {
    await openLive(page);
    await page.getByLabel("Name").fill("changed");
    await page.mouse.click(5, 5);
    await page.waitForTimeout(100);
    await expect(page.getByRole("dialog")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
  });

  test("P3 DLG-09 [visual]: a clean dialog closes on a scrim press; a secret dialog does not", async ({
    page,
  }) => {
    await openLive(page);
    await page.mouse.click(5, 5);
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await openLive(page, { stateId: "live-secret" });
    await page.mouse.click(5, 5);
    await page.waitForTimeout(100);
    await expect(page.getByRole("dialog")).toBeVisible();
  });

  test("P4 G-07 G-08 [visual]: forced colors keep the 1px border; contrast more resolves the edge to border-strong", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openLive(page);
    const edge = await panel(page).evaluate((el) => {
      const cs = getComputedStyle(el);
      return [cs.borderTopWidth, cs.borderTopStyle];
    });
    expect(edge).toEqual(["1px", "solid"]);
    await page.keyboard.press("Escape");
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    await reopen(page);
    const colors = await page.evaluate(() => {
      const p = document.querySelector('[data-slot="dialog-content"]')!;
      const probe = document.createElement("div");
      probe.style.borderTop = "1px solid var(--border-strong)";
      document.body.append(probe);
      const strong = getComputedStyle(probe).borderTopColor;
      probe.remove();
      return [getComputedStyle(p).borderTopColor, strong];
    });
    expect(colors[0]).toBe(colors[1]);
  });

  test("P5 G-32 [visual]: reduced motion drops the transition; without the preference the panel transitions", async ({
    page,
  }) => {
    await openLive(page);
    const reduced = await panel(page).evaluate(
      (el) => getComputedStyle(el).transitionDuration,
    );
    expect(reduced).toBe("0s");
    await page.keyboard.press("Escape");
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await page.getByRole("button", { name: "Add upstream" }).click();
    const moving = await panel(page).evaluate((el) => {
      const cs = getComputedStyle(el);
      return [cs.transitionDuration, cs.transitionProperty];
    });
    expect(parseFloat(moving[0]!)).toBeGreaterThan(0);
    expect(moving[1]).toContain("translate");
  });

  test("P6 G-27 [keyboard]: real Tab order reaches the fields, footer and close with a 2px ring; contrast more gives 3px", async ({
    page,
  }) => {
    await openLive(page);
    const order: string[] = [];
    // Initial focus is the first field; Tab through the rest and wrap.
    for (let i = 0; i < 8; i++) {
      order.push(
        await page.evaluate(() => {
          const a = document.activeElement!;
          return (
            a.getAttribute("aria-label") ??
            a.closest("label")?.textContent ??
            a.textContent ??
            a.tagName
          );
        }),
      );
      await page.keyboard.press("Tab");
    }
    expect(order[0]).toContain("Name");
    expect(order).toContain("Cancel");
    expect(order).toContain("Close");
    const ringOf = () =>
      page.evaluate(() => {
        const cs = getComputedStyle(document.activeElement!);
        return [cs.outlineWidth, cs.outlineStyle];
      });
    await footer(page).getByRole("button", { name: "Cancel" }).focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    expect(await ringOf()).toEqual(["2px", "solid"]);
    await page.keyboard.press("Escape");
    await page.emulateMedia({ contrast: "more" });
    await reopen(page);
    await footer(page).getByRole("button", { name: "Cancel" }).focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    expect(await ringOf()).toEqual(["3px", "solid"]);
  });

  test("P7 G-21 [viewport]: with a touch pointer the close and footer targets are at least 44px with 8px between", async ({
    browser,
  }, testInfo) => {
    const context = await browser.newContext({
      ...testInfo.project.use,
      ...COARSE_CONTEXT_OPTIONS,
      viewport: { width: 390, height: 844 },
    });
    const page = await context.newPage();
    try {
      await openLive(page, { viewport: { width: 390, height: 844 } });
      const close = await page
        .getByRole("button", { name: "Close" })
        .boundingBox();
      expect(close!.width).toBeGreaterThanOrEqual(44);
      expect(close!.height).toBeGreaterThanOrEqual(44);
      const boxes = await Promise.all(
        (await footer(page).getByRole("button").all()).map((b) =>
          b.boundingBox(),
        ),
      );
      for (const b of boxes) expect(b!.height).toBeGreaterThanOrEqual(44);
      expect(boxes[1]!.y - (boxes[0]!.y + boxes[0]!.height)).toBe(8);
    } finally {
      await context.close();
    }
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P8 DLG-08 [axe]: the open live dialog has no violations (${theme})`, async ({
      page,
    }) => {
      await openLive(page, { theme });
      const results = await new AxeBuilder({ page })
        .include('[data-slot="dialog-content"]')
        .analyze();
      expect(results.violations).toEqual([]);
    });

    test(`P9 DLG-08 [contrast]: title, description and field edge pairs pass on the raised surface (${theme})`, async ({
      page,
    }) => {
      await openLive(page, { theme });
      const pairs = await page.evaluate(() => {
        const rgb = (value: string) =>
          (value.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
        const lum = ([r, g, b]: number[]) => {
          const f = (c: number) => {
            const s = c / 255;
            return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
          };
          return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
        };
        const ratio = (a: string, b: string) => {
          const [hi, lo] = [lum(rgb(a)), lum(rgb(b))].sort((x, y) => y - x);
          return (hi! + 0.05) / (lo! + 0.05);
        };
        const p = document.querySelector('[data-slot="dialog-content"]')!;
        const bg = getComputedStyle(p).backgroundColor;
        const color = (sel: string) =>
          getComputedStyle(document.querySelector(sel)!).color;
        const probe = document.createElement("div");
        probe.style.color = "var(--border-strong)";
        document.body.append(probe);
        const edge = getComputedStyle(probe).color;
        probe.remove();
        return {
          title: ratio(color('[data-slot="dialog-title"]'), bg),
          description: ratio(color('[data-slot="dialog-description"]'), bg),
          edge: ratio(edge, bg),
        };
      });
      expect(pairs.title).toBeGreaterThanOrEqual(4.5);
      expect(pairs.description).toBeGreaterThanOrEqual(4.5);
      expect(pairs.edge).toBeGreaterThanOrEqual(3);
    });
  }

  test("P11 DLG-02 [keyboard]: a confirm over a drawer shows one aria-modal; Esc twice returns focus once to the drawer row, then the trigger", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1000, height: 800 });
    await openState(page, {
      slug: "dialog",
      stateId: "live-over-drawer",
      width: 840,
    });
    const trigger = page.getByRole("button", { name: "Open drawer" });
    await trigger.click();
    const row = page.getByRole("button", { name: "Delete version" });
    await row.click();
    await expect(page.getByRole("alertdialog")).toBeVisible();
    expect(await page.locator('[aria-modal="true"]').count()).toBe(1);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    await expect(row).toBeFocused();
    expect(await page.locator('[aria-modal="true"]').count()).toBe(1);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(trigger).toBeFocused();
  });

  test("DLG-01 [viewport]: the panel is never wider than the viewport minus 2 x 16 and never above 480", async ({
    page,
  }) => {
    for (const width of [480, 520, 640]) {
      await openLive(page, { viewport: { width, height: 800 } });
      const m = await metrics(page);
      expect(m.w).toBeLessThanOrEqual(Math.min(480, width - 32));
      expect(m.x).toBeGreaterThanOrEqual(16);
      await page.keyboard.press("Escape");
    }
  });
});
