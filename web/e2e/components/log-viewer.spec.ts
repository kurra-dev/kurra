import { expect, test, type Page } from "@playwright/test";
import pixelmatch from "pixelmatch";
import { PNG } from "pngjs";

import { CONTEXT_OPTIONS, SCREENSHOT_OPTIONS } from "../support/chromium";
import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { expectNoAxeViolations, visualSuite } from "../support/visual";

const SLUG = "log-viewer";

visualSuite(SLUG);

const ourUrl = (
  state: string,
  theme: string,
  width: number,
  cw?: number,
  extra: Record<string, string> = {},
) =>
  `/?${new URLSearchParams({
    c: SLUG,
    s: state,
    theme,
    w: String(width),
    density: "comfortable",
    pointer: "fine",
    ...(cw ? { cw: String(cw) } : {}),
    ...extra,
  })}`;

const open = async (
  page: Page,
  stateId: string,
  {
    vp = 1200,
    theme = "light",
    h,
  }: { vp?: number; theme?: string; h?: number } = {},
) => {
  await page.goto(
    ourUrl(stateId, theme, vp + 32, vp, h ? { h: String(h) } : {}),
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
};
const root = (page: Page) => page.locator('[data-slot="log-viewer"]');
const viewport = (page: Page) =>
  page.locator('[data-slot="log-viewer-viewport"]');
const frames = (page: Page) =>
  page.evaluate(
    () =>
      new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))),
  );
const setRootWidth = async (page: Page, px: number) => {
  await root(page).evaluate((el, w) => (el.style.width = `${w}px`), px);
  await frames(page);
};

test.describe("log-viewer browser cases", () => {
  test("P1 LOG-04 [viewport]: gutter format and toolbar tiers at 359, 360, 479, 480, 719, 720; the page never scrolls sideways", async ({
    page,
  }) => {
    await open(page, "selected");
    for (const w of [359, 360, 479, 480, 719, 720]) {
      await setRootWidth(page, w);
      const ms = page
        .locator('[data-slot="log-viewer-row"]')
        .first()
        .locator("> span")
        .first()
        .locator("> span");
      const full = await ms.isVisible();
      // under 480 the gutter is HH:MM:SS
      expect(full, `${w} milliseconds`).toBe(w >= 480);
      const follow = page.getByRole("button", { name: "Follow" }).first();
      expect(await follow.isVisible(), `${w} Follow inline`).toBe(w >= 480);
      expect(
        await page.getByRole("button", { name: "More actions" }).isVisible(),
        `${w} overflow`,
      ).toBe(w < 480);
      const doc = await page.evaluate(() => ({
        scroll: document.documentElement.scrollWidth,
        win: window.innerWidth,
      }));
      expect(doc.scroll, `${w} page`).toBeLessThanOrEqual(doc.win);
      const gutter = await page
        .locator('[data-slot="log-viewer-row"]')
        .first()
        .evaluate(
          (el) => getComputedStyle(el).gridTemplateColumns.split(" ")[0],
        );
      expect(parseFloat(gutter!), `${w} gutter`).toBeGreaterThan(0);
    }
  });

  test("P1 [viewport]: the overflow menu holds Follow, Wrap and Download and they work", async ({
    page,
  }) => {
    await open(page, "static", { vp: 400 });
    await setRootWidth(page, 400);
    await page.getByRole("button", { name: "More actions" }).click();
    const wrap = page.getByRole("menuitemcheckbox", { name: "Wrap lines" });
    await expect(wrap).toBeVisible();
    await expect(
      page.getByRole("menuitem", { name: "Download raw" }),
    ).toBeVisible();
    await wrap.click();
    await expect(
      page.locator('[data-slot="log-viewer-row"]').first(),
    ).toHaveClass(/whitespace-pre-wrap/);
  });

  test("P2 LOG-04 [viewport]: 200 percent zoom wraps by default and never scrolls in two dimensions; a short viewport caps the height at 60dvh", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      ...CONTEXT_OPTIONS,
      viewport: { width: 640, height: 300 },
      deviceScaleFactor: 2,
    });
    const page = await ctx.newPage();
    await open(page, "long-line", { vp: 604 });
    await expect(
      page.getByRole("button", { name: "Wrap lines" }),
    ).toHaveAttribute("aria-pressed", "true");
    const m = await viewport(page).evaluate((el) => ({
      sw: el.scrollWidth,
      cw: el.clientWidth,
      doc: document.documentElement.scrollWidth,
      win: window.innerWidth,
    }));
    expect(m.sw, "no horizontal scroll in the viewport").toBeLessThanOrEqual(
      m.cw,
    );
    expect(m.doc).toBeLessThanOrEqual(m.win);
    await ctx.close();

    const short = await browser.newContext({
      ...CONTEXT_OPTIONS,
      viewport: { width: 1366, height: 600 },
    });
    const p2 = await short.newPage();
    await open(p2, "long-line", { vp: 1200, h: 400 });
    // 60dvh of 600 is 360px (70dvh would be 420px)
    expect(
      await viewport(p2).evaluate((el) => getComputedStyle(el).maxHeight),
    ).toBe("360px");
    await p2.goto(ourUrl("long-line", "light", 1232, 1200));
    await p2.waitForFunction(() => window.__KURRA_READY__ === true);
    expect(
      await viewport(p2).evaluate((el) => getComputedStyle(el).maxHeight),
    ).toBe("420px");
    await short.close();
  });

  test("P2 LOG-04 [viewport]: a long line scrolls sideways inside the viewport when Wrap is off, never the page, never truncated", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 800, height: 700 });
    await open(page, "long-line", { vp: 700 });
    const m = await viewport(page).evaluate((el) => ({
      sw: el.scrollWidth,
      cw: el.clientWidth,
      doc: document.documentElement.scrollWidth,
      win: window.innerWidth,
    }));
    expect(m.sw).toBeGreaterThan(m.cw);
    expect(m.doc).toBeLessThanOrEqual(m.win);
    await expect(viewport(page)).toContainText("very-long-package-name");
    const cut = await viewport(page)
      .locator('[data-slot="log-viewer-row"]')
      .first()
      .evaluate((el) => getComputedStyle(el).textOverflow);
    expect(cut).toBe("clip");
  });

  for (const state of ["live-following", "selected", "all-tones"]) {
    test(`P3 LOG-01 [visual]: the viewport is identical in light and dark (${state})`, async ({
      browser,
    }) => {
      const shot = async (theme: string) => {
        const ctx = await browser.newContext({ ...CONTEXT_OPTIONS });
        const page = await ctx.newPage();
        await open(page, state, { theme });
        // the day separator hairline follows the page theme
        await page.addStyleTag({
          content:
            '[data-slot="log-viewer-day"]{border-color:transparent!important}',
        });
        const el = viewport(page);
        const b = (await el.boundingBox())!;
        // inside the 1px page-theme border
        const buf = await page.screenshot({
          ...SCREENSHOT_OPTIONS,
          clip: {
            x: b.x + 1,
            y: b.y + 1,
            width: b.width - 2,
            height: b.height - 2,
          },
        });
        await ctx.close();
        return PNG.sync.read(buf);
      };
      const a = await shot("light");
      const b = await shot("dark");
      expect(a.width).toBe(b.width);
      expect(a.height).toBe(b.height);
      const n = pixelmatch(a.data, b.data, undefined, a.width, a.height, {
        threshold: 0,
        includeAA: true,
      });
      expect(n).toBe(0);
    });
  }

  test("P4 G-08 [visual]: forced colors keep the level labels, the viewport is Canvas, a selected row has an outline", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await open(page, "all-tones");
    const vp = viewport(page);
    for (const label of ["DBG", "INF", "OK", "WRN", "ERR"])
      await expect(vp.getByText(label, { exact: true })).toBeVisible();
    const bg = await vp.evaluate((el) => getComputedStyle(el).backgroundColor);
    expect(bg).not.toBe("rgb(7, 10, 15)");
    const sel = page.locator('[data-slot="log-viewer-row"][data-selected]');
    const o = await sel.evaluate((el) => {
      const c = getComputedStyle(el);
      return [c.outlineStyle, c.outlineWidth];
    });
    expect(o).toEqual(["solid", "2px"]);
  });

  test("P5 G-32 [motion]: reduced motion changes nothing and nothing animates", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ reducedMotion: "reduce" });
    const page = await ctx.newPage();
    await open(page, "live-following");
    const moving = await page.evaluate(
      () =>
        document
          .getAnimations()
          .map((a) => (a.effect as KeyframeEffect).target as Element)
          .filter((t) => !t.closest('[data-slot="button-spinner"]')).length,
    );
    expect(moving).toBe(0);
    await ctx.close();
  });

  test("P6 LOG-09 [keyboard]: Tab order is search, toolbar, viewport; the ring is --log-accent on --log-bg", async ({
    page,
  }) => {
    await open(page, "selected");
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    const order: string[] = [];
    for (let i = 0; i < 8; i++) {
      await page.keyboard.press("Tab");
      const name = await page.evaluate(
        () =>
          document.activeElement?.getAttribute("aria-label") ??
          document.activeElement?.textContent?.trim() ??
          "",
      );
      order.push(name);
      if (await viewport(page).evaluate((el) => el === document.activeElement))
        break;
    }
    expect(order.slice(0, 5)).toEqual([
      "Search output",
      "Clear search",
      "Follow",
      "Wrap",
      "Download raw output",
    ]);
    expect(order.at(-1)).toBe("Scan output for lodash-es 4.17.22");
    const ring = await viewport(page).evaluate((el) => {
      const c = getComputedStyle(el);
      const tok = getComputedStyle(document.documentElement);
      const probe = document.createElement("i");
      probe.style.color = "var(--log-accent)";
      document.body.appendChild(probe);
      const accent = getComputedStyle(probe).color;
      probe.remove();
      void tok;
      return {
        style: c.outlineStyle,
        width: c.outlineWidth,
        color: c.outlineColor,
        accent,
        bg: c.backgroundColor,
      };
    });
    expect(ring.style).toBe("solid");
    expect(ring.width).toBe("2px");
    expect(ring.color).toBe(ring.accent);
    expect(ring.bg).toBe("rgb(7, 10, 15)");
  });

  test("P6 LOG-09 [keyboard]: PageDown, End and Home scroll the focused viewport; / focuses Search and Escape returns", async ({
    page,
  }) => {
    await open(page, "many-lines");
    const vp = viewport(page);
    await vp.focus();
    await page.keyboard.press("Home");
    await expect.poll(() => vp.evaluate((el) => el.scrollTop)).toBe(0);
    await page.keyboard.press("PageDown");
    await expect
      .poll(() => vp.evaluate((el) => el.scrollTop))
      .toBeGreaterThan(0);
    await page.keyboard.press("End");
    await expect
      .poll(() =>
        vp.evaluate((el) => el.scrollHeight - el.scrollTop - el.clientHeight),
      )
      .toBeLessThan(2);
    await page.keyboard.press("/");
    await expect(page.getByRole("searchbox")).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(vp).toBeFocused();
  });

  test("P7 G-21 [viewport]: the toolbar controls are 44px on touch and the rows stay 20px", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ ...COARSE_CONTEXT_OPTIONS });
    const page = await ctx.newPage();
    await open(page, "selected", { vp: 800 });
    for (const name of ["Follow", "Wrap", "Download raw"]) {
      const b = await page.getByRole("button", { name }).first().boundingBox();
      expect(b!.height, name).toBeGreaterThanOrEqual(44);
    }
    const search = await page
      .locator('[data-slot="text-input"]')
      .first()
      .boundingBox();
    expect(search!.height).toBeGreaterThanOrEqual(44);
    const row = await page
      .locator('[data-slot="log-viewer-row"]')
      .first()
      .boundingBox();
    expect(row!.height).toBe(20);
    await ctx.close();
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P8 LOG-03, LOG-09 [axe]: no violations in any state [${theme}]`, async ({
      page,
    }) => {
      for (const id of [
        "live-paused",
        "loading",
        "empty",
        "selected",
        "static",
        "live-following",
        "many-lines",
        "long-line",
        "all-tones",
        "error",
      ]) {
        await open(page, id, { theme });
        // the viewport is a scrollable region (LOG-09): focusable and named, nothing else to skip
        await expectNoAxeViolations(page);
      }
    });
  }

  test("P9 LOG-07 [contrast]: every message color is at least 4.5 to 1 on --log-bg (and on the match and selected fills)", async ({
    page,
  }) => {
    await open(page, "all-tones");
    const ratios = await page.evaluate(() => {
      const parse = (c: string) =>
        (c.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
      const lum = ([r, g, b]: number[]) => {
        const f = (v: number) => {
          const s = (v ?? 0) / 255;
          return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
        };
        return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
      };
      const ratio = (a: string, b: string) => {
        const [la, lb] = [lum(parse(a)), lum(parse(b))].sort((x, y) => y - x);
        return (la! + 0.05) / (lb! + 0.05);
      };
      const vp = document.querySelector<HTMLElement>(
        '[data-slot="log-viewer-viewport"]',
      )!;
      const bg = getComputedStyle(vp).backgroundColor;
      const out: Record<string, number> = {};
      const rows = [
        ...vp.querySelectorAll<HTMLElement>('[data-slot="log-viewer-row"]'),
      ];
      for (const row of rows) {
        const [ts, level, msg] = [...row.children] as HTMLElement[];
        const under = row.hasAttribute("data-selected")
          ? getComputedStyle(row).backgroundColor
          : bg;
        out[`ts ${row.dataset.tone}`] = ratio(
          getComputedStyle(ts!).color,
          under,
        );
        out[`level ${row.dataset.tone}`] = ratio(
          getComputedStyle(level!).color,
          under,
        );
        out[`message ${row.dataset.tone}`] = ratio(
          getComputedStyle(msg!).color,
          under,
        );
        const red = row.querySelector<HTMLElement>(
          '[data-slot="log-viewer-redacted"]',
        );
        if (red)
          out[`redacted ${row.dataset.tone}`] = ratio(
            getComputedStyle(red).color,
            under,
          );
        const mark = row.querySelector<HTMLElement>("mark");
        if (mark)
          out[`match ${row.dataset.tone}`] = ratio(
            getComputedStyle(mark).color,
            getComputedStyle(mark).backgroundColor,
          );
      }
      return out;
    });
    for (const [name, r] of Object.entries(ratios))
      expect(r, name).toBeGreaterThanOrEqual(4.5);
    expect(Object.keys(ratios).length).toBeGreaterThan(15);
  });

  test("P10 LOG-01 [lint]: the viewport is not the inset fill and has no syntax tokens", async ({
    page,
  }) => {
    await open(page, "selected");
    const html = await viewport(page).evaluate((el) => el.outerHTML);
    expect(html).not.toMatch(/bg-inset|syn-/);
    const bg = await viewport(page).evaluate(
      (el) => getComputedStyle(el).backgroundColor,
    );
    expect(bg).toBe("rgb(7, 10, 15)");
  });

  test("LOG-05 [unit]: 2,400 lines render a window of rows; End follows to the last line", async ({
    page,
  }) => {
    await open(page, "many-lines");
    const count = await page.locator('[data-slot="log-viewer-row"]').count();
    expect(count).toBeGreaterThan(5);
    expect(count).toBeLessThan(150);
    // Follow is on: the last line is in view without scrolling by hand
    await expect(
      viewport(page).getByText("line 2399 of the sync job"),
    ).toBeVisible();
    await expect(page.getByText("2,400 lines")).toBeVisible();
    await expect(page.getByText("Following")).toBeVisible();
  });

  test("LOG-08 [keyboard]: scrolling up pauses Follow and never moves the view; the chip and End resume", async ({
    page,
  }) => {
    await open(page, "live-following");
    const vp = viewport(page);
    const status = page.locator('[data-slot="log-viewer-status"]');
    await expect(status).toContainText("Following");
    await vp.hover();
    await page.mouse.wheel(0, -120);
    await expect(status).toContainText("Paused");
    const before = await vp.evaluate((el) => el.scrollTop);
    await frames(page);
    expect(await vp.evaluate((el) => el.scrollTop)).toBe(before);
    await vp.focus();
    await page.keyboard.press("End");
    await expect(status).toContainText("Following");
  });

  test("CLS: toggling Follow, Wrap and the search count does not move the toolbar or the viewport box", async ({
    page,
  }) => {
    await open(page, "live-following");
    const box = async () => ({
      toolbar: await page
        .locator('[data-slot="log-viewer-toolbar"]')
        .boundingBox(),
      vp: await viewport(page).boundingBox(),
      status: await page
        .locator('[data-slot="log-viewer-status"]')
        .boundingBox(),
    });
    const before = await box();
    await page.getByRole("button", { name: "Follow" }).click();
    await page.getByRole("button", { name: "Wrap lines" }).click();
    await page.getByRole("searchbox").fill("sync");
    await frames(page);
    expect(await box()).toEqual(before);
  });

  test("LOG-10 [unit]: the selected row shows the bar and Copy appears with a selection", async ({
    page,
  }) => {
    await open(page, "selected");
    const row = page.locator('[data-slot="log-viewer-row"][data-selected]');
    await expect(row).toHaveCount(1);
    const shadow = await row.evaluate((el) => getComputedStyle(el).boxShadow);
    expect(shadow).toContain("inset");
    await expect(
      page.getByRole("button", { name: "Copy selected lines" }),
    ).toBeVisible();
  });
});
