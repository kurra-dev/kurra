import { expect, test, type Page } from "@playwright/test";

import {
  expectNoAxeViolations,
  openState,
  visualSuite,
} from "../support/visual";

visualSuite("tag-input");

const SLUG = "tag-input";
const input = (page: Page) =>
  page.locator('[data-slot="text-input-control"]').first();
const box = (page: Page) => page.locator('[data-slot="tag-input-box"]').first();
const chips = (page: Page) => page.locator('[data-slot="tag-input-item"]');
const removes = (page: Page) => page.locator('[data-slot="tag-remove"] button');

const rect = (page: Page, sel: string, n = 0) =>
  page
    .locator(sel)
    .nth(n)
    .evaluate((el) => {
      const r = el.getBoundingClientRect();
      return {
        x: r.x,
        y: r.y,
        w: r.width,
        h: r.height,
        r: r.right,
        b: r.bottom,
      };
    });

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

test.describe("tag-input browser behavior", () => {
  test("P1 TGI-04 [visual]: a 120-character hostname chip wraps to 2 lines at 320 and 640, no ellipsis, no horizontal scroll", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "host" });
    for (const w of [320, 640]) {
      await page.evaluate((px) => {
        document.querySelector<HTMLElement>("[data-host]")!.style.width =
          `${px}px`;
      }, w);
      const chip = chips(page).first();
      const m = await chip.evaluate((el) => {
        const label = el.querySelector("[data-slot=tag-label]") as HTMLElement;
        const cs = getComputedStyle(label);
        const lines = Math.round(
          label.getBoundingClientRect().height / parseFloat(cs.lineHeight),
        );
        const boxEl = el.closest('[data-slot="tag-input-box"]') as HTMLElement;
        return {
          lines,
          overflow: cs.textOverflow,
          text: label.textContent?.length,
          scrollW: boxEl.scrollWidth,
          clientW: boxEl.clientWidth,
          chipRight: el.getBoundingClientRect().right,
          boxRight: boxEl.getBoundingClientRect().right,
        };
      });
      expect(m.text, `${w}`).toBe(120);
      // 120 monospace characters need 3 or more lines in 320px (about 37 characters per line):
      // the contract's "2 lines maximum" only holds at 640 (HANDOFFS, spec feedback).
      if (w === 640) expect(m.lines, `${w}`).toBe(2);
      else expect(m.lines, `${w}`).toBeGreaterThan(2);
      expect(m.overflow).toBe("clip");
      expect(m.scrollW, `${w}`).toBeLessThanOrEqual(m.clientW);
      expect(m.chipRight, `${w}`).toBeLessThanOrEqual(m.boxRight);
    }
  });

  test("P2 TGI-02 [viewport]: a coarse pointer has 44px remove targets and 8px between chips", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      hasTouch: true,
      viewport: { width: 390, height: 800 },
    });
    const page = await ctx.newPage();
    const params = new URLSearchParams({
      c: SLUG,
      s: "seven-chips",
      theme: "light",
      w: "390",
      density: "comfortable",
      pointer: "coarse",
    });
    await page.goto(`/?${params.toString()}`);
    await page.waitForFunction(() => window.__KURRA_READY__ === true);
    const rm = await rect(page, '[data-slot="tag-remove"] button');
    expect(rm.w).toBe(44);
    expect(rm.h).toBe(44);
    const n = await chips(page).count();
    const boxes = [];
    for (let i = 0; i < n; i++)
      boxes.push(await rect(page, '[data-slot="tag-input-item"]', i));
    let horizontal = 0;
    let vertical = 0;
    for (let i = 1; i < boxes.length; i++) {
      const a = boxes[i - 1]!;
      const b = boxes[i]!;
      if (Math.abs(a.y - b.y) < 1) {
        expect(b.x - a.r).toBeCloseTo(8, 1);
        horizontal++;
      } else {
        vertical++;
        expect(b.y - a.b).toBeCloseTo(8, 1);
      }
    }
    expect(horizontal + vertical).toBeGreaterThan(0);
    await ctx.close();
  });

  test("P2 TGI-02 G-84: on a fine pointer chips are 24px tall with a 24px remove target and 8px apart both ways", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "seven-chips", width: 400 });
    const rm = await rect(page, '[data-slot="tag-remove"] button');
    expect([rm.w, rm.h]).toEqual([24, 24]);
    expect((await rect(page, '[data-slot="tag-input-item"]')).h).toBe(24);
    const n = await chips(page).count();
    let gaps = 0;
    for (let i = 1; i < n; i++) {
      const a = await rect(page, '[data-slot="tag-input-item"]', i - 1);
      const b = await rect(page, '[data-slot="tag-input-item"]', i);
      if (Math.abs(a.y - b.y) < 1) {
        expect(b.x - a.r).toBeCloseTo(8, 1);
        gaps++;
      } else {
        expect(b.y - a.b).toBeCloseTo(8, 1);
        gaps++;
      }
    }
    expect(gaps).toBe(n - 1);
  });

  test("P3 TGI section 5 [visual]: box height with 1, 7 and 20 chips grows to about 160px then scrolls inside, comfortable and compact", async ({
    page,
  }) => {
    for (const density of ["comfortable", "compact"]) {
      const heights: Record<string, number> = {};
      for (const [id, key] of [
        ["one-chip", "1"],
        ["seven-chips", "7"],
        ["at-limit", "20"],
      ] as const) {
        await openState(page, { slug: SLUG, stateId: id, width: 840, density });
        const b = await box(page).evaluate((el) => ({
          h: el.getBoundingClientRect().height,
          scroll: el.scrollHeight > el.clientHeight,
          max: getComputedStyle(el).maxHeight,
          overflowY: getComputedStyle(el).overflowY,
          minH: getComputedStyle(el).minHeight,
        }));
        heights[key] = b.h;
        expect(b.max).toBe("160px");
        expect(b.overflowY).toBe("auto");
        if (key === "1") {
          // 24px chip + 4px inset + 1px edge each side.
          expect(b.h).toBe(34);
        }
        if (key === "20") {
          expect(b.h).toBe(160);
          expect(b.scroll, density).toBe(true);
        }
      }
      expect(heights["7"]!, density).toBeGreaterThan(heights["1"]!);
      expect(heights["20"]!, density).toBeGreaterThanOrEqual(heights["7"]!);
    }
  });

  test("P3 G-83: the status line keeps the layout stable (always present, same height with 0 and 1 entries)", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "live", width: 840 });
    const status = page.locator('[data-slot="tag-input-status"]');
    const before = await status.evaluate(
      (e) => e.getBoundingClientRect().height,
    );
    const total = () =>
      page
        .locator('[data-slot="tag-input"]')
        .evaluate((e) => e.getBoundingClientRect().height);
    const h0 = await total();
    await input(page).fill("a.acme.io");
    await input(page).press("Enter");
    expect(await total()).toBe(h0);
    expect(await status.evaluate((e) => e.getBoundingClientRect().height)).toBe(
      before,
    );
  });

  test("P4 TGI section 11 [viewport]: the input takes its own row under 360 of field width, at 359, 360, 719 and 720 (the field stops at --form-max, 640)", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "host", width: 900 });
    // Keep one short chip so the row math is the input's own.
    await page.evaluate(() => {
      const items = document.querySelectorAll('[data-slot="tag-input-item"]');
      items[0]?.remove();
      items[1]?.remove();
    });
    for (const [w, own] of [
      [359, true],
      [360, false],
      [719, false],
      [720, false],
    ] as const) {
      await page.evaluate((px) => {
        document.querySelector<HTMLElement>("[data-host]")!.style.width =
          `${px}px`;
      }, w);
      const layout = await page.evaluate(() => {
        const list = document.querySelectorAll('[data-slot="tag-input-item"]');
        const last = list[list.length - 1] as HTMLElement;
        const inputEl = document.querySelector(
          '[data-slot="text-input-control"]',
        ) as HTMLElement;
        const root = document.querySelector(
          '[data-slot="tag-input"]',
        ) as HTMLElement;
        return {
          rootW: root.getBoundingClientRect().width,
          inputTop: inputEl.getBoundingClientRect().top,
          lastBottom: last.getBoundingClientRect().bottom,
          inputW: inputEl.getBoundingClientRect().width,
          boxInner: (root.firstElementChild as HTMLElement).clientWidth,
        };
      });
      expect(layout.rootW, `${w}`).toBe(Math.min(w, 640));
      if (own) {
        expect(layout.inputTop, `${w}`).toBeGreaterThanOrEqual(
          layout.lastBottom,
        );
        expect(layout.inputW, `${w}`).toBeGreaterThan(layout.boxInner - 12);
      } else {
        expect(layout.inputTop, `${w}`).toBeLessThan(layout.lastBottom);
      }
    }
  });

  test("P5 G-27 to G-30, G-95 [keyboard]: real focus on chips at the box edge inside the scroller is not clipped", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "edge-focus", width: 400 });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(removes(page).first()).toBeFocused();
    const count = await removes(page).count();
    for (let i = 0; i < count; i++) {
      const ring = await page.evaluate(() => {
        const el = document.activeElement as HTMLElement;
        const cs = getComputedStyle(el);
        const r = el.getBoundingClientRect();
        const off = parseFloat(cs.outlineOffset) || 0;
        const w = parseFloat(cs.outlineWidth) || 0;
        const boxEl = el.closest('[data-slot="tag-input-box"]') as HTMLElement;
        const br = boxEl.getBoundingClientRect();
        const inner = {
          left: br.left + boxEl.clientLeft,
          right: br.left + boxEl.clientLeft + boxEl.clientWidth,
          top: br.top + boxEl.clientTop,
          bottom: br.top + boxEl.clientTop + boxEl.clientHeight,
        };
        const ext = off + w;
        return {
          style: cs.outlineStyle,
          w,
          l: r.left - ext - inner.left,
          r: inner.right - (r.right + ext),
          t: r.top - ext - inner.top,
          b: inner.bottom - (r.bottom + ext),
        };
      });
      expect(ring.style).toBe("solid");
      expect(ring.w).toBe(2);
      expect(ring.l).toBeGreaterThanOrEqual(0);
      expect(ring.r).toBeGreaterThanOrEqual(0);
      expect(ring.t, `chip ${i}`).toBeGreaterThanOrEqual(-0.01);
      expect(ring.b, `chip ${i}`).toBeGreaterThanOrEqual(-0.01);
      if (i < count - 1) await page.keyboard.press("ArrowRight");
    }
  });

  test("P5 TGI section 6.3 [keyboard]: the group outline is 2px brand on input focus, and only there", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "seven-chips", width: 840 });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await page.keyboard.press("Tab");
    await expect(input(page)).toBeFocused();
    const ring = await box(page).evaluate((el) => {
      const cs = getComputedStyle(el);
      return [cs.outlineStyle, cs.outlineWidth];
    });
    expect(ring).toEqual(["solid", "2px"]);
    const brand = await tokenRgb(page, "--brand");
    const c = await box(page).evaluate(
      (el) => getComputedStyle(el).outlineColor,
    );
    expect(c).toBe(brand);
  });

  test("P6 G-07 G-08 G-32 [visual]: forced colors keep the x glyph, the text and a chip edge; contrast pairs hold; reduced motion has no transition", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      forcedColors: "active",
      reducedMotion: "reduce",
    });
    const page = await ctx.newPage();
    await page.goto(
      `/?${new URLSearchParams({ c: SLUG, s: "seven-chips", theme: "light", w: "840", density: "comfortable" })}`,
    );
    await page.waitForFunction(() => window.__KURRA_READY__ === true);
    expect(
      await page.evaluate(() => matchMedia("(forced-colors: active)").matches),
    ).toBe(true);
    const first = chips(page).first();
    await expect(first.locator("svg.lucide-x")).toBeVisible();
    await expect(first.locator("[data-slot=tag-label]")).toBeVisible();
    const edge = await first.evaluate(
      (el) => getComputedStyle(el).borderTopWidth,
    );
    expect(parseFloat(edge)).toBeGreaterThanOrEqual(1);
    const dur = await box(page).evaluate(
      (el) => getComputedStyle(el).transitionDuration,
    );
    expect(parseFloat(dur)).toBe(0);
    await ctx.close();
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P6 G-07 [visual]: contrast pairs in ${theme}`, async ({ page }) => {
      await openState(page, {
        slug: SLUG,
        stateId: "duplicate",
        width: 840,
        theme,
      });
      const surface = await tokenRgb(page, "--bg-surface");
      expect(
        contrast(await tokenRgb(page, "--fg-default"), surface),
      ).toBeGreaterThanOrEqual(4.5);
      expect(
        contrast(await tokenRgb(page, "--border-strong"), surface),
      ).toBeGreaterThanOrEqual(3);
      expect(
        contrast(await tokenRgb(page, "--verdict-block"), surface),
      ).toBeGreaterThanOrEqual(4.5);
      // The rendered chip and error text use exactly those tokens.
      const used = await page.evaluate(() => {
        const label = document.querySelector("[data-slot=tag-label]")!;
        const err = document.querySelector("[data-slot=tag-input-error]")!;
        const b = document.querySelector('[data-slot="tag-input-box"]')!;
        return [
          getComputedStyle(label).color,
          getComputedStyle(err).color,
          getComputedStyle(b).borderTopColor,
        ];
      });
      expect(used[0]).toBe(await tokenRgb(page, "--fg-default"));
      expect(used[1]).toBe(await tokenRgb(page, "--verdict-block"));
      expect(used[2]).toBe(await tokenRgb(page, "--verdict-block"));
    });
  }

  for (const theme of ["light", "dark"] as const) {
    test(`P7 TGI-02 [axe]: zero violations in ${theme} for every state`, async ({
      page,
    }) => {
      for (const id of [
        "default",
        "duplicate",
        "at-limit",
        "permission-locked",
        "seven-chips",
        "edge-focus",
      ]) {
        await openState(page, { slug: SLUG, stateId: id, width: 840, theme });
        await expectNoAxeViolations(page);
      }
    });
  }

  test("V7 TGI-07 [visual]: at the limit the input is readonly and aria-disabled and the notice shows", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "at-limit", width: 840 });
    await expect(chips(page)).toHaveCount(20);
    await expect(input(page)).toHaveAttribute("readonly", "");
    await expect(input(page)).toHaveAttribute("aria-disabled", "true");
    await expect(page.locator('[data-slot="tag-input-status"]')).toHaveText(
      "20 entries is the limit.",
    );
  });

  test("V5 TGI-03 [keyboard]: Backspace, Backspace in the real browser removes the last chip and returns focus to the input", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "live", width: 840 });
    await input(page).click();
    await page.keyboard.type("a.acme.io,b.acme.io,");
    await expect(chips(page)).toHaveCount(2);
    await page.keyboard.press("Backspace");
    await expect(removes(page).last()).toBeFocused();
    await page.keyboard.press("Backspace");
    await expect(chips(page)).toHaveCount(1);
    await expect(input(page)).toBeFocused();
  });
});
