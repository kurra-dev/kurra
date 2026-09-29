import { expect, test, type Page } from "@playwright/test";

import {
  expectNoAxeViolations,
  openState,
  visualSuite,
} from "../support/visual";

visualSuite("icon-button");

const btn = '[data-slot="icon-button"]';
const probe = (name: string) => `[data-probe="${name}"]`;
const open = (page: Page, stateId: string, extra = {}) =>
  openState(page, { slug: "icon-button", stateId, ...extra });
const box = async (page: Page, sel: string) =>
  (await page.locator(sel).first().boundingBox())!;

const luminance = `(rgb) => {
  const m = rgb.match(/[\\d.]+/g).map(Number);
  const [r, g, b] = m.slice(0, 3).map((v) => {
    const s = v / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}`;
const ratioIn = (page: Page, a: string, b: string) =>
  page.evaluate(
    ({ a, b, luminance }) => {
      const lum = new Function(`return (${luminance})`)() as (
        s: string,
      ) => number;
      const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
      return (x! + 0.05) / (y! + 0.05);
    },
    { a, b, luminance },
  );

test.describe("icon-button browser behavior", () => {
  test("P1 ICB-02 [viewport]: the box is a --control-h square, 32 comfortable and 28 compact, in every variant", async ({
    page,
  }) => {
    for (const [density, size] of [
      ["comfortable", 32],
      ["compact", 28],
    ] as const) {
      await open(page, "live-pairs", { density });
      for (const name of [
        "ghost",
        "secondary",
        "danger",
        "unavailable",
        "disabled",
      ]) {
        const b = await box(page, probe(name));
        expect(b.width, `${name} ${density} w`).toBe(size);
        expect(b.height, `${name} ${density} h`).toBe(size);
      }
    }
  });

  test("P1 ICB-02 [viewport]: 44px with a coarse pointer, a 20px glyph for a 16px Icon, 8px between neighbours", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await open(page, "live-pairs");
    const a = await box(page, probe("ghost"));
    const b = await box(page, probe("secondary"));
    expect(a.width).toBe(44);
    expect(a.height).toBe(44);
    expect(b.x - (a.x + a.width)).toBe(8);
    const g = await page
      .locator(`${probe("ghost")} svg`)
      .first()
      .evaluate((el) => el.getBoundingClientRect().width);
    expect(g).toBe(20);
    await ctx.close();
  });

  test("P1 ICB-02: a fine pointer keeps the 16px glyph and 8px gaps", async ({
    page,
  }) => {
    await open(page, "live-pairs");
    const g = await page
      .locator(`${probe("ghost")} svg`)
      .first()
      .evaluate((el) => el.getBoundingClientRect().width);
    expect(g).toBe(16);
    const a = await box(page, probe("ghost"));
    const b = await box(page, probe("secondary"));
    expect(b.x - (a.x + a.width)).toBe(8);
  });

  test("P2 ICB-04 [viewport][keyboard]: a hover-revealed action is visible under a coarse pointer and on :focus-within, and Tab reaches it", async ({
    browser,
    page,
  }) => {
    await open(page, "live-hover-reveal");
    const actions = page.locator(probe("actions"));
    const opacity = () =>
      actions.evaluate((el) => getComputedStyle(el).opacity);
    expect(await opacity()).toBe("0");
    await page.keyboard.press("Tab");
    await expect(page.locator(btn)).toBeFocused();
    expect(await opacity()).toBe("1");
    await page.locator("body").click({ position: { x: 2, y: 2 } });
    await page.locator(btn).blur();
    expect(await opacity()).toBe("0");
    await page.locator(btn).hover({ force: true });
    expect(await opacity()).toBe("1");

    const ctx = await browser.newContext({ hasTouch: true });
    const touch = await ctx.newPage();
    await open(touch, "live-hover-reveal");
    expect(
      await touch
        .locator(probe("actions"))
        .evaluate((el) => getComputedStyle(el).opacity),
    ).toBe("1");
    await ctx.close();
  });

  test("P3 ICB-09 G-83 [visual]: busy and idle boxes are identical in both densities and variants", async ({
    page,
  }) => {
    for (const density of ["comfortable", "compact"]) {
      await open(page, "live-busy", { density });
      const idle: Record<string, { width: number; height: number }> = {};
      for (const p of ["ghost", "secondary"])
        idle[p] = await box(page, probe(p));
      await page.locator(probe("toggle")).click();
      await page.waitForTimeout(400);
      for (const p of ["ghost", "secondary"]) {
        const busy = await box(page, probe(p));
        expect(busy.width, `${p} ${density}`).toBe(idle[p]!.width);
        expect(busy.height, `${p} ${density}`).toBe(idle[p]!.height);
        await expect(page.locator(probe(p))).toHaveAttribute(
          "aria-busy",
          "true",
        );
      }
    }
  });

  test("P4 G-07 G-08 [visual]: contrast more widens the ring to 3px; forced colors keep the outline and the ghost border", async ({
    page,
  }) => {
    await open(page, "live-pairs");
    await page.emulateMedia({ contrast: "more" });
    await page.keyboard.press("Tab");
    const ring = (sel: string) =>
      page.locator(sel).evaluate((el) => {
        const c = getComputedStyle(el);
        return { w: c.outlineWidth, s: c.outlineStyle };
      });
    expect((await ring(probe("ghost"))).w).toBe("3px");
    await page.emulateMedia({
      contrast: "no-preference",
      forcedColors: "active",
    });
    await open(page, "live-pairs");
    const edge = (sel: string) =>
      page.locator(sel).evaluate((el) => {
        const c = getComputedStyle(el);
        return {
          w: c.borderTopWidth,
          s: c.borderTopStyle,
          c: c.borderTopColor,
        };
      });
    for (const name of ["ghost", "secondary", "danger"]) {
      const e = await edge(probe(name));
      expect(e.w, name).toBe("1px");
      expect(e.s, name).toBe("solid");
      expect(e.c, `${name} border is visible`).not.toBe("rgba(0, 0, 0, 0)");
    }
    expect((await edge(probe("disabled"))).s).toBe("dashed");
    await page.keyboard.press("Tab");
    const r = await ring(probe("ghost"));
    expect(r.s).toBe("solid");
    expect(r.w).toBe("3px");
  });

  test("P5 G-32 [visual]: reduced motion removes the colour transition and slows the spinner without a transform", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await open(page, "live-busy");
    await page.locator(probe("toggle")).click();
    await page.waitForTimeout(400);
    const r = await page.evaluate(() => {
      const b = document.querySelector<HTMLElement>('[data-probe="ghost"]')!;
      const svg = b.querySelector('[data-slot="spinner"] > svg')!;
      return {
        transition: getComputedStyle(b).transitionDuration,
        spin: getComputedStyle(svg).animationDuration,
        transform: getComputedStyle(b).transform,
      };
    });
    expect(r.transition).toBe("0s");
    expect(r.spin).toBe("2.4s");
    expect(r.transform).toBe("none");
  });

  test("P6 G-27 to G-30 [keyboard]: Tab shows a 2px ring and opens the name tooltip; a pointer click shows no ring; unavailable and busy stay in Tab order", async ({
    page,
  }) => {
    await open(page, "live-pairs");
    const first = page.locator(probe("ghost"));
    const outline = () =>
      first.evaluate((el) => {
        const c = getComputedStyle(el);
        return { w: c.outlineWidth, s: c.outlineStyle };
      });
    await first.click();
    expect((await outline()).s).toBe("none");
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    expect(await outline()).toEqual({ w: "2px", s: "solid" });
    await expect(page.getByRole("tooltip")).toHaveText("Copy digest");
    await page.keyboard.press("Escape");
    await expect(page.getByRole("tooltip")).toHaveCount(0);
    await expect(first).toBeFocused();
    for (let i = 0; i < 3; i++) await page.keyboard.press("Tab");
    await expect(page.locator(probe("unavailable"))).toBeFocused();
    await expect(page.getByRole("tooltip")).toHaveText(
      "Delete upstream. Requires upstreams:write",
    );
    await page.keyboard.press("Tab");
    await expect(page.locator(probe("disabled"))).not.toBeFocused();
  });

  test("P7 ICB-05 [visual]: four icon buttons fit at 360; a fifth sibling warns once in the console", async ({
    page,
  }) => {
    const warns: string[] = [];
    page.on("console", (m) => m.type() === "warning" && warns.push(m.text()));
    await open(page, "live-five", { width: 360 });
    const boxes = await page
      .locator(btn)
      .evaluateAll((els) => els.map((e) => e.getBoundingClientRect()));
    expect(boxes).toHaveLength(5);
    for (const b of boxes.slice(0, 4)) expect(b.right).toBeLessThanOrEqual(360);
    expect(warns.filter((w) => /At most 4 icon buttons/.test(w))).toHaveLength(
      1,
    );
  });

  test("P8 ICB-01 [axe]: the live states have no violations in both themes", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await open(page, "live-pairs", { theme });
      await expectNoAxeViolations(page);
    }
  });

  test("P9 ICB-01 [contrast]: computed pairs meet the contract in both themes", async ({
    page,
  }) => {
    const min = {
      light: { rest: 6.97, hover: 15.7, danger: 5.56, edge: 3.18 },
      dark: { rest: 7.1, hover: 13.4, danger: 5.7, edge: 3.74 },
    } as const;
    for (const theme of ["light", "dark"] as const) {
      await open(page, "live-pairs", { theme });
      const colors = (sel: string) =>
        page.locator(sel).evaluate((el) => {
          const c = getComputedStyle(el);
          const panel = getComputedStyle(el.closest(".bg-bg-surface")!);
          return {
            color: c.color,
            bg: c.backgroundColor,
            edge: c.borderTopColor,
            surface: panel.backgroundColor,
          };
        });
      const rest = await colors(probe("ghost"));
      expect(
        await ratioIn(page, rest.color, rest.surface),
      ).toBeGreaterThanOrEqual(min[theme].rest - 0.01);
      const sec = await colors(probe("secondary"));
      expect(await ratioIn(page, sec.edge, sec.surface)).toBeGreaterThanOrEqual(
        min[theme].edge - 0.01,
      );
      await page.locator(probe("ghost")).hover();
      await page.waitForTimeout(250);
      const hov = await colors(probe("ghost"));
      expect(await ratioIn(page, hov.color, hov.bg)).toBeGreaterThanOrEqual(
        min[theme].hover - 0.01,
      );
      await page.locator(probe("danger")).hover();
      await page.waitForTimeout(250);
      const dan = await colors(probe("danger"));
      expect(await ratioIn(page, dan.color, dan.bg)).toBeGreaterThanOrEqual(
        min[theme].danger - 0.01,
      );
    }
  });

  test("hover steps the fill of a live button but not of a disabled or unavailable one", async ({
    page,
  }) => {
    await open(page, "live-pairs");
    const fill = (name: string) =>
      page
        .locator(probe(name))
        .evaluate((el) => getComputedStyle(el).backgroundColor);
    const restLive = await fill("ghost");
    const restOff = await fill("unavailable");
    const restDis = await fill("disabled");
    await page.locator(probe("ghost")).hover();
    await page.waitForTimeout(250);
    expect(await fill("ghost")).not.toBe(restLive);
    await page.locator(probe("unavailable")).hover();
    await page.waitForTimeout(250);
    expect(await fill("unavailable")).toBe(restOff);
    await page.locator(probe("disabled")).hover({ force: true });
    await page.waitForTimeout(250);
    expect(await fill("disabled")).toBe(restDis);
  });
});
