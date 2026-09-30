import { visualSuite } from "../support/visual";

visualSuite("anchor-nav");

import { expect, test, type Page } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

import { openState } from "../support/visual";

// vp is the stage content box: width minus 32. 992 gives 960, 991 gives 959.
const WIDE = 992;
const NARROW = 991;

const rect = (page: Page, sel: string) =>
  page
    .locator(sel)
    .first()
    .evaluate((el) => {
      const r = el.getBoundingClientRect();
      return { x: r.x, y: r.y, w: r.width, h: r.height, b: r.bottom };
    });

const NAV = '[data-slot="anchor-nav"]';
const link = (page: Page, name: string) =>
  page.getByRole("link", { name, exact: true });

async function topbar(page: Page) {
  return page.evaluate(
    () =>
      parseFloat(
        getComputedStyle(document.documentElement).getPropertyValue(
          "--topbar-h",
        ),
      ) || 0,
  );
}

test.describe("anchor-nav browser behavior", () => {
  test("ANC-06 P1 [viewport]: 960 is a sticky 200px list, 959 a closed disclosure that is not sticky", async ({
    page,
  }) => {
    await openState(page, { slug: "anchor-nav", stateId: "page", width: WIDE });
    await expect(page.locator(NAV)).toHaveAttribute("data-form", "wide");
    expect((await rect(page, NAV)).w).toBe(200);
    expect(
      await page.locator(NAV).evaluate((e) => getComputedStyle(e).position),
    ).toBe("sticky");
    await expect(
      page.getByRole("button", { name: "On this page" }),
    ).toHaveCount(0);
    expect(
      await page.evaluate(
        () =>
          document.documentElement.scrollWidth <=
          document.documentElement.clientWidth,
      ),
    ).toBe(true);

    await openState(page, {
      slug: "anchor-nav",
      stateId: "page",
      width: NARROW,
    });
    await expect(page.locator(NAV)).toHaveAttribute("data-form", "narrow");
    const trigger = page.getByRole("button", { name: "On this page" });
    await expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(
      await page.locator(NAV).evaluate((e) => getComputedStyle(e).position),
    ).not.toBe("sticky");
    await expect(page.getByRole("link", { name: "Caching" })).toHaveCount(0);
    // At the top of the content, above the first section.
    const nav = await rect(page, NAV);
    const first = await rect(page, "#connection");
    expect(nav.b).toBeLessThanOrEqual(first.y);
    expect(
      await page.evaluate(
        () =>
          document.documentElement.scrollWidth <=
          document.documentElement.clientWidth,
      ),
    ).toBe(true);
  });

  test("ANC-06 [viewport]: the narrow form never paints wide first (no layout shift)", async ({
    page,
  }) => {
    await page.addInitScript(() => {
      (window as unknown as { __cls: number }).__cls = 0;
      new PerformanceObserver((list) => {
        for (const e of list.getEntries() as unknown as {
          value: number;
          hadRecentInput: boolean;
        }[])
          if (!e.hadRecentInput)
            (window as unknown as { __cls: number }).__cls += e.value;
      }).observe({ type: "layout-shift", buffered: true });
    });
    await openState(page, {
      slug: "anchor-nav",
      stateId: "page",
      width: NARROW,
    });
    await page.waitForTimeout(300);
    expect(
      await page.evaluate(() => (window as unknown as { __cls: number }).__cls),
    ).toBeLessThan(0.01);
  });

  test("ANC-04 P2 [viewport]: an activated heading sits below the top bar plus 16px, and the list never exceeds the viewport", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1366, height: 600 });
    await openState(page, { slug: "anchor-nav", stateId: "page", width: 1280 });
    await link(page, "Caching").click();
    await expect
      .poll(() => page.evaluate(() => window.scrollY))
      .toBeGreaterThan(100);
    await expect(page.locator("#caching")).toBeFocused();
    const min = (await topbar(page)) + 16;
    await expect
      .poll(async () => Math.round((await rect(page, "#caching")).y))
      .toBeGreaterThanOrEqual(min);
    expect((await rect(page, "#caching")).y).toBeLessThan(min + 4);
    const nav = await rect(page, NAV);
    expect(nav.b).toBeLessThanOrEqual(600);
    const scroll = await page
      .locator('[data-slot="anchor-nav-scroll"]')
      .evaluate((e) => getComputedStyle(e).overflowY);
    expect(scroll).toBe("auto");
    // The cap: taller content scrolls inside instead of growing the list.
    const cap = await page
      .locator(NAV)
      .evaluate((e) => getComputedStyle(e).maxHeight);
    expect(parseFloat(cap)).toBeCloseTo(600 - min + 16 - 32, 0);
  });

  test("ANC-04 P4 [viewport]: the current link follows a real scroll", async ({
    page,
  }) => {
    await openState(page, { slug: "anchor-nav", stateId: "page", width: WIDE });
    const top = await topbar(page);
    const current = () =>
      page.locator('[data-slot="anchor-nav-link"][aria-current="location"]');
    await expect(current()).toHaveText("Connection");
    for (const [id, name] of [
      ["credentials", "Credentials"],
      ["caching", "Caching"],
      ["delete-upstream", "Delete upstream"],
      ["connection", "Connection"],
    ] as const) {
      await page.evaluate(
        ([sel, offset]) => {
          const el = document.querySelector(sel as string) as HTMLElement;
          window.scrollTo(
            0,
            window.scrollY +
              el.getBoundingClientRect().top -
              (offset as number) +
              4,
          );
        },
        [`#${id}`, top + 16] as const,
      );
      await expect(current()).toHaveText(name);
      await expect(current()).toHaveCount(1);
    }
  });

  test("ANC-08 P8 [visual]: reduced motion jumps instantly and the rule does not transition", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ reducedMotion: "reduce" });
    const page = await ctx.newPage();
    await openState(page, { slug: "anchor-nav", stateId: "page", width: WIDE });
    await link(page, "Delete upstream").click();
    const min = (await topbar(page)) + 16;
    // No wait for a smooth scroll: the position is already final on the next frame.
    await page.evaluate(
      () => new Promise((r) => requestAnimationFrame(() => r(null))),
    );
    const y = (await rect(page, "#delete-upstream")).y;
    expect(y).toBeGreaterThanOrEqual(min - 1);
    expect(y).toBeLessThan(min + 4 + 700);
    const dur = await link(page, "Caching").evaluate(
      (e) => getComputedStyle(e).transitionDuration,
    );
    expect(dur.split(",").every((d) => parseFloat(d) === 0)).toBe(true);
    await ctx.close();
  });

  test("G-21 P5 [viewport]: coarse pointer links are 44px", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await openState(page, { slug: "anchor-nav", stateId: "page", width: WIDE });
    for (const name of ["Connection", "Caching"])
      expect((await link(page, name).boundingBox())?.height).toBe(44);
    await ctx.close();
    const fine = await (await browser.newContext()).newPage();
    await openState(fine, { slug: "anchor-nav", stateId: "page", width: WIDE });
    expect((await link(fine, "Caching").boundingBox())?.height).toBe(28);
    await fine.close();
  });

  test("G-27 G-95 P6 [keyboard]: real Tab shows a 2px brand ring that the list does not clip", async ({
    page,
  }) => {
    await openState(page, { slug: "anchor-nav", stateId: "page", width: WIDE });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    const target = link(page, "Connection");
    for (
      let i = 0;
      i < 10 && !(await target.evaluate((e) => e === document.activeElement));
      i++
    )
      await page.keyboard.press("Tab");
    await expect(target).toBeFocused();
    const style = await target.evaluate((e) => {
      const s = getComputedStyle(e);
      return {
        w: s.outlineWidth,
        style: s.outlineStyle,
        offset: s.outlineOffset,
      };
    });
    expect(style).toEqual({ w: "2px", style: "solid", offset: "0px" });
    const l = await target.boundingBox();
    const box = await page
      .locator('[data-slot="anchor-nav-scroll"]')
      .boundingBox();
    expect(l && box && l.x - 2 >= box.x && l.y - 2 >= box.y).toBe(true);
    expect(l && box && l.x + l.width + 2 <= box.x + box.width).toBe(true);
  });

  test("G-83 P3 [visual]: the link box is identical current or not, wide list at rest", async ({
    page,
  }) => {
    await openState(page, { slug: "anchor-nav", stateId: "page", width: WIDE });
    const a = await link(page, "Connection").boundingBox();
    const b = await link(page, "Credentials").boundingBox();
    expect(a?.height).toBe(b?.height);
    expect(a?.width).toBe(b?.width);
    expect(a?.x).toBe(b?.x);
  });

  test("G-08 P7 [visual]: forced colors keep a border-based current rule; contrast more makes it 3px without moving the text", async ({
    browser,
  }) => {
    const forced = await (
      await browser.newContext({ forcedColors: "active" })
    ).newPage();
    await openState(forced, {
      slug: "anchor-nav",
      stateId: "page",
      width: WIDE,
    });
    const cur = forced.locator('[aria-current="location"]');
    const f = await cur.evaluate((e) => {
      const s = getComputedStyle(e);
      return { w: s.borderLeftWidth, c: s.borderLeftColor, fw: s.fontWeight };
    });
    expect(f.w).toBe("2px");
    expect(f.fw).toBe("600");
    const rest = await link(forced, "Caching").evaluate(
      (e) => getComputedStyle(e).borderLeftColor,
    );
    expect(f.c).not.toBe(rest);

    const more = await (await browser.newContext()).newPage();
    await openState(more, { slug: "anchor-nav", stateId: "page", width: WIDE });
    const before = await more
      .locator('[aria-current="location"] ')
      .evaluate((e) => e.getBoundingClientRect().width);
    const textBefore = await more
      .locator('[aria-current="location"]')
      .evaluate((e) => {
        const r = document.createRange();
        r.selectNodeContents(e);
        return r.getBoundingClientRect().x;
      });
    await more.emulateMedia({ contrast: "more" });
    const after = await more
      .locator('[aria-current="location"]')
      .evaluate((e) => ({
        w: getComputedStyle(e).borderLeftWidth,
        width: e.getBoundingClientRect().width,
        x: (() => {
          const r = document.createRange();
          r.selectNodeContents(e);
          return r.getBoundingClientRect().x;
        })(),
      }));
    expect(after.w).toBe("3px");
    expect(after.width).toBe(before);
    expect(after.x).toBe(textBefore);
  });

  for (const theme of ["light", "dark"] as const) {
    for (const [name, width] of [
      ["wide", WIDE],
      ["narrow", NARROW],
    ] as const) {
      test(`ANC-02 P9 [axe] ${theme} ${name}: zero violations on the page`, async ({
        page,
      }) => {
        await openState(page, {
          slug: "anchor-nav",
          stateId: "page",
          width,
          theme,
        });
        if (name === "narrow")
          await page.getByRole("button", { name: "On this page" }).click();
        const results = await new AxeBuilder({ page })
          .include(".harness .state")
          .analyze();
        expect(results.violations.map((v) => v.id)).toEqual([]);
      });
    }

    test(`ANC-02 P10 [contrast] ${theme}: link, current and label pairs meet the contract`, async ({
      page,
    }) => {
      await openState(page, {
        slug: "anchor-nav",
        stateId: "page",
        width: WIDE,
        theme,
      });
      const ratios = await page.evaluate(() => {
        const px = (css: string) => {
          const c = document.createElement("canvas");
          c.width = c.height = 1;
          const g = c.getContext("2d")!;
          g.fillStyle = css;
          g.fillRect(0, 0, 1, 1);
          return [...g.getImageData(0, 0, 1, 1).data].slice(0, 3);
        };
        const lum = ([r, g, b]: number[]) => {
          const f = (v: number) => {
            const s = v / 255;
            return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
          };
          return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
        };
        const ratio = (a: string, b: string) => {
          const [x, y] = [lum(px(a)), lum(px(b))];
          return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
        };
        const bg = getComputedStyle(document.body).backgroundColor;
        const col = (sel: string) =>
          getComputedStyle(document.querySelector(sel)!).color;
        const brand = getComputedStyle(
          document.querySelector('[aria-current="location"]')!,
        ).borderLeftColor;
        return {
          link: ratio(
            col('[data-slot="anchor-nav-link"]:not([aria-current])'),
            bg,
          ),
          current: ratio(col('[aria-current="location"]'), bg),
          label: ratio(col('[data-slot="anchor-nav-label"]'), bg),
          rule: ratio(brand, bg),
        };
      });
      expect(ratios.link).toBeGreaterThanOrEqual(4.5);
      expect(ratios.current).toBeGreaterThanOrEqual(4.5);
      expect(ratios.label).toBeGreaterThanOrEqual(4.5);
      expect(ratios.rule).toBeGreaterThanOrEqual(3);
    });
  }

  test("ANC-06 [viewport]: a link in the open disclosure jumps to its section and closes it", async ({
    page,
  }) => {
    await openState(page, {
      slug: "anchor-nav",
      stateId: "page-narrow",
      width: 360,
    });
    const trigger = page.getByRole("button", { name: "On this page" });
    await trigger.click();
    await expect(trigger).toHaveAttribute("aria-expanded", "true");
    await link(page, "Credentials").click();
    await expect(trigger).toHaveAttribute("aria-expanded", "false");
    await expect(page.locator("#credentials")).toBeFocused();
    expect(await page.evaluate(() => location.hash)).toBe("#credentials");
    await trigger.click();
    await page.keyboard.press("Escape");
    await expect(trigger).toHaveAttribute("aria-expanded", "false");
    await expect(trigger).toBeFocused();
  });

  test("CC-43 [viewport]: loading skeleton links keep the final link box", async ({
    page,
  }) => {
    await openState(page, {
      slug: "anchor-nav",
      stateId: "loading",
      width: 1280,
    });
    const sk = page.locator('[data-slot="anchor-nav-skeleton"]');
    await expect(sk).toHaveCount(4);
    expect((await sk.first().boundingBox())?.height).toBe(28);
    await expect(page.locator(NAV)).toHaveAttribute("aria-busy", "true");
  });
});
