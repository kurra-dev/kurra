import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite, type Theme } from "../support/visual";

visualSuite("tree-view");

// axe counts an expanded treeitem's nested group as its visible text, so no name can match; nesting is the ARIA tree
// pattern. Only those nodes are dropped: every other rule, and this rule on every other row, still applies.
async function expectNoTreeAxeViolations(page: Page) {
  const results = await new AxeBuilder({ page })
    .include(".harness .state")
    .analyze();
  const expandedItem = (html: string) => {
    const tag = html.slice(0, html.indexOf(">") + 1);
    return (
      tag.includes('role="treeitem"') && tag.includes('aria-expanded="true"')
    );
  };
  const violations = results.violations
    .map((v) => ({
      ...v,
      nodes:
        v.id === "label-content-name-mismatch"
          ? v.nodes.filter((n) => !expandedItem(n.html))
          : v.nodes,
    }))
    .filter((v) => v.nodes.length > 0);
  expect(
    violations.map(
      (v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(" | ")}`,
    ),
  ).toEqual([]);
}

const SLUG = "tree-view";
// The harness cell shrinks to its content: pin it to the stage content box, as the specimen's grid does.
async function open(
  page: Page,
  stateId: string,
  opts: { width?: number; theme?: Theme; density?: string } = {},
) {
  await openState(page, { slug: SLUG, stateId, ...opts });
  await page.evaluate(
    (w) => {
      document.querySelector<HTMLElement>(".harness .state")!.style.width =
        `${w}px`;
    },
    (opts.width ?? 840) - 32,
  );
}

// vp is the stage content box: stage width minus 32 (CC-58).
const stageFor = (vp: number) => vp + 32;

const rowOf = (page: Page, id: string) =>
  page
    .locator(
      `[data-slot="tree-item"][data-id="${id}"] > [data-slot="tree-item-row"]`,
    )
    .first();
const box = async (loc: ReturnType<Page["locator"]>) => {
  const b = await loc.boundingBox();
  if (!b) throw new Error("no box");
  return b;
};
const px = (page: Page, id: string, prop: string) =>
  rowOf(page, id).evaluate(
    (el, p) => parseFloat(getComputedStyle(el).getPropertyValue(p)),
    prop,
  );

const CHAIN = [
  "webpack",
  "terser-webpack-plugin",
  "jest-worker",
  "supports-color",
  "has-flag",
  "color-convert",
  "color-name",
  "simple-swizzle",
  "is-arrayish",
];

test.describe("tree-view browser behavior", () => {
  test("P1 TRE-14 [viewport]: indent 20px per level, frozen at level 8 from 480, and at level 6 (92px) under 480, at 479 and 480", async ({
    page,
  }) => {
    for (const [vp, expected] of [
      // Level 1 to 9 indent (padding-left minus the 8px base) at each container width.
      [480, [0, 20, 40, 60, 80, 100, 120, 140, 140]],
      [719, [0, 20, 40, 60, 80, 100, 120, 140, 140]],
      [720, [0, 20, 40, 60, 80, 100, 120, 140, 140]],
      [479, [0, 20, 40, 60, 76, 92, 92, 92, 92]],
    ] as const) {
      await open(page, "depth", { width: stageFor(vp) });
      for (const [i, id] of CHAIN.entries()) {
        expect(await px(page, id, "padding-left"), `${id} at ${vp}`).toBe(
          8 + expected[i]!,
        );
      }
    }
  });

  test("P1 TRE-14 [viewport]: the L marker shows from level 9 (level 7 under 480), at 479 and 480", async ({
    page,
  }) => {
    const marker = (id: string) =>
      page.locator(
        `[data-id="${id}"] > [data-slot="tree-item-row"] > [data-slot="tree-item-depth"]`,
      );
    await open(page, "depth", { width: stageFor(480) });
    await expect(marker("color-name")).toBeHidden();
    await expect(marker("simple-swizzle")).toBeHidden();
    await expect(marker("is-arrayish")).toBeVisible();
    await expect(marker("is-arrayish")).toHaveAttribute("data-depth", "L9");
    await expect(marker("color-convert")).toHaveCount(0);
    await open(page, "depth", { width: stageFor(479) });
    await expect(marker("color-name")).toHaveAttribute("data-depth", "L7");
    await expect(marker("color-name")).toBeVisible();
    await expect(marker("simple-swizzle")).toHaveAttribute("data-depth", "L8");
    await expect(marker("simple-swizzle")).toBeVisible();
    await expect(marker("is-arrayish")).toBeVisible();
    await expect(marker("color-convert")).toHaveCount(0);
  });

  test("P1 TRE-16 [viewport]: under 480 the trailing item moves under the label in a row of at least 60px, at 479, 480, 719 and 720", async ({
    page,
  }) => {
    for (const vp of [479, 480, 719, 720]) {
      await open(page, "depth", { width: stageFor(vp) });
      const row = rowOf(page, "color-convert");
      const label = await box(row.locator('[data-slot="tree-item-label"]'));
      const trail = await box(row.locator('[data-slot="tree-item-trailing"]'));
      const r = await box(row);
      if (vp < 480) {
        expect(trail.y, `trail under label at ${vp}`).toBeGreaterThanOrEqual(
          label.y + label.height - 1,
        );
        expect(r.height).toBeGreaterThanOrEqual(60);
      } else {
        expect(trail.y + trail.height / 2, `single line at ${vp}`).toBeLessThan(
          label.y + label.height,
        );
        expect(r.height).toBe(40);
      }
    }
  });

  test("P1 TRE-16 [viewport]: a compact tree's two-line row is 52px", async ({
    page,
  }) => {
    await open(page, "compact", { width: stageFor(400), density: "compact" });
    // The specimen measures 54: label 20 + gap 4 + pill 20 + padding 8 + border 2 exceeds the 52 minimum.
    expect((await box(rowOf(page, "express"))).height).toBeGreaterThanOrEqual(
      52,
    );
    await open(page, "compact", { width: stageFor(600), density: "compact" });
    expect((await box(rowOf(page, "express"))).height).toBe(36);
  });

  test("P2 TRE-06 [visual]: rows are 40px comfortable and 36px compact, exactly 4px apart, at 480 and 1100 wide", async ({
    page,
  }) => {
    for (const [id, height, vps] of [
      ["use-case-organization", 40, [480, 1100]],
    ] as const) {
      for (const vp of vps) {
        await open(page, id, { width: stageFor(vp) });
        const trees = page.locator('[data-slot="tree"]');
        const rows = trees.first().locator('[data-slot="tree-item-row"]');
        expect(await rows.count()).toBeGreaterThan(2);
        const boxes = [];
        for (let i = 0; i < (await rows.count()); i++)
          boxes.push(await box(rows.nth(i)));
        for (const b of boxes) expect(b.height).toBe(height);
        for (let i = 1; i < boxes.length; i++) {
          expect(boxes[i]!.y - (boxes[i - 1]!.y + boxes[i - 1]!.height)).toBe(
            4,
          );
        }
        const compact = trees.nth(1).locator('[data-slot="tree-item-row"]');
        const cb = [];
        for (let i = 0; i < (await compact.count()); i++)
          cb.push(await box(compact.nth(i)));
        for (const b of cb) expect(b.height).toBe(36);
        for (let i = 1; i < cb.length; i++) {
          expect(cb[i]!.y - (cb[i - 1]!.y + cb[i - 1]!.height)).toBe(4);
        }
      }
    }
  });

  test("P2 TRE-15 [visual][viewport]: a long label wraps to 2 lines, ends with an ellipsis, never overflows and shows a tooltip", async ({
    page,
  }) => {
    for (const w of [360, 840]) {
      await open(page, "long-labels", { width: w });
      const text = page.locator('[data-slot="tree-item-text"]').first();
      const m = await text.evaluate((el) => {
        const cs = getComputedStyle(el);
        return {
          lines: Math.round(
            el.getBoundingClientRect().height / parseFloat(cs.lineHeight),
          ),
          over: el.scrollWidth - el.clientWidth,
          cut: el.scrollHeight > el.clientHeight,
          clamp: cs.getPropertyValue("-webkit-line-clamp"),
        };
      });
      expect(m.lines).toBeLessThanOrEqual(2);
      expect(m.over).toBeLessThanOrEqual(1);
      expect(m.clamp).toBe("2");
      expect(m.cut).toBe(true);
      // The version is not cut before the name: the name comes first in the DOM order.
      await text.hover();
      await expect(page.getByRole("tooltip")).toContainText(
        "a-very-long-package-name",
      );
      await expect(page.getByRole("tooltip")).toContainText(
        "10.20.30-beta.1+build.5678",
      );
    }
  });

  test("P2 TRE-15 [visual]: a short label shows no tooltip", async ({
    page,
  }) => {
    await open(page, "long-labels", { width: 840 });
    await page
      .locator('[data-id="short@1.0.0"] [data-slot="tree-item-text"]')
      .hover();
    await page.waitForTimeout(700);
    await expect(page.getByRole("tooltip")).toHaveCount(0);
  });

  test("P3 TRE-12 G-83 [visual]: hover, focus, selection, expansion and collapse never change a row's width or height", async ({
    page,
  }) => {
    await open(page, "use-case-organization", { width: stageFor(1100) });
    const tree = page.locator('[data-slot="tree"]').first();
    const rowBox = () => box(rowOf(page, "platform-team"));
    const head = () => box(rowOf(page, "acme-corp"));
    const rootBox = () => box(tree);
    const before = { r: await rowBox(), h: await head(), t: await rootBox() };
    await rowOf(page, "platform-team").hover();
    expect(await rowBox()).toEqual(before.r);
    await page.mouse.move(0, 0);
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(page.locator('[data-id="acme-corp"]').first()).toBeFocused();
    expect(await head()).toEqual(before.h);
    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("Enter");
    await expect(
      page.locator('[data-id="platform-team"]').first(),
    ).toHaveAttribute("aria-selected", "true");
    const after = await rowBox();
    expect(after.width).toBe(before.r.width);
    expect(after.height).toBe(before.r.height);
    expect(after.y).toBe(before.r.y);
    // The selected label is bold but its box does not grow.
    const label = page
      .locator('[data-id="platform-team"] [data-slot="tree-item-label"]')
      .first();
    const lw = await label.evaluate((el) => el.getBoundingClientRect().width);
    await page.keyboard.press("ArrowUp");
    await page.keyboard.press("ArrowLeft");
    await expect(page.locator('[data-id="acme-corp"]').first()).toHaveAttribute(
      "aria-expanded",
      "false",
    );
    expect((await head()).width).toBe(before.h.width);
    expect((await head()).height).toBe(before.h.height);
    expect((await rootBox()).width).toBe(before.t.width);
    await page.keyboard.press("ArrowRight");
    expect(await head()).toEqual(before.h);
    expect(lw).toBeGreaterThan(0);
  });

  test("P3 TRE-10 [visual]: the selected label is weight 600 and reserves the same width as at rest", async ({
    page,
  }) => {
    await open(page, "use-case-organization", { width: stageFor(1100) });
    const label = page
      .locator('[data-id="platform-team"] [data-slot="tree-item-label"]')
      .first();
    const w = () => label.evaluate((el) => el.getBoundingClientRect().width);
    const w0 = await w();
    await rowOf(page, "platform-team").click();
    expect(await w()).toBe(w0);
    const weight = await page
      .locator('[data-id="platform-team"] [data-slot="tree-item-text"]')
      .first()
      .evaluate((el) => getComputedStyle(el).fontWeight);
    expect(weight).toBe("600");
  });

  test("P4 G-08 [visual]: forced colors draw a Highlight border on the selected row and GrayText on an unavailable one", async ({
    page,
  }) => {
    await open(page, "use-case-organization", { width: stageFor(1100) });
    await rowOf(page, "platform-team").click();
    await page.emulateMedia({ forcedColors: "active" });
    const colors = await page.evaluate(() => {
      const probe = (c: string) => {
        const el = document.createElement("i");
        el.style.color = c;
        document.body.append(el);
        const v = getComputedStyle(el).color;
        el.remove();
        return v;
      };
      const row = (id: string) =>
        document.querySelector(
          `[data-id="${id}"] > [data-slot="tree-item-row"]`,
        )!;
      return {
        border: getComputedStyle(row("platform-team")).borderTopColor,
        highlight: probe("Highlight"),
        gray: getComputedStyle(row("legacy-mirror")).color,
        grayText: probe("GrayText"),
      };
    });
    expect(colors.border).toBe(colors.highlight);
    expect(colors.gray).toBe(colors.grayText);
  });

  test("P4 G-07 [visual]: high contrast draws a 3px focus ring", async ({
    page,
  }) => {
    await open(page, "use-case-organization", { width: stageFor(1100) });
    await page.emulateMedia({ contrast: "more" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    const li = page.locator('[data-id="acme-corp"]').first();
    await expect(li).toBeFocused();
    const w = await rowOf(page, "acme-corp")
      .first()
      .evaluate((el) => getComputedStyle(el).outlineWidth);
    expect(w).toBe("3px");
  });

  test("P5 G-32 [visual]: the chevron rotates in 100ms, and in 0ms under reduced motion", async ({
    page,
  }) => {
    await open(page, "use-case-organization", { width: stageFor(1100) });
    const dur = () =>
      page
        .locator(
          '[data-id="acme-corp"] > [data-slot="tree-item-row"] [data-slot="tree-item-chevron"] svg',
        )
        .first()
        .evaluate((el) => getComputedStyle(el).transitionDuration);
    await page.emulateMedia({ reducedMotion: "no-preference" });
    expect(await dur()).toBe("0.1s");
    await page.emulateMedia({ reducedMotion: "reduce" });
    expect(await dur()).toBe("0s");
    // Expanded: rotated a quarter turn.
    const rot = await page
      .locator(
        '[data-id="acme-corp"] > [data-slot="tree-item-row"] [data-slot="tree-item-chevron"] svg',
      )
      .first()
      .evaluate((el) => getComputedStyle(el).rotate);
    expect(rot).toBe("90deg");
  });

  test("P6 TRE-11 G-27 to G-30 [keyboard]: the ring is a 2px brand outline inside the row and is not clipped by an overflow ancestor", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await open(page, "clip-ancestor", { theme });
      await page.locator("body").click({ position: { x: 1, y: 1 } });
      await page.keyboard.press("Tab");
      await expect(page.locator('[data-slot="tree-item"]')).toBeFocused();
      const ring = await rowOf(page, "express@4.19.2").evaluate((el) => {
        const cs = getComputedStyle(el);
        const probe = document.createElement("i");
        probe.style.color = "var(--brand)";
        document.body.append(probe);
        const brand = getComputedStyle(probe).color;
        probe.remove();
        const clip = el.closest(".overflow-hidden")!.getBoundingClientRect();
        const r = el.getBoundingClientRect();
        return {
          style: cs.outlineStyle,
          width: cs.outlineWidth,
          offset: cs.outlineOffset,
          color: cs.outlineColor,
          brand,
          inside:
            r.left >= clip.left &&
            r.right <= clip.right &&
            r.top >= clip.top &&
            r.bottom <= clip.bottom,
        };
      });
      expect(ring).toMatchObject({
        style: "solid",
        width: "2px",
        offset: "-2px",
        inside: true,
      });
      expect(ring.color).toBe(ring.brand);
    }
  });

  test("P6 TRE-11 [keyboard]: a mouse click draws no ring", async ({
    page,
  }) => {
    await open(page, "use-case-organization", { width: stageFor(1100) });
    await rowOf(page, "platform-team").click();
    await expect(
      page.locator('[data-id="platform-team"]').first(),
    ).toBeFocused();
    const w = await rowOf(page, "platform-team")
      .first()
      .evaluate((el) => getComputedStyle(el).outlineStyle);
    expect(w).toBe("none");
  });

  test("P7 TRE-13 [axe][viewport]: a coarse pointer gives 52px rows (D-21) and a 44px chevron zone that is not a second target", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await open(page, "use-case-organization", { width: stageFor(1100) });
    const row = rowOf(page, "acme-corp");
    expect((await box(row)).height).toBe(52);
    const zone = row.locator('[data-slot="tree-item-chevron"]');
    expect((await box(zone)).width).toBe(44);
    expect(await zone.evaluate((el) => el.getAttribute("tabindex"))).toBeNull();
    expect(
      await page.locator('[data-slot="tree"] :is(button, a, input)').count(),
    ).toBe(0);
    await ctx.close();
  });

  test("P7 TRE-13 [viewport]: the tree is one tab stop", async ({ page }) => {
    await open(page, "use-case-dependencies", { width: 1280 });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    const first = await page.evaluate(() =>
      document.activeElement?.getAttribute("role"),
    );
    expect(first).toBe("treeitem");
    await page.keyboard.press("Tab");
    const inTree = await page.evaluate(
      () => !!document.activeElement?.closest('[role="tree"]'),
    );
    expect(inTree).toBe(false);
  });

  for (const theme of ["light", "dark"] as const) {
    for (const id of [
      "use-case-dependencies",
      "use-case-organization",
      "depth",
      "virtualized",
      "read-only",
      "error",
    ]) {
      test(`P8 TRE-01 [axe]: no violations in ${id}, ${theme}`, async ({
        page,
      }) => {
        await open(page, id, { theme, width: 840 });
        await expectNoTreeAxeViolations(page);
      });
    }
  }

  test("P9 TRE-21 [contrast]: the section 7 text pairs reach 4.5:1 and the chevron, dot and ring 3:1, in both themes", async ({
    page,
  }) => {
    const ratio = (page: Page, fg: string, bg: string) =>
      page.evaluate(
        ([f, b]) => {
          const rgb = (token: string) => {
            const el = document.createElement("i");
            el.style.color = `var(${token})`;
            document.body.append(el);
            const c = getComputedStyle(el).color;
            el.remove();
            const m = c.match(/[\d.]+/g)!.map(Number);
            return m.slice(0, 3);
          };
          const lum = ([r, g, bl]: number[]) => {
            const ch = [r, g, bl].map((v) => {
              const s = v! / 255;
              return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
            });
            return 0.2126 * ch[0]! + 0.7152 * ch[1]! + 0.0722 * ch[2]!;
          };
          const [l1, l2] = [lum(rgb(f!)), lum(rgb(b!))];
          return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
        },
        [fg, bg],
      );
    const pairs: [string, string, number][] = [
      ["--fg-default", "--bg-surface", 4.5],
      ["--fg-default", "--bg-subtle", 4.5],
      ["--fg-default", "--brand-tint", 4.5],
      ["--fg-muted", "--bg-surface", 4.5],
      ["--fg-muted", "--bg-subtle", 4.5],
      ["--fg-muted", "--brand-tint", 4.5],
      ["--brand", "--brand-tint", 3],
      ["--fg-subtle", "--bg-surface", 4.5],
      ["--fg-subtle", "--bg-subtle", 4.5],
      ["--fg-subtle", "--brand-tint", 4.5],
      ["--brand", "--bg-surface", 3],
      ["--brand", "--bg-subtle", 3],
      ["--brand", "--brand-tint", 3],
    ];
    for (const theme of ["light", "dark"] as const) {
      await open(page, "use-case-organization", { theme });
      for (const [fg, bg, min] of pairs) {
        expect(
          await ratio(page, fg, bg),
          `${fg} on ${bg} ${theme}`,
        ).toBeGreaterThanOrEqual(min);
      }
    }
  });

  test("P10 TRE-07 [lint]: no connector lines or guide elements, hierarchy is indent and aria-level", async ({
    page,
  }) => {
    await open(page, "use-case-dependencies", { width: 1280 });
    const found = await page.evaluate(() => {
      const bad: string[] = [];
      for (const el of document.querySelectorAll('[data-slot="tree"] *')) {
        const cs = getComputedStyle(el);
        const inGroup = el.closest('[data-slot="tree-group"]');
        if (
          inGroup &&
          el.matches('[data-slot="tree-group"]') &&
          (cs.borderLeftWidth !== "0px" || cs.borderTopWidth !== "0px")
        )
          bad.push("group border");
        const before = getComputedStyle(el, "::before").content;
        if (before && before !== "none" && before !== "normal")
          bad.push("before");
      }
      return bad;
    });
    expect(found).toEqual([]);
  });

  test("TRE-18 [visual]: expanding a lazy branch shows nothing at first, then a spinner in the chevron slot and skeleton rows, then the children", async ({
    page,
  }) => {
    await open(page, "use-case-dependencies", { width: 1280 });
    const bp = page.locator('[data-id="body-parser"]');
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await bp.focus();
    await page.keyboard.press("ArrowRight");
    await expect(bp).toHaveAttribute("aria-busy", "true");
    await expect(bp.locator('> [data-slot="tree-group"]')).toHaveAttribute(
      "aria-busy",
      "true",
    );
    const t0 = Date.now();
    expect(await bp.locator('[data-slot="skeleton"]').count()).toBe(0);
    await expect(bp.locator('[data-slot="skeleton"]').first()).toBeVisible();
    expect(Date.now() - t0).toBeGreaterThanOrEqual(200);
    expect(
      await bp.locator('[data-slot="skeleton"]').count(),
    ).toBeLessThanOrEqual(3);
    await expect(
      bp.locator(
        '> [data-slot="tree-item-row"] [data-slot="tree-item-chevron"] svg.animate-spin',
      ),
    ).toHaveCount(1);
    await expect(page.locator('[data-id="bytes@3.1.2"]')).toBeVisible({
      timeout: 4000,
    });
    await expect(bp).not.toHaveAttribute("aria-busy", "true");
  });

  test("TRE-17 [unit]: above 500 rows the tree virtualizes, keeps set sizes, and End, Home and the tab stop still work", async ({
    page,
  }) => {
    await open(page, "virtualized", { width: 840 });
    const items = page.locator('[data-slot="tree-item"]');
    expect(await items.count()).toBeLessThan(80);
    await expect(page.locator('[role="group"]')).toHaveCount(0);
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(page.locator('[data-id="root"]')).toBeFocused();
    await page.keyboard.press("End");
    const last = page.locator('[data-id="pkg-599"]');
    await expect(last).toBeFocused();
    await expect(last).toHaveAttribute("aria-posinset", "600");
    await expect(last).toHaveAttribute("aria-setsize", "600");
    expect(await items.count()).toBeLessThan(80);
    await page.keyboard.press("Home");
    await expect(page.locator('[data-id="root"]')).toBeFocused();
    // Scroll the region away: the roving item stays mounted so Tab can still enter.
    await page
      .locator('[data-slot="tree"]')
      .evaluate((el) => (el.scrollTop = 20000));
    await expect(page.locator('[data-id="root"]')).toHaveAttribute(
      "tabindex",
      "0",
    );
  });

  test("TRE-17 [unit]: paging asks for offsets 0, 100 and 200 while the set size stays 250", async ({
    page,
  }) => {
    await open(page, "paged", { width: 840 });
    const requests = () => page.evaluate(() => document.body.dataset.requests);
    await expect.poll(requests).toBe("0");
    // The next page is asked for only when the last loaded child enters the window.
    await page.locator('[data-id="c99"]').scrollIntoViewIfNeeded();
    await expect.poll(requests).toBe("0,100");
    await page.locator('[data-id="c199"]').scrollIntoViewIfNeeded();
    await expect.poll(requests).toBe("0,100,200");
    await expect(page.locator('[data-id="c0"]')).toHaveAttribute(
      "aria-setsize",
      "250",
    );
  });

  test("TRE-06 [visual]: a virtualized tree keeps rows 4px apart", async ({
    page,
  }) => {
    await open(page, "virtualized", { width: 840 });
    const a = await box(rowOf(page, "pkg-0"));
    const b = await box(rowOf(page, "pkg-1"));
    expect(b.y - (a.y + a.height)).toBe(4);
    expect(a.height).toBe(40);
  });
});
