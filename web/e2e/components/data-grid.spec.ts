import { execFileSync } from "node:child_process";

import { expect, test, type Page } from "@playwright/test";

import {
  expectNoAxeViolations,
  visualSuite,
  type Theme,
} from "../support/visual";

visualSuite("data-grid");

const THEMES: Theme[] = ["light", "dark"];

// ---------- browser behavior (contract section 13) ----------
// The cell takes the stage content width, so the grid sees a real container.
async function open(
  page: Page,
  stateId: string,
  width = 1280,
  theme: Theme = "light",
) {
  const params = new URLSearchParams({
    c: "data-grid",
    s: stateId,
    theme,
    w: String(width),
    density: "comfortable",
    pointer: "fine",
    cw: String(width - 32),
  });
  await page.goto(`/?${params.toString()}`);
  await page.waitForFunction(() => window.__KURRA_READY__ === true, undefined, {
    timeout: 15_000,
  });
  await page.evaluate(() => document.fonts.ready);
}

const settle = (page: Page) =>
  page.evaluate(
    () =>
      new Promise<void>((r) =>
        requestAnimationFrame(() => requestAnimationFrame(() => r())),
      ),
  );

const sized = (page: Page, w: number) =>
  page.locator(`[data-width="${w}"] [data-slot="data-grid"]`);

test.describe("data-grid browser behavior", () => {
  test("P1 GRD-06 [viewport][visual]: at 960 and 1280 the first column is frozen and opaque while scrolled, with a scroll affordance", async ({
    page,
  }) => {
    for (const width of [1280, 960]) {
      await page.setViewportSize({ width: width + 64, height: 900 });
      await open(page, "live-frozen", width);
      const grid = page.locator('[data-slot="data-grid-body"]');
      const head = page.locator('[data-slot="data-grid-head"][data-frozen]');
      const cell = page
        .locator('[data-slot="data-grid-row"]')
        .first()
        .locator('[data-slot="data-grid-row-header"]');
      expect(await cell.evaluate((el) => getComputedStyle(el).position)).toBe(
        "sticky",
      );
      expect(await head.evaluate((el) => getComputedStyle(el).position)).toBe(
        "sticky",
      );
      const before = await cell.boundingBox();
      await grid.evaluate((el) => (el.scrollLeft = 400));
      await settle(page);
      const after = await cell.boundingBox();
      const box = await grid.boundingBox();
      expect(after?.x).toBeCloseTo(before?.x ?? 0, 0);
      expect(box && after && after.x - box.x < 60).toBe(true);
      const opaque = await cell.evaluate((el) => {
        const bg = getComputedStyle(el).backgroundColor;
        return !/rgba\(.*,\s*0\)$/.test(bg) && bg !== "transparent";
      });
      expect(opaque).toBe(true);
      const fade = await cell.evaluate(
        (el) => getComputedStyle(el, "::after").content,
      );
      expect(fade).not.toBe("none");
      // the selection checkbox column is frozen too
      const selPos = await page
        .locator('[data-slot="data-grid-select-cell"]')
        .first()
        .evaluate((el) => getComputedStyle(el).position);
      expect(selPos).toBe("sticky");
    }
  });

  test("P2 GRD-05 [viewport]: 1280 x 800 with 12 columns shows at most 8 and the chooser", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1344, height: 800 });
    await open(page, "live-wide-columns", 1280);
    expect(
      await page.locator('[role="columnheader"]').count(),
    ).toBeLessThanOrEqual(8);
    await expect(page.getByRole("button", { name: "Columns" })).toBeVisible();
    await page.getByRole("button", { name: "Columns" }).click();
    await expect(
      page.getByRole("group", { name: "Columns" }).getByRole("checkbox"),
    ).toHaveCount(12);
  });

  test("P3 GRD-07 [viewport]: 720 renders the grid, 719 the table with two-line rows, a matrix uses renderNarrow", async ({
    page,
  }) => {
    await open(page, "live-thresholds", 1280);
    await expect(sized(page, 720).getByRole("grid")).toHaveCount(1);
    await expect(sized(page, 720).getByRole("table")).toHaveCount(0);
    await expect(sized(page, 719).getByRole("grid")).toHaveCount(0);
    await expect(sized(page, 719).getByRole("table")).toHaveCount(1);
    const rowKind = await page
      .locator('[data-width="719"] [data-slot="table-row"]')
      .first()
      .getAttribute("data-row");
    expect(rowKind).toBe("two-line");
    const matrix = page.locator('[data-width="matrix"]');
    await expect(matrix.getByRole("grid")).toHaveCount(0);
    await expect(
      matrix.locator('[data-slot="narrow-panels"] section'),
    ).toHaveCount(6);
  });

  test("P5 entry 11 [viewport]: 959 removes priority 3 and resize is off under 4 columns; 960 restores them", async ({
    page,
  }) => {
    await open(page, "live-thresholds", 1280);
    const at959 = page.locator('[data-width="959"]');
    const at960 = page.locator('[data-width="960"]');
    await expect(
      at959.getByRole("columnheader", { name: "IP address" }),
    ).toHaveCount(0);
    await expect(
      at960.getByRole("columnheader", { name: "IP address" }),
    ).toHaveCount(1);
    await expect(at959.getByRole("separator")).not.toHaveCount(0);
    await expect(
      page.locator('[data-width="few"]').getByRole("separator"),
    ).toHaveCount(0);
  });

  test("P5 entry 11 [viewport]: on a coarse pointer there are no separators, rows are 52px and the select column is 44px", async ({
    browser,
  }, testInfo) => {
    const context = await browser.newContext({
      ...testInfo.project.use,
      hasTouch: true,
      viewport: { width: 904, height: 900 },
    });
    const page = await context.newPage();
    await open(page, "live-plain", 840);
    await expect(page.getByRole("separator")).toHaveCount(0);
    const row = await page
      .locator('[data-slot="data-grid-row"]')
      .first()
      .boundingBox();
    expect(row?.height).toBeGreaterThanOrEqual(52);
    const sel = await page
      .locator('[data-slot="data-grid-select-cell"]')
      .first()
      .boundingBox();
    expect(sel?.width).toBe(44);
    const hit = await page
      .locator('[data-slot="data-grid-select-cell"] [data-slot="checkbox"]')
      .first()
      .evaluate((el) => {
        const a = getComputedStyle(el, "::after");
        return parseFloat(a.width) || 0;
      });
    expect(hit).toBeGreaterThanOrEqual(44);
    await context.close();
  });

  test("P4 G-27 to G-30 [keyboard]: the active cell ring is 2px inside the cell after a real Tab", async ({
    page,
  }) => {
    await open(page, "live-plain", 840);
    await page.keyboard.press("Tab");
    await page.keyboard.press("ArrowRight");
    await page.keyboard.press("ArrowRight");
    const cell = page.locator('[data-r="1"][data-c="2"]');
    await expect(cell).toBeFocused();
    const ring = await cell.evaluate((el) => {
      const cs = getComputedStyle(el);
      return {
        width: cs.outlineWidth,
        style: cs.outlineStyle,
        offset: cs.outlineOffset,
        color: cs.outlineColor,
        focusVisible: el.matches(":focus-visible"),
      };
    });
    expect(ring.focusVisible).toBe(true);
    expect(ring.style).toBe("solid");
    expect(ring.width).toBe("2px");
    expect(ring.offset).toBe("-2px");
    await page.emulateMedia({ contrast: "more" });
    await settle(page);
    expect(await cell.evaluate((el) => getComputedStyle(el).outlineWidth)).toBe(
      "3px",
    );
  });

  test("P8 GRD-04 [keyboard]: a real pointer drag and keyboard steps agree on the width", async ({
    page,
  }) => {
    await open(page, "live-plain", 840);
    const width = () =>
      page
        .locator('[data-slot="data-grid-head"][data-column-id="time"]')
        .evaluate((el) => Math.round(el.getBoundingClientRect().width));
    const sep = page.getByRole("separator", { name: "Resize Timestamp (UTC)" });
    const start = await width();
    const box = await sep.boundingBox();
    if (!box) throw new Error("no separator");
    const x = box.x + box.width / 2;
    const y = box.y + box.height / 2;
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x + 24, y, { steps: 4 });
    await expect(sep).toHaveAttribute("data-dragging", "");
    await expect(
      sep.locator('[data-slot="data-grid-resize-readout"]'),
    ).toHaveText(`${start + 24} px`);
    await page.mouse.up();
    await settle(page);
    const dragged = await width();
    expect(dragged).toBe(start + 24);
    await sep.focus();
    for (let i = 0; i < 3; i++) await page.keyboard.press("ArrowRight");
    await settle(page);
    expect(await width()).toBe(dragged + 24);
    await page.keyboard.press("Shift+ArrowLeft");
    await settle(page);
    expect(await width()).toBe(dragged + 24 - 32);
    await expect(sep).toHaveAttribute("aria-valuenow", String(dragged - 8));
  });

  test("P6 GRD-01 [visual]: the box height does not change with state (selected, active, range)", async ({
    page,
  }) => {
    await open(page, "live-plain", 840);
    const heights = () =>
      page
        .locator('[data-slot="data-grid-row"]')
        .evaluateAll((rows) =>
          rows.map((r) => r.getBoundingClientRect().height),
        );
    const before = await heights();
    expect(new Set(before).size).toBe(1);
    await page.locator('[data-r="4"][data-c="1"]').click();
    await page.keyboard.press("Shift+ArrowDown");
    await page.keyboard.press(" ");
    expect(await heights()).toEqual(before);
    const grid = await page
      .locator('[data-slot="data-grid-body"]')
      .boundingBox();
    expect(grid).not.toBeNull();
  });

  test("P7 G-07 G-08 G-32 [visual]: forced colors keep the selection outline, contrast more the dividers, reduced motion zero duration", async ({
    page,
  }) => {
    await open(page, "live-plain", 840);
    await page.emulateMedia({ forcedColors: "active" });
    await settle(page);
    const forced = await page.evaluate(() => {
      const row = document.querySelector(
        '[data-slot="data-grid-row"][data-selected]',
      ) as HTMLElement;
      const range = document.querySelector(
        '[data-slot="data-grid-cell"][data-selected]',
      ) as HTMLElement;
      const box = row.querySelector('[data-slot="checkbox"]') as HTMLElement;
      return {
        rowEdge: getComputedStyle(row).borderInlineStartStyle,
        rangeOutline: getComputedStyle(range).outlineStyle,
        boxChecked: box.getAttribute("data-state"),
      };
    });
    expect(forced.rowEdge).toBe("solid");
    expect(forced.rangeOutline).toBe("solid");
    expect(forced.boxChecked).toBe("checked");
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    await settle(page);
    const divider = await page.evaluate(() => {
      const row = document.querySelector(
        '[data-slot="data-grid-row"]',
      ) as HTMLElement;
      // Resolve --border-strong through a probe: the token is a hex or a system color.
      const probe = document.createElement("div");
      probe.style.borderTop = "1px solid var(--border-strong)";
      document.body.append(probe);
      const strong = getComputedStyle(probe).borderTopColor;
      probe.remove();
      return { row: getComputedStyle(row).borderBottomColor, strong };
    });
    expect(divider.row).toBe(divider.strong);
    await page.emulateMedia({
      contrast: "no-preference",
      reducedMotion: "reduce",
    });
    await settle(page);
    const dur = await page
      .locator('[data-slot="data-grid-row"] [data-slot="checkbox"]')
      .first()
      .evaluate((el) => getComputedStyle(el).transitionDuration);
    expect(dur).toBe("0s");
  });

  for (const theme of THEMES) {
    test(`P9 axe [axe] ${theme}: matrix, selection, wide columns and frozen have no violations`, async ({
      page,
    }) => {
      for (const id of [
        "matrix-grid-wide",
        "live-plain",
        "live-wide-columns",
        "live-frozen",
      ]) {
        await open(page, id, 1280, theme);
        await expectNoAxeViolations(page, []);
      }
    });
  }

  for (const theme of THEMES) {
    test(`P9 contrast [contrast] ${theme}: the pairs of contract 5.3 hold`, async ({
      page,
    }) => {
      await open(page, "live-plain", 840, theme);
      const pairs = await page.evaluate(() => {
        const root = getComputedStyle(document.documentElement);
        const v = (n: string) => root.getPropertyValue(n).trim();
        return {
          fg: v("--fg-default"),
          muted: v("--fg-muted"),
          tint: v("--brand-tint"),
          row: v("--brand-row"),
          brand: v("--brand"),
          surface: v("--bg-surface"),
          subtle: v("--bg-subtle"),
          strong: v("--border-strong"),
        };
      });
      const lum = (hex: string) => {
        const n = parseInt(hex.slice(1), 16);
        const ch = [(n >> 16) & 255, (n >> 8) & 255, n & 255].map((c) => {
          const x = c / 255;
          return x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4;
        });
        return 0.2126 * ch[0]! + 0.7152 * ch[1]! + 0.0722 * ch[2]!;
      };
      const ratio = (a: string, b: string) => {
        const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
        return (hi! + 0.05) / (lo! + 0.05);
      };
      const want =
        theme === "light"
          ? {
              range: 15.59,
              row: 6.32,
              active: 5.82,
              resize: 5.1,
              head: 6.11,
              edge: 3.18,
            }
          : {
              range: 11.25,
              row: 6.01,
              active: 8.83,
              resize: 7.8,
              head: 6.27,
              edge: 3.74,
            };
      expect(ratio(pairs.fg, pairs.tint)).toBeGreaterThanOrEqual(
        want.range - 0.05,
      );
      expect(ratio(pairs.muted, pairs.row)).toBeGreaterThanOrEqual(
        want.row - 0.05,
      );
      expect(ratio(pairs.brand, pairs.surface)).toBeGreaterThanOrEqual(
        want.active - 0.05,
      );
      expect(ratio(pairs.brand, pairs.subtle)).toBeGreaterThanOrEqual(
        want.resize - 0.05,
      );
      expect(ratio(pairs.muted, pairs.subtle)).toBeGreaterThanOrEqual(
        want.head - 0.05,
      );
      expect(ratio(pairs.strong, pairs.surface)).toBeGreaterThanOrEqual(3);
    });
  }

  test("P10 [lint]: eslint (no-raw-color, no-numeric-z, no-jsx-literal) is clean on the component", () => {
    expect(() =>
      execFileSync("npx", ["eslint", "src/components/data-grid"], {
        stdio: "pipe",
      }),
    ).not.toThrow();
  });
});
