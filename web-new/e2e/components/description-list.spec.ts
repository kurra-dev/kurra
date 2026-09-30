import { expect, test, type Page } from "@playwright/test";

import {
  expectNoAxeViolations,
  openState,
  visualSuite,
} from "../support/visual";

visualSuite("description-list");

const ITEM = '[data-slot="description-list-item"]';
const DL = '[data-slot="description-list"]';
const SLUG = "description-list";

const pinWidth = (page: Page, px: number) =>
  page.evaluate((w) => {
    document.querySelector<HTMLElement>(".harness .state")!.style.width =
      `${w}px`;
  }, px);

const box = async (page: Page, selector: string, nth = 0) =>
  (await page.locator(selector).nth(nth).boundingBox())!;

test.describe("description-list browser behavior", () => {
  for (const [content, inline] of [
    [480, true],
    [479, false],
  ] as const) {
    test(`P1 DSC-05 [viewport]: ${content}px container is ${inline ? "inline" : "stacked"}; the term column stays 128 to 192`, async ({
      page,
    }) => {
      await openState(page, {
        slug: SLUG,
        stateId: "inline-comfortable",
        width: 1280,
      });
      await pinWidth(page, content);
      expect((await box(page, DL)).width).toBe(content);
      const dt = await box(page, `${ITEM} dt`, 1);
      const dd = await box(page, `${ITEM} dd`, 1);
      if (inline) {
        expect(dd.x).toBeGreaterThan(dt.x + dt.width - 1);
        expect(Math.abs(dd.y - dt.y)).toBeLessThan(6);
        const term = await page.evaluate(() => {
          const row = document.querySelectorAll(
            '[data-slot="description-list-item"]',
          )[1] as HTMLElement;
          return parseFloat(
            getComputedStyle(row).gridTemplateColumns.split(" ")[0]!,
          );
        });
        expect(term).toBeGreaterThanOrEqual(128);
        expect(term).toBeLessThanOrEqual(192);
        expect(term).toBe(160);
      } else {
        expect(dd.y).toBeGreaterThan(dt.y + dt.height - 1);
        expect(Math.abs(dd.x - dt.x)).toBeLessThan(1);
      }
    });
  }

  for (const [content, inline] of [
    [480, true],
    [479, false],
  ] as const) {
    test(`P1 DSC-05 [viewport]: compact at ${content}px is ${inline ? "inline" : "stacked"}`, async ({
      page,
    }) => {
      await openState(page, {
        slug: SLUG,
        stateId: "compact-copy-hover-focus",
        width: 1280,
        density: "compact",
      });
      await pinWidth(page, content);
      const dt = await box(page, `${ITEM} dt`, 0);
      const dd = await box(page, `${ITEM} dd`, 0);
      if (inline) expect(Math.abs(dd.y - dt.y)).toBeLessThan(6);
      else expect(dd.y).toBeGreaterThan(dt.y + dt.height - 1);
    });
  }

  test("P1 DSC-05 [viewport]: the term column clamps a consumer width to 128 and 192", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "inline-comfortable",
      width: 1280,
    });
    await pinWidth(page, 700);
    for (const [asked, got] of [
      ["80px", 128],
      ["300px", 192],
      ["176px", 176],
    ] as const) {
      const col = await page.evaluate((w) => {
        const row = document.querySelectorAll<HTMLElement>(
          '[data-slot="description-list-item"]',
        )[1]!;
        row.style.setProperty("--x-description-list-term-w", w);
        return parseFloat(
          getComputedStyle(row).gridTemplateColumns.split(" ")[0]!,
        );
      }, asked);
      expect(col).toBe(got);
    }
  });

  test("P2 DSC-03 [visual]: a long description wraps and grows the row; nothing is truncated", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "long-description",
      width: 360,
    });
    const dd = page.locator("dd");
    const h = (await dd.boundingBox())!.height;
    expect(h).toBeGreaterThan(20 * 3);
    expect(
      await dd.evaluate(
        (e) =>
          e.scrollWidth <= e.clientWidth &&
          getComputedStyle(e).overflow === "visible",
      ),
    ).toBe(true);
    await expect(dd).toContainText("until the upgrade lands.");
    await pinWidth(page, 900);
    expect((await dd.boundingBox())!.height).toBeLessThan(h);
  });

  test("P4 DSC-09 [viewport]: the copy control sits 8px from the value", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "inline-comfortable",
      width: 1280,
    });
    const value = await page
      .locator("dd")
      .filter({ has: page.getByRole("button", { name: "Copy digest" }) })
      .locator("span[tabindex]")
      .boundingBox();
    const copy = await page
      .getByRole("button", { name: "Copy digest" })
      .boundingBox();
    expect(copy!.width).toBe(24);
    expect(copy!.height).toBe(24);
    expect(copy!.x - (value!.x + value!.width)).toBe(8);
  });

  test("P4 DSC-09 [viewport]: wrapped chips are 8px apart across and 4px down; the copy row keeps 8px down", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "compact-copy-hover-focus",
      width: 360,
      density: "compact",
    });
    await pinWidth(page, 250);
    const chips = page.locator('[data-slot="chip"]');
    const a = (await chips.nth(0).boundingBox())!;
    const b = (await chips.nth(1).boundingBox())!;
    expect(Math.abs(a.x - b.x)).toBeLessThan(1);
    expect(b.y - (a.y + a.height)).toBe(4);
    await pinWidth(page, 900);
    const c = (await chips.nth(0).boundingBox())!;
    const d = (await chips.nth(1).boundingBox())!;
    expect(d.x - (c.x + c.width)).toBe(8);
  });

  test("P4 DSC-10 [viewport]: compact rows are 32px and neighbouring copy controls are 8px apart", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "compact-copy-hover-focus",
      width: 840,
      density: "compact",
    });
    await pinWidth(page, 700);
    const rows = page.locator(ITEM);
    for (let i = 0; i < 3; i += 1)
      expect((await rows.nth(i).boundingBox())!.height).toBe(32);
    const first = (await page
      .getByRole("button", { name: "Copy digest" })
      .nth(0)
      .boundingBox())!;
    const second = (await page
      .getByRole("button", { name: "Copy digest" })
      .nth(1)
      .boundingBox())!;
    expect(second.y - (first.y + first.height)).toBe(8);
    const pad = await rows.nth(0).evaluate((e) => {
      const s = getComputedStyle(e);
      return [s.paddingTop, s.paddingBottom];
    });
    expect(pad).toEqual(["4px", "4px"]);
  });

  test("P4 DSC-11 [visual][viewport]: copy hover and focus stay inside their own 24px box and clear the neighbour", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "compact-copy-hover-focus",
      width: 840,
      density: "compact",
    });
    await pinWidth(page, 700);
    const buttons = page.getByRole("button", { name: "Copy digest" });
    const rest = (await buttons.nth(0).boundingBox())!;
    await buttons.nth(0).hover();
    const hover = (await buttons.nth(0).boundingBox())!;
    expect(hover).toEqual(rest);
    expect(
      await buttons.nth(0).evaluate((e) => getComputedStyle(e).backgroundColor),
    ).not.toBe("rgba(0, 0, 0, 0)");
    const ring = await buttons.nth(1).evaluate((e) => {
      const s = getComputedStyle(e);
      return {
        focus: e === document.activeElement && e.matches(":focus-visible"),
        reach: parseFloat(s.outlineWidth) + parseFloat(s.outlineOffset),
      };
    });
    expect(ring.focus).toBe(true);
    expect(ring.reach).toBeGreaterThan(0);
    expect(ring.reach).toBeLessThan(8);
    const focused = (await buttons.nth(1).boundingBox())!;
    expect(focused.width).toBe(24);
    expect(focused.height).toBe(24);
  });

  for (const [content, cols] of [
    [800, 3],
    [799, 2],
    [480, 2],
    [479, 1],
  ] as const) {
    test(`P5 grid [viewport]: ${content}px container shows ${cols} column(s)`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "grid", width: 1280 });
      await pinWidth(page, content);
      const xs = await page
        .locator(ITEM)
        .evaluateAll((els) => [
          ...new Set(els.map((e) => Math.round(e.getBoundingClientRect().x))),
        ]);
      expect(xs).toHaveLength(Math.min(cols, 3));
      expect(
        await page
          .locator(DL)
          .evaluate(
            (e) => getComputedStyle(e).gridTemplateColumns.split(" ").length,
          ),
      ).toBe(cols);
    });
  }

  test("P6 G-21 G-85 [viewport]: on a coarse pointer the copy target is 44px and rows keep 8px around it", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await openState(page, {
      slug: SLUG,
      stateId: "compact-copy-hover-focus",
      width: 840,
      density: "compact",
    });
    await pinWidth(page, 700);
    const buttons = page.getByRole("button", { name: "Copy digest" });
    const a = (await buttons.nth(0).boundingBox())!;
    const b = (await buttons.nth(1).boundingBox())!;
    expect(a.width).toBeGreaterThanOrEqual(44);
    expect(a.height).toBeGreaterThanOrEqual(44);
    expect(b.y - (a.y + a.height)).toBeGreaterThanOrEqual(8);
    await ctx.close();
  });

  test("P7 contrast [contrast]: term, description, dash and group heading meet 4.5:1 on the surface in both themes", async ({
    page,
  }) => {
    const ratio = (page: Page, theme: "light" | "dark") =>
      openState(page, {
        slug: SLUG,
        stateId: "inline-comfortable",
        theme,
        width: 1280,
      }).then(() =>
        page.evaluate(() => {
          const rgb = (c: string) =>
            (c.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
          const lum = ([r, g, b]: number[]) => {
            const f = (v: number) => {
              const x = v / 255;
              return x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4;
            };
            return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
          };
          const contrast = (fg: string, bg: string) => {
            const [l1, l2] = [lum(rgb(fg)), lum(rgb(bg))].sort((x, y) => y - x);
            return (l1! + 0.05) / (l2! + 0.05);
          };
          const dl = document.querySelector('[data-slot="description-list"]')!;
          const bg = getComputedStyle(dl).backgroundColor;
          const color = (sel: string) =>
            getComputedStyle(document.querySelector(sel)!).color;
          const dash = [...document.querySelectorAll("dd span")].find(
            (s) => s.textContent === "–",
          )!;
          return {
            term: contrast(color("dt"), bg),
            desc: contrast(color("dd"), bg),
            dash: contrast(getComputedStyle(dash).color, bg),
            group: contrast(
              color('[data-slot="description-list-group-label"]'),
              bg,
            ),
          };
        }),
      );
    for (const theme of ["light", "dark"] as const) {
      const r = await ratio(page, theme);
      for (const v of Object.values(r)) expect(v).toBeGreaterThanOrEqual(4.5);
    }
  });

  test("P7 axe [axe]: the long description and secret states have no violations in the browser", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "secret-inherited-help" });
    await expectNoAxeViolations(page);
    await openState(page, {
      slug: SLUG,
      stateId: "long-description",
      width: 360,
    });
    await expectNoAxeViolations(page);
  });

  test("G-63 CLS [viewport]: loading rows are as tall as ready rows in the inline layout", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "loading", width: 1280 });
    await pinWidth(page, 700);
    const loading = (await box(page, DL)).height;
    await openState(page, { slug: SLUG, stateId: "grid", width: 1280 });
    await pinWidth(page, 700);
    expect(loading).toBeGreaterThan(0);
    await openState(page, {
      slug: SLUG,
      stateId: "inline-comfortable",
      width: 1280,
    });
    await pinWidth(page, 700);
    const rows = await page
      .locator(ITEM)
      .evaluateAll((els) => els.map((e) => e.getBoundingClientRect().height));
    expect(Math.min(...rows)).toBe(36);
    await openState(page, { slug: SLUG, stateId: "loading", width: 1280 });
    await pinWidth(page, 700);
    const skel = await page
      .locator(ITEM)
      .evaluateAll((els) => els.map((e) => e.getBoundingClientRect().height));
    expect(skel).toEqual([36, 36, 36]);
  });

  test("G-08 forced colors [visual]: the list keeps its border and text follows system colors", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, {
      slug: SLUG,
      stateId: "inline-comfortable",
      width: 1280,
    });
    const r = await page.evaluate(() => {
      const probe = document.createElement("span");
      probe.style.color = "CanvasText";
      document.body.append(probe);
      const canvasText = getComputedStyle(probe).color;
      probe.remove();
      const dl = document.querySelector('[data-slot="description-list"]')!;
      return {
        border: getComputedStyle(dl).borderTopWidth,
        style: getComputedStyle(dl).borderTopStyle,
        dt: getComputedStyle(document.querySelector("dt")!).color,
        dd: getComputedStyle(document.querySelector("dd")!).color,
        canvasText,
      };
    });
    expect(r.border).toBe("1px");
    expect(r.style).toBe("solid");
    expect(r.dt).toBe(r.canvasText);
    expect(r.dd).toBe(r.canvasText);
  });

  test("reduced motion [visual]: the list has no transition or animation of its own", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, {
      slug: SLUG,
      stateId: "inline-comfortable",
      width: 1280,
    });
    const t = await page.evaluate(() => {
      const els = document.querySelectorAll(
        '[data-slot="description-list"], [data-slot="description-list-item"], dt, dd',
      );
      return [...els].every((e) => {
        const s = getComputedStyle(e);
        return s.transitionDuration === "0s" && s.animationName === "none";
      });
    });
    expect(t).toBe(true);
  });

  test("DSC-01 keyboard [keyboard]: the only tab stops are the shortened value and the copy control", async ({
    page,
  }) => {
    await openState(page, {
      slug: SLUG,
      stateId: "inline-comfortable",
      width: 1280,
    });
    const stops: string[] = [];
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    for (let i = 0; i < 4; i += 1) {
      await page.keyboard.press("Tab");
      stops.push(
        await page.evaluate(
          () =>
            document.activeElement?.getAttribute("aria-label") ??
            document.activeElement?.textContent ??
            "",
        ),
      );
    }
    expect(stops[0]).toBe("sha256:9f2c41…e41a");
    expect(stops[1]).toBe("Copy digest");
  });
});
