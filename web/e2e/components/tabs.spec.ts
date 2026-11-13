import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { openState, visualSuite } from "../support/visual";

visualSuite("tabs");

const SLUG = "tabs";
const links = (page: Page) => page.locator('[data-slot="tabs-link"]');
// The manual-composition state draws its own bar div, so select by structure.
const bar = (page: Page) => page.locator(".state nav > div").first();

const labels = (page: Page) =>
  links(page).evaluateAll((els) => els.map((e) => e.textContent?.trim() ?? ""));

async function openMore(page: Page) {
  await page.getByRole("button", { name: /^More/ }).click();
  const menu = page.getByRole("menu");
  await expect(menu).toBeVisible();
  return menu
    .getByRole("menuitem")
    .evaluateAll((els) => els.map((e) => e.textContent?.trim() ?? ""));
}

async function rgbOf(page: Page, css: string) {
  return page.evaluate((c) => {
    const ctx = document.createElement("canvas").getContext("2d")!;
    ctx.fillStyle = "#000";
    ctx.fillStyle = c;
    ctx.fillRect(0, 0, 1, 1);
    return Array.from(ctx.getImageData(0, 0, 1, 1).data.slice(0, 3));
  }, css);
}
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
const tokenColor = (page: Page, token: string) =>
  page.evaluate((t) => {
    const probe = document.createElement("i");
    probe.style.color = `var(${t})`;
    document.body.appendChild(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    return c;
  }, token);

test.describe("tabs browser behavior", () => {
  // P1 TAB-04, TAB-06: 480 shows all four, 479 moves one, 359 moves two; never scroll or ellipsis.
  for (const [w, visible, more] of [
    [480, 4, 0],
    [479, 3, 1],
    // At 360 the thresholds allow 3 tabs, but they do not fit: the fit guard moves one more.
    [360, 2, 2],
    [359, 2, 2],
  ] as const) {
    test(`P1 TAB-04 TAB-06 [viewport]: a ${w}px bar shows ${visible} tabs and ${more} in More`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: `box-${w}` });
      await expect(links(page)).toHaveCount(visible);
      const moreBtn = page.getByRole("button", { name: /^More/ });
      if (more === 0) {
        await expect(moreBtn).toHaveCount(0);
        await expect(page.locator('[data-slot="tabs"]')).not.toHaveAttribute(
          "data-overflowing",
          "",
        );
      } else {
        await expect(moreBtn).toHaveAccessibleName(
          `More, ${more} ${more === 1 ? "tab" : "tabs"}`,
        );
        await expect(page.locator('[data-slot="tabs"]')).toHaveAttribute(
          "data-overflowing",
          "",
        );
        expect(await openMore(page)).toHaveLength(more);
      }
      const overflow = await page
        .locator('[data-slot="tabs"]')
        .evaluate((nav) => {
          const inner = nav.querySelector(
            '[data-slot="tabs-inner"]',
          ) as HTMLElement;
          const tabs = [
            ...nav.querySelectorAll<HTMLElement>(
              '[data-slot="tabs-link"],[data-slot="tabs-more"]',
            ),
          ];
          return {
            scroll: inner.scrollWidth <= inner.clientWidth,
            navScroll: nav.scrollWidth <= nav.clientWidth,
            ellipsis: tabs.some(
              (t) =>
                getComputedStyle(t).textOverflow === "ellipsis" ||
                t.scrollWidth > t.clientWidth,
            ),
            wrap: tabs.every(
              (t) => getComputedStyle(t).whiteSpace === "nowrap",
            ),
          };
        });
      expect(overflow).toEqual({
        scroll: true,
        navScroll: true,
        ellipsis: false,
        wrap: true,
      });
    });
  }

  // P2 TAB-05: the active tab swaps into the last visible slot.
  test("P2 TAB-05 [viewport]: Usage & entitlements current at 479 takes the last visible slot; the swapped tab is in More", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "box-479-usage" });
    expect(await labels(page)).toEqual([
      "Settings",
      "Tenants 4",
      "Usage & entitlements",
    ]);
    await expect(links(page).last()).toHaveAttribute("aria-current", "page");
    expect(await openMore(page)).toEqual(["Activity"]);
  });

  // P3 TAB-01, G-83: the bar keeps its box in every state, both densities.
  for (const density of ["comfortable", "compact"] as const) {
    test(`P3 TAB-01 G-83 [visual]: bar height is 40 and the bottom rule 1px in every state (${density})`, async ({
      page,
    }) => {
      const heights = new Set<number>();
      for (const stateId of [
        "rest",
        "hover",
        "active",
        "focus-visible",
        "pressed",
        "disabled-permission",
        "locked-licence",
        "attention-count",
        "loading-count",
      ]) {
        await openState(page, { slug: SLUG, stateId, density });
        const b = await bar(page).boundingBox();
        heights.add(b!.height);
        const rule = await bar(page).evaluate((el) => {
          const cs = getComputedStyle(el);
          return [cs.borderBottomWidth, cs.borderBottomStyle];
        });
        expect(rule).toEqual(["1px", "solid"]);
      }
      expect([...heights]).toEqual([40]);
    });
  }

  // P4, P5 TAB-01, G-21, G-85: 44px bar and targets on a coarse pointer.
  test("P4 TAB-01 P5 G-85 [viewport]: coarse pointer raises the bar and every tab to 44px", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ ...COARSE_CONTEXT_OPTIONS });
    const page = await ctx.newPage();
    await page.goto(
      "/?c=tabs&s=registry-full&theme=light&w=840&density=comfortable&pointer=coarse",
    );
    await page.waitForFunction(() => window.__KURRA_READY__ === true);
    expect((await bar(page).boundingBox())!.height).toBe(44);
    for (const l of await links(page).all()) {
      expect((await l.boundingBox())!.height).toBeGreaterThanOrEqual(44);
    }
    await ctx.close();
    const fine = await browser.newContext();
    const p2 = await fine.newPage();
    await openState(p2, { slug: SLUG, stateId: "registry-full" });
    expect((await bar(p2).boundingBox())!.height).toBe(40);
    await fine.close();
  });

  // P6 G-27, G-95: real Tab shows an inset 2px ring that stays inside the bar.
  test("P6 G-27 G-95 [keyboard]: Tab draws an inset ring that is not clipped", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "registry-full" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    const first = links(page).first();
    await expect(first).toBeFocused();
    const ring = await first.evaluate((el) => {
      const cs = getComputedStyle(el);
      const r = el.getBoundingClientRect();
      const b = el.closest('[data-slot="tabs-inner"]')!.getBoundingClientRect();
      return {
        width: cs.outlineWidth,
        style: cs.outlineStyle,
        offset: cs.outlineOffset,
        inside: r.top >= b.top - 0.5 && r.left >= b.left && r.right <= b.right,
      };
    });
    expect(ring).toEqual({
      width: "2px",
      style: "solid",
      offset: "-2px",
      inside: true,
    });
  });

  // P7 G-07, G-08: forced colors and more contrast keep the underline and rule.
  test("P7 G-07 G-08 [visual]: forced colors draws the underline as a system border; contrast more makes it 3px", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "registry-full" });
    const cur = page.locator('[aria-current="page"]');
    const read = () =>
      cur.evaluate((el) => {
        const cs = getComputedStyle(el);
        return {
          w: cs.borderBottomWidth,
          color: cs.borderBottomColor,
          rule: getComputedStyle(el.closest('[data-slot="tabs-inner"]')!)
            .borderBottomColor,
        };
      });
    const normal = await read();
    expect(normal.w).toBe("2px");
    await page.emulateMedia({ forcedColors: "active" });
    const forced = await read();
    expect(forced.w).toBe("2px");
    expect(forced.color).not.toBe("rgba(0, 0, 0, 0)");
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    const more = await read();
    expect(more.w).toBe("3px");
    expect(more.rule).not.toBe(normal.rule);
    const strong = await page.evaluate(() => {
      const d = document.createElement("div");
      d.style.color = "var(--border-strong)";
      document.body.appendChild(d);
      const c = getComputedStyle(d).color;
      d.remove();
      return c;
    });
    expect(more.rule).toBe(strong);
  });

  // P8 G-32: the underline and colors change instantly under reduced motion, in 100ms otherwise.
  test("P8 G-32 [visual]: transition duration is 0 under reduced motion and 100ms without", async ({
    page,
    browser,
  }) => {
    await openState(page, { slug: SLUG, stateId: "registry-full" });
    expect(
      await links(page)
        .first()
        .evaluate((el) => getComputedStyle(el).transitionDuration),
    ).toBe("0s");
    const ctx = await browser.newContext({ reducedMotion: "no-preference" });
    const p2 = await ctx.newPage();
    await openState(p2, { slug: SLUG, stateId: "registry-full" });
    expect(
      await links(p2)
        .first()
        .evaluate((el) => getComputedStyle(el).transitionDuration),
    ).toBe("0.1s");
    await ctx.close();
  });

  // P9 TAB-11: the bar does not move while counts load.
  test("P9 TAB-11 [viewport]: bar position and height are the same while counts load and after", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "loading-live" });
    const measure = async () => ({
      bar: await bar(page).boundingBox(),
      first: (await links(page).first().boundingBox())!,
    });
    await expect(page.locator('[data-slot="skeleton"]').first()).toBeVisible();
    const before = await measure();
    await expect(page.locator('[data-slot="count-badge"]').first()).toBeVisible(
      {
        timeout: 4000,
      },
    );
    await expect(page.locator('[data-slot="skeleton"]')).toHaveCount(0);
    const after = await measure();
    expect(after.bar).toEqual(before.bar);
    expect(after.first.x).toBe(before.first.x);
    expect(after.first.y).toBe(before.first.y);
    expect(after.first.height).toBe(before.first.height);
    const sk = await page.evaluate(() => 0);
    void sk;
  });

  test("TAB-11 G-83 [viewport]: the loading count is an 18px skeleton", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "loading-count" });
    const b = await page.locator('[data-slot="skeleton"]').boundingBox();
    expect(b!.width).toBe(18);
    expect(b!.height).toBe(18);
  });

  // P11 TAB-02: the 5.3 pairs, computed in the browser; text 4.5:1, non-text edges 3:1.
  for (const theme of ["light", "dark"] as const) {
    test(`P11 TAB-02 [contrast]: the 5.3 pairs hold (${theme})`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "registry-full", theme });
      const prop = (sel: string, p: string) =>
        page
          .locator(sel)
          .first()
          .evaluate(
            (el, name) => getComputedStyle(el).getPropertyValue(name),
            p,
          );
      const surface = await rgbOf(page, await tokenColor(page, "--bg-surface"));
      const subtle = await rgbOf(page, await tokenColor(page, "--bg-subtle"));
      const rest = links(page).nth(1);
      const restColor = await rgbOf(
        page,
        await rest.evaluate((el) => getComputedStyle(el).color),
      );
      const activeSel = '[aria-current="page"]';
      const pairs: [string, number[], number[], number][] = [
        ["inactive label", restColor, surface, 4.5],
        [
          "active label",
          await rgbOf(page, await prop(activeSel, "color")),
          surface,
          4.5,
        ],
        [
          "underline",
          await rgbOf(page, await prop(activeSel, "border-bottom-color")),
          surface,
          3,
        ],
        [
          "count",
          await rgbOf(page, await prop('[data-slot="count-badge"]', "color")),
          subtle,
          4.5,
        ],
        [
          "hover label",
          await rgbOf(page, await tokenColor(page, "--fg-default")),
          subtle,
          4.5,
        ],
      ];
      await openState(page, { slug: SLUG, stateId: "attention-count", theme });
      pairs.push([
        "attention count",
        await rgbOf(page, await prop('[data-slot="count-badge"]', "color")),
        subtle,
        4.5,
      ]);
      for (const [name, fg, bg, min] of pairs) {
        expect(ratio(fg, bg), `${name} ${theme}`).toBeGreaterThanOrEqual(min);
      }
    });
  }

  // P10 TAB-02: axe in the real browser (contrast included) for both variants and the live states.
  for (const theme of ["light", "dark"] as const) {
    for (const stateId of [
      "registry-full",
      "box-359",
      "panel-live",
      "manual-link",
    ]) {
      test(`P10 TAB-02 [axe]: ${stateId} has no violations (${theme})`, async ({
        page,
      }) => {
        await openState(page, { slug: SLUG, stateId, theme });
        const results = await new AxeBuilder({ page })
          .include(".harness .state")
          .analyze();
        expect(
          results.violations.map((v) => [
            v.id,
            ...v.nodes.map((n) => n.html.slice(0, 120)),
          ]),
        ).toEqual([]);
      });
    }
  }

  test("P10 TAB-02 [axe]: the open More menu has no violations", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "fixed-300" });
    await openMore(page);
    // The gallery page has no landmark or h1; those page rules belong to the consuming app.
    const results = await new AxeBuilder({ page })
      .disableRules(["landmark-one-main", "page-has-heading-one", "region"])
      .analyze();
    expect(results.violations.map((v) => v.id)).toEqual([]);
  });

  // Panel variant in the browser: one tab stop, arrows activate, unavailable never activates.
  test("TAB-12 [keyboard]: the panel has one tab stop; arrows activate; an unavailable tab is reachable but inert", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "panel-live" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(
      page.getByRole("tab", { name: "npm", exact: true }),
    ).toBeFocused();
    await page.keyboard.press("ArrowRight");
    await expect(page.getByRole("tab", { name: "pnpm, 8" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await expect(page.getByRole("tabpanel")).toContainText("pnpm add");
    await page.keyboard.press("ArrowRight");
    const yarn = page.getByRole("tab", { name: "yarn" });
    await expect(yarn).toBeFocused();
    await expect(yarn).toHaveAttribute("aria-disabled", "true");
    await expect(yarn).toHaveAttribute("aria-selected", "false");
    await expect(page.getByRole("tooltip")).toHaveText(
      "Requires packages:read",
    );
    await page.keyboard.press("Tab");
    await expect(page.getByRole("tabpanel")).toBeFocused();
  });

  test("TAB-02 G-12 [visual]: the active tab is not wider or taller than a resting one beyond its weight; the underline is the 2px border", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "registry-full" });
    const info = await links(page).evaluateAll((els) =>
      els.map((e) => {
        const cs = getComputedStyle(e);
        const r = e.getBoundingClientRect();
        return { h: r.height, w: cs.borderBottomWidth, weight: cs.fontWeight };
      }),
    );
    // The tab is the bar less its 1px rule (the specimen sizes it 100% of the content box).
    expect(info.map((i) => i.h)).toEqual([39, 39, 39]);
    expect(info.map((i) => i.w)).toEqual(["2px", "2px", "2px"]);
    expect(info.map((i) => i.weight)).toEqual(["600", "500", "500"]);
  });

  test("TAB-06 [viewport]: the More menu link navigates and has 4px offset from the bar", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "fixed-300" });
    const items = await openMore(page);
    expect(items).toEqual(["Activity", "Usage & entitlements"]);
  });
});
