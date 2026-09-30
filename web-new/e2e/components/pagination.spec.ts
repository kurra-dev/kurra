import { expect, test, type Page } from "@playwright/test";

import {
  expectNoAxeViolations,
  openState,
  visualSuite,
} from "../support/visual";

visualSuite("pagination");

const root = '[data-slot="pagination"]';
const nav = '[data-slot="pagination-nav"]';
const prevBtn = '[data-slot="pagination-previous"] button';
const nextBtn = '[data-slot="pagination-next"] button';

type Box = { x: number; y: number; width: number; height: number };
async function box(page: Page, selector: string): Promise<Box> {
  const b = await page.locator(selector).first().boundingBox();
  expect(b, `${selector} has a box`).not.toBeNull();
  return b!;
}

// The reflow cell is the panel; its content box is the container width, so the stage is that plus the 1px borders.
async function fill(page: Page, container: number) {
  await page.evaluate((px) => {
    const cell = document.querySelector<HTMLElement>(".state");
    if (cell) cell.style.width = `${px + 2}px`;
  }, container);
}
async function openWidth(page: Page, container: number) {
  await openState(page, { slug: "pagination", stateId: "reflow", width: 840 });
  await fill(page, container);
}

test.describe("pagination browser behavior", () => {
  test("P1 PGN layout [viewport]: 480 is one row, 479 is two rows with buttons half each, text stays at 359, nothing overflows", async ({
    page,
  }) => {
    for (const width of [480, 479, 360, 359]) {
      await openWidth(page, width);
      expect((await box(page, root)).width).toBe(width);
      const size = await box(page, '[data-slot="pagination-size"]');
      const range = await box(page, '[data-slot="pagination-range"]');
      const prev = await box(page, prevBtn);
      const next = await box(page, nextBtn);
      if (width >= 480) {
        expect(Math.abs(prev.y - size.y)).toBeLessThanOrEqual(1);
        expect(Math.abs(next.y - size.y)).toBeLessThanOrEqual(1);
        expect(size.x).toBeLessThan(range.x);
        expect(range.x).toBeLessThan(prev.x);
        expect((await box(page, nav)).height).toBe(48);
      } else {
        expect(prev.y).toBeGreaterThan(size.y + 20);
        expect(Math.abs(range.y - size.y)).toBeLessThanOrEqual(20);
        expect(Math.abs(prev.width - next.width)).toBeLessThanOrEqual(1);
        expect(prev.x + prev.width + 8).toBeCloseTo(next.x, 0);
        const inner = width - 24;
        expect(prev.width + 8 + next.width).toBeCloseTo(inner, 0);
        expect((await box(page, nav)).height).toBe(92);
      }
      await expect(page.locator(prevBtn)).toContainText("Previous");
      await expect(page.locator(nextBtn)).toContainText("Next");
      const fits = await page
        .locator(nav)
        .evaluate((el) => el.scrollWidth <= el.clientWidth);
      expect(fits).toBe(true);
    }
  });

  test("P2 PGN-06 [viewport]: footer and panel height and position are identical from ready to loading, with the spinner shown, and back", async ({
    page,
  }) => {
    await openState(page, { slug: "pagination", stateId: "live" });
    const measure = async () => ({
      nav: await box(page, nav),
      root: await box(page, root),
      prev: await box(page, prevBtn),
      next: await box(page, nextBtn),
      size: await box(page, '[data-slot="pagination-size"]'),
      range: await box(page, '[data-slot="pagination-range"]'),
    });
    await page.evaluate(() => {
      (window as unknown as { __shifts: number }).__shifts = 0;
      new PerformanceObserver((list) => {
        for (const e of list.getEntries()) {
          const shift = e as PerformanceEntry & {
            value: number;
            hadRecentInput: boolean;
          };
          if (!shift.hadRecentInput)
            (window as unknown as { __shifts: number }).__shifts += shift.value;
        }
      }).observe({ type: "layout-shift", buffered: true });
    });
    const ready = await measure();
    await page.locator(nextBtn).click();
    await expect(page.locator(nav)).toHaveAttribute("aria-busy", "true");
    expect(await measure()).toEqual(ready);
    await page.waitForTimeout(450);
    await expect(page.locator(nextBtn)).toHaveAttribute("data-loading", "");
    expect(await measure()).toEqual(ready);
    await page.locator('[data-probe="settle"]').click();
    await page.waitForTimeout(650);
    await expect(page.locator(nav)).not.toHaveAttribute("aria-busy", "true");
    expect(await measure()).toEqual(ready);
    expect(
      await page.evaluate(
        () => (window as unknown as { __shifts: number }).__shifts,
      ),
    ).toBe(0);
  });

  test("P2 PGN-06 [viewport]: the error slot adds a row above the footer without moving the footer controls sideways", async ({
    page,
  }) => {
    await openState(page, { slug: "pagination", stateId: "live" });
    const before = await box(page, nextBtn);
    await page.locator('[data-probe="fail"]').click();
    const after = await box(page, nextBtn);
    expect(after.x).toBe(before.x);
    expect(after.height).toBe(before.height);
    expect(after.y).toBeGreaterThan(before.y);
  });

  test("P3 G-83 [visual]: the footer box is the same in every state; compact is 44 and comfortable 48 tall", async ({
    page,
  }) => {
    const heights: number[] = [];
    for (const stateId of [
      "middle-page",
      "first-page",
      "last-page",
      "loading",
      "without-total",
    ]) {
      await openState(page, { slug: "pagination", stateId });
      await fill(page, 806);
      heights.push((await box(page, nav)).height);
    }
    expect(new Set(heights).size).toBe(1);
    expect(heights[0]).toBe(48);
    await openState(page, {
      slug: "pagination",
      stateId: "middle-page",
      density: "compact",
    });
    await fill(page, 806);
    expect((await box(page, nav)).height).toBe(44);
    expect((await box(page, prevBtn)).height).toBe(28);
  });

  test("P4 G-21 G-85 [viewport]: on a touch device buttons are 44px, 8px apart, and the footer is 60px", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await openState(page, { slug: "pagination", stateId: "middle-page" });
    await fill(page, 806);
    const prev = await box(page, prevBtn);
    const next = await box(page, nextBtn);
    expect(prev.height).toBe(44);
    expect(next.height).toBe(44);
    expect(next.x - (prev.x + prev.width)).toBe(8);
    expect((await box(page, nav)).height).toBe(60);
    const native = await box(page, "select");
    expect(native.height).toBe(44);
    await expect(page.locator("select")).toHaveAccessibleName("Rows per page");
    await ctx.close();
  });

  test("P5 G-27 [keyboard]: real Tab shows a visible ring on the select and both buttons", async ({
    page,
  }) => {
    await openState(page, { slug: "pagination", stateId: "middle-page" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    for (const selector of [
      '[data-slot="pagination-size"]',
      prevBtn,
      nextBtn,
    ]) {
      await page.keyboard.press("Tab");
      await expect(page.locator(selector)).toBeFocused();
      const ring = await page.locator(selector).evaluate((el) => {
        const c = getComputedStyle(el);
        return { style: c.outlineStyle, width: parseFloat(c.outlineWidth) };
      });
      expect(ring.style).toBe("solid");
      expect(ring.width).toBeGreaterThanOrEqual(2);
    }
  });

  test("P6 G-07 G-08 [visual]: forced colors and prefers-contrast more keep the dashed end state", async ({
    page,
  }) => {
    for (const media of [
      { forcedColors: "active" as const },
      { contrast: "more" as const },
    ]) {
      await page.emulateMedia(media);
      await openState(page, { slug: "pagination", stateId: "first-page" });
      const style = await page
        .locator(prevBtn)
        .evaluate((el) => getComputedStyle(el).borderTopStyle);
      expect(style).toBe("dashed");
      const live = await page
        .locator(nextBtn)
        .evaluate((el) => getComputedStyle(el).borderTopStyle);
      expect(live).toBe("solid");
      await expect(page.locator(prevBtn)).toHaveAttribute(
        "aria-disabled",
        "true",
      );
    }
  });

  test("P7 G-32 [visual]: reduced motion leaves no transition duration on the buttons", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, { slug: "pagination", stateId: "middle-page" });
    for (const selector of [prevBtn, nextBtn]) {
      const d = await page
        .locator(selector)
        .evaluate((el) => getComputedStyle(el).transitionDuration);
      expect(d.split(",").every((v) => parseFloat(v) === 0)).toBe(true);
    }
  });

  test("P8 PGN-04 [axe]: zero violations in both themes at the ends and while loading", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      for (const stateId of ["first-page", "last-page", "loading", "error"]) {
        await openState(page, { slug: "pagination", stateId, theme });
        await expectNoAxeViolations(page);
      }
    }
  });

  test("P9 PGN-04 [contrast]: label, edge and range colors meet the contract pairs in both themes", async ({
    page,
  }) => {
    const min = {
      light: { label: 17.92, edge: 3.18, range: 6.97 },
      dark: { label: 15.17, edge: 3.74, range: 7.1 },
    } as const;
    for (const theme of ["light", "dark"] as const) {
      await openState(page, {
        slug: "pagination",
        stateId: "middle-page",
        theme,
      });
      const r = await page.evaluate(
        ([prevSel, rangeSel]) => {
          const lum = (rgb: string) => {
            const m = rgb.match(/[\d.]+/g)!.map(Number);
            const [r, g, b] = m.slice(0, 3).map((v) => {
              const s = v / 255;
              return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
            });
            return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
          };
          const ratio = (a: string, b: string) => {
            const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
            return (x! + 0.05) / (y! + 0.05);
          };
          const btn = getComputedStyle(document.querySelector(prevSel!)!);
          const range = document.querySelector(rangeSel!)!;
          const surface = getComputedStyle(
            range.closest(".rounded-panel")!,
          ).backgroundColor;
          return {
            label: ratio(btn.color, btn.backgroundColor),
            edge: ratio(btn.borderTopColor, btn.backgroundColor),
            range: ratio(getComputedStyle(range).color, surface),
          };
        },
        [prevBtn, '[data-slot="pagination-range"]'],
      );
      expect(r.label).toBeGreaterThanOrEqual(min[theme].label - 0.01);
      expect(r.edge).toBeGreaterThanOrEqual(min[theme].edge - 0.01);
      expect(r.range).toBeGreaterThanOrEqual(min[theme].range - 0.01);
    }
  });

  test("P10 PGN-09 [visual]: one footer inside the panel on the surface; sticky only when asked, pinned to the scroller bottom", async ({
    page,
  }) => {
    await openState(page, { slug: "pagination", stateId: "middle-page" });
    await expect(page.locator(root)).toHaveCount(1);
    const info = await page.locator(root).evaluate((el) => {
      const panel = el.closest(".rounded-panel")!;
      const surface = document.createElement("div");
      surface.style.background = "var(--bg-surface)";
      document.body.appendChild(surface);
      const token = getComputedStyle(surface).backgroundColor;
      surface.remove();
      return {
        position: getComputedStyle(el).position,
        panel: getComputedStyle(panel).backgroundColor,
        token,
        inside: panel.contains(el),
      };
    });
    expect(info.position).toBe("static");
    expect(info.inside).toBe(true);
    expect(info.panel).toBe(info.token);

    await openState(page, { slug: "pagination", stateId: "sticky" });
    const scroller = page.locator('[data-probe="scroller"]');
    expect(
      await page.locator(root).evaluate((el) => getComputedStyle(el).position),
    ).toBe("sticky");
    const s = await box(page, '[data-probe="scroller"]');
    const r = await box(page, root);
    expect(Math.abs(r.y + r.height - (s.y + s.height - 1))).toBeLessThanOrEqual(
      1,
    );
    await scroller.evaluate((el) => (el.scrollTop = el.scrollHeight));
    const r2 = await box(page, root);
    expect(
      Math.abs(r2.y + r2.height - (s.y + s.height - 1)),
    ).toBeLessThanOrEqual(1);
  });
});
