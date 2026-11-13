import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Browser, type Page } from "@playwright/test";

import { visualSuite } from "../support/visual";

visualSuite("table");

// Behavior a screenshot cannot show. The harness is the shared one; the table sets its own width so
// the x-table container (not the stage) drives every tier (CC-56, CC-59). `root` is the border-box width.
async function open(
  page: Page,
  id: string,
  {
    root = 1100,
    theme = "light",
    density = "compact",
    height = 900,
  }: {
    root?: number;
    theme?: "light" | "dark";
    density?: string;
    height?: number;
  } = {},
) {
  await page.setViewportSize({ width: root + 100, height });
  const url = `/?${new URLSearchParams({ c: "table", s: id, theme, w: String(root + 34), cw: String(root), density }).toString()}`;
  // The dev server may reload once when it first optimizes the lazy virtualizer chunk.
  for (let attempt = 0; attempt < 3; attempt += 1) {
    try {
      await page.goto(url);
      await page.waitForFunction(
        () => window.__KURRA_READY__ === true,
        undefined,
        {
          timeout: 15_000,
        },
      );
      await settle(page);
      return;
    } catch (error) {
      if (attempt === 2) throw error;
    }
  }
}

const settle = (page: Page) =>
  page.evaluate(
    () =>
      new Promise<void>((resolve) =>
        requestAnimationFrame(() =>
          requestAnimationFrame(() => setTimeout(resolve, 60)),
        ),
      ),
  );

// Content width (what container queries read) = border box minus the 1px borders.
async function content(page: Page, width: number) {
  await page.evaluate((w) => {
    const el = document.querySelector<HTMLElement>('[data-slot="table"]');
    if (el) el.style.width = `${w + 2}px`;
  }, width);
  await settle(page);
}

const lum = `
  const lum = (rgb) => {
    const m = rgb.match(/[\\d.]+/g).map(Number);
    const [r, g, b] = m.slice(0, 3).map((v) => {
      const s = v / 255;
      return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  };
  const ratio = (a, b) => {
    const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
    return (x + 0.05) / (y + 0.05);
  };
  const tok = (name, prop) => {
    const p = document.createElement('span');
    p.style[prop] = 'var(' + name + ')';
    document.body.appendChild(p);
    const v = getComputedStyle(p)[prop];
    p.remove();
    return v;
  };`;

const firstRow = '[data-slot="table-row"]';

test.describe("table browser behavior", () => {
  test("P1 TBL-03 [viewport]: tiers at 1000, 960, 959, 720, 719, 480, 479, 360, 359 content width", async ({
    page,
  }) => {
    await open(page, "packages-rest", { root: 1100 });
    for (const w of [1000, 960, 959, 720, 719, 480, 479, 360, 359]) {
      await content(page, w);
      const got = await page.evaluate(() => {
        const shown = (el: Element) => getComputedStyle(el).display !== "none";
        const row = document.querySelector(
          '[data-slot="table-row"]',
        ) as HTMLElement;
        const cells = [...row.querySelectorAll('[data-slot="table-cell"]')];
        const p3 = cells.filter((c) => c.getAttribute("data-priority") === "3");
        const facts = cells.filter(
          (c) => c.hasAttribute("data-fact") && shown(c),
        );
        const identity = row.querySelector("[data-identity]") as HTMLElement;
        const firstFact = row.querySelector('[data-fact="1"]') as HTMLElement;
        const more = row.querySelector(
          '[data-slot="table-more-cell"]',
        ) as HTMLElement;
        const p1 = [
          row.querySelector('[data-slot="table-status-cell"]'),
          identity,
          row.querySelector('[data-slot="table-actions-cell"]'),
        ] as HTMLElement[];
        return {
          p3Hidden: p3.every((c) => !shown(c)),
          p3Shown: p3.every((c) => shown(c)),
          facts: facts.length,
          line2:
            firstFact.getBoundingClientRect().top -
            identity.getBoundingClientRect().top,
          more: shown(more),
          moreText: more.textContent,
          p1: p1.every((c) => shown(c)),
        };
      });
      expect(got.p1, `${w} P1 visible`).toBe(true);
      if (w >= 960) expect(got.p3Shown, `${w} P3 shown`).toBe(true);
      else expect(got.p3Hidden, `${w} P3 hidden`).toBe(true);
      if (w >= 720)
        expect(Math.abs(got.line2), `${w} facts share line 1`).toBeLessThan(10);
      else expect(got.line2, `${w} facts on line 2`).toBeGreaterThan(10);
      expect(got.facts, `${w} facts`).toBe(w >= 480 ? 3 : w >= 360 ? 2 : 1);
      expect(got.more, `${w} more`).toBe(w < 360);
      if (w < 360) expect(got.moreText).toContain("2 more");
    }
  });

  test("P2 TBL-04 TBL-05 [viewport]: at most 8 data columns at 1280; no page scroll at 320; container scroll only when fixed tracks overflow", async ({
    page,
  }) => {
    await open(page, "packages-rest", { root: 1200 });
    const data = await page.evaluate(
      () =>
        [...document.querySelectorAll('[data-slot="table-head"]')].filter(
          (h) =>
            getComputedStyle(h).display !== "none" &&
            !h.querySelector(".sr-only"),
        ).length,
    );
    expect(data).toBeLessThanOrEqual(8);
    await expect(page.locator('[data-slot="table"]')).not.toHaveAttribute(
      "data-overflowing",
      "",
    );

    await page.setViewportSize({ width: 320, height: 568 });
    await page.goto(
      `/?${new URLSearchParams({ c: "table", s: "packages-rest", theme: "light", w: "316", cw: "280", density: "compact" }).toString()}`,
    );
    await page.waitForFunction(() => window.__KURRA_READY__ === true);
    await settle(page);
    const scroll = await page.evaluate(() => ({
      body: document.body.scrollWidth <= document.documentElement.clientWidth,
      root:
        document.documentElement.scrollWidth <=
        document.documentElement.clientWidth,
    }));
    expect(scroll.body).toBe(true);
    expect(scroll.root).toBe(true);

    await open(page, "overflowing", { root: 800 });
    await expect(page.locator('[data-slot="table"]')).toHaveAttribute(
      "data-overflowing",
      "",
    );
    const scrolls = await page.evaluate(() => {
      const el = document.querySelector(
        '[data-slot="table-scroll"]',
      ) as HTMLElement;
      return {
        inner: el.scrollWidth > el.clientWidth,
        overflowX: getComputedStyle(el).overflowX,
        page:
          document.documentElement.scrollWidth <=
          document.documentElement.clientWidth,
      };
    });
    expect(scrolls.inner).toBe(true);
    expect(scrolls.overflowX).toBe("scroll");
    expect(scrolls.page).toBe(true);
  });

  test("P3 TBL-15 TBL-18 [visual]: the box does not change size across rest, hover, focus, selected and sorted (G-83); ledger is compact and registry comfortable", async ({
    page,
  }) => {
    await open(page, "packages-rest", { root: 1100 });
    const box = () =>
      page.evaluate(() => {
        const row = document.querySelector(
          '[data-slot="table-row"]',
        ) as HTMLElement;
        const name = row.querySelector("[data-identity]") as HTMLElement;
        const head = document.querySelector(
          '[data-slot="table-header-row"]',
        ) as HTMLElement;
        return {
          row: row.getBoundingClientRect().height,
          nameX: name.getBoundingClientRect().x,
          head: head.getBoundingClientRect().height,
        };
      });
    const rest = await box();
    expect(rest.row).toBe(36);
    expect(rest.head).toBe(32);
    await page.locator(firstRow).first().hover();
    expect(await box()).toEqual(rest);
    await page.locator(firstRow).first().focus();
    expect(await box()).toEqual(rest);
    await page.getByRole("button", { name: "Package" }).click();
    expect(await box()).toEqual(rest);
    await page
      .getByRole("checkbox", { name: "Select lodash-es 4.17.22" })
      .click();
    const selected = await box();
    expect(selected.row).toBe(rest.row);
    expect(selected.nameX).toBe(rest.nameX);
    await open(page, "upstreams", { root: 1100, density: "comfortable" });
    const registry = await page.evaluate(
      () =>
        (
          document.querySelector('[data-slot="table-row"]') as HTMLElement
        ).getBoundingClientRect().height,
    );
    expect(registry).toBe(40);
    await expect(page.locator('[data-slot="table"]')).toHaveAttribute(
      "data-density",
      "comfortable",
    );
  });

  test("P4 TBL-06 TBL-07 TBL-08 [visual]: numeric right aligned with tabular figures, header alignment equal, middle truncation with tooltip on focus, blank empty cell", async ({
    page,
  }) => {
    await open(page, "packages-rest", { root: 1100 });
    const got = await page.evaluate(() => {
      const cell = document.querySelector(
        '[data-slot="table-cell"][data-align="end"]',
      ) as HTMLElement;
      const head = document.querySelector(
        '[data-slot="table-head"][data-align="end"]',
      ) as HTMLElement;
      const cs = getComputedStyle(cell);
      const hs = getComputedStyle(head);
      return {
        cellAlign: cs.textAlign,
        headAlign: hs.textAlign,
        cellJustify: cs.justifyContent,
        headJustify: hs.justifyContent,
        numeric: cs.fontVariantNumeric,
        dashCells: [
          ...document.querySelectorAll(
            '[data-slot="table-cell"][data-align="end"]',
          ),
        ].map((c) => c.textContent),
      };
    });
    expect(["right", "end"]).toContain(got.cellAlign);
    expect(got.headAlign).toBe(got.cellAlign);
    expect(got.headJustify).toBe(got.cellJustify);
    expect(got.numeric).toContain("tabular-nums");
    // A missing value is a blank cell, not a dash.
    expect(got.dashCells).toContain("");
    expect(got.dashCells).not.toContain("–");
    const digest = page
      .locator('[data-slot="table-truncated"][tabindex="0"]')
      .first();
    await expect(digest).toContainText("…");
    await page.keyboard.press("Tab");
    await digest.focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    await digest.focus();
    await expect(page.getByRole("tooltip")).toContainText(
      "sha256:9f2c41d07a3be5c6",
    );
  });

  test("P5 G-32 [visual]: reduced motion removes the insert flash", async ({
    page,
  }) => {
    const animation = () =>
      page.evaluate(() => {
        const row = document.querySelector(
          '[data-slot="table-row"][data-inserted]',
        ) as HTMLElement | null;
        return row ? getComputedStyle(row).animationName : "missing";
      });
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await open(page, "live-insert", { root: 900 });
    await page.getByRole("button", { name: "Insert row" }).click();
    expect(await animation()).toContain("x-table-flash");
    await page.emulateMedia({ reducedMotion: "reduce" });
    await open(page, "live-insert", { root: 900 });
    await page.getByRole("button", { name: "Insert row" }).click();
    expect(await animation()).toBe("none");
  });

  test("P6 TBL-11 [keyboard][viewport]: :focus-within reveals the checkbox and actions; under 720 and on a coarse pointer they show without hover", async ({
    page,
    browser,
  }) => {
    await open(page, "packages-rest", { root: 1100 });
    const opacity = (p: Page, sel: string) =>
      p.evaluate((s) => {
        const row = document.querySelectorAll(
          '[data-slot="table-row"]',
        )[2] as HTMLElement;
        return Number(
          getComputedStyle(row.querySelector(s) as HTMLElement).opacity,
        );
      }, sel);
    await page.mouse.move(2, 2);
    expect(await opacity(page, '[data-slot="table-actions-cell"]')).toBe(0);
    expect(await opacity(page, '[data-slot="checkbox"]')).toBe(0);
    await page
      .getByRole("button", { name: "Actions for log4j-core 2.14.1" })
      .focus();
    expect(await opacity(page, '[data-slot="table-actions-cell"]')).toBe(1);
    expect(await opacity(page, '[data-slot="checkbox"]')).toBe(1);

    await content(page, 600);
    await page.mouse.move(2, 2);
    await page.getByRole("button", { name: "Select" }).click();
    await expect(page.locator('[data-slot="table"]')).toHaveAttribute(
      "data-selecting",
      "",
    );
    expect(await opacity(page, '[data-slot="table-actions-cell"]')).toBe(1);
    expect(await opacity(page, '[data-slot="checkbox"]')).toBe(1);

    const ctx = await browser.newContext({ hasTouch: true });
    const touch = await ctx.newPage();
    await open(touch, "packages-rest", { root: 1100 });
    await touch.mouse.move(2, 2);
    expect(await opacity(touch, '[data-slot="table-actions-cell"]')).toBe(1);
    expect(await opacity(touch, '[data-slot="checkbox"]')).toBe(1);
    await ctx.close();
  });

  test("P7 G-27 to G-30 [keyboard]: a row focused by keyboard has an inset 2px ring, 3px under contrast more, not clipped", async ({
    page,
  }) => {
    await open(page, "governance", { root: 1100 });
    await page.keyboard.press("Tab");
    await page.keyboard.press("j");
    const row = page.locator(firstRow).first();
    await expect(row).toBeFocused();
    const ring = () =>
      row.evaluate((el) => {
        const cs = getComputedStyle(el);
        const r = el.getBoundingClientRect();
        const t = (
          document.querySelector('[data-slot="table"]') as HTMLElement
        ).getBoundingClientRect();
        return {
          width: cs.outlineWidth,
          offset: cs.outlineOffset,
          style: cs.outlineStyle,
          inside: r.left >= t.left && r.right <= t.right + 0.5,
        };
      });
    const fine = await ring();
    expect(fine.style).toBe("solid");
    expect(fine.width).toBe("2px");
    expect(fine.offset).toBe("-2px");
    expect(fine.inside).toBe(true);
    await page.emulateMedia({ contrast: "more" });
    await settle(page);
    expect((await ring()).width).toBe("3px");
  });

  test("P8 TBL-12 [viewport][visual]: at 720 the bar replaces the header; at 719 it docks below the body in the sticky layer; a short viewport shrinks it", async ({
    page,
  }) => {
    await open(page, "live-packages", { root: 1100 });
    await content(page, 720);
    const wide = await page.evaluate(() => {
      const head = document.querySelector(
        '[data-slot="table-header"]',
      ) as HTMLElement;
      const bar = document.querySelector(
        '[data-slot="bulk-bar"]',
      ) as HTMLElement;
      const body = document.querySelector(
        '[data-slot="table-body"]',
      ) as HTMLElement;
      return {
        headClass: head.className,
        headH: head.getBoundingClientRect().height,
        variant: bar.getAttribute("data-variant"),
        barAboveBody:
          bar.getBoundingClientRect().bottom <=
          body.getBoundingClientRect().top + 1,
      };
    });
    expect(wide.headClass).toContain("sr-only");
    expect(wide.headH).toBeLessThanOrEqual(1);
    expect(wide.variant).toBe("header");
    expect(wide.barAboveBody).toBe(true);

    await content(page, 719);
    const narrow = await page.evaluate(() => {
      const bar = document.querySelector(
        '[data-slot="bulk-bar"]',
      ) as HTMLElement;
      const body = document.querySelector(
        '[data-slot="table-body"]',
      ) as HTMLElement;
      const cs = getComputedStyle(bar);
      return {
        variant: bar.getAttribute("data-variant"),
        position: cs.position,
        z: cs.zIndex,
        height: bar.getBoundingClientRect().height,
        after: !!(
          body.compareDocumentPosition(bar) & Node.DOCUMENT_POSITION_FOLLOWING
        ),
      };
    });
    expect(narrow.variant).toBe("bottom");
    expect(narrow.position).toBe("sticky");
    expect(narrow.z).toBe("100");
    expect(narrow.after).toBe(true);

    await open(page, "live-packages", { root: 500, height: 480 });
    const short = await page.evaluate(
      () =>
        (
          document.querySelector('[data-slot="bulk-bar"]') as HTMLElement
        ).getBoundingClientRect().height,
    );
    expect(short).toBeLessThanOrEqual(narrow.height);
  });

  test("P9 TBL-14 [viewport]: the header sticks at 800px tall, not at 499px (data-short); scroll self sticks inside the scroller; the header stays under 40 percent", async ({
    page,
  }) => {
    await open(page, "packages-1204", { root: 1100, height: 800 });
    const head = page.locator('[data-slot="table-header"]');
    await expect(head).toHaveCSS("position", "sticky");
    await page.evaluate(() => {
      (
        document.querySelector('[data-slot="sticky-scope"]') as HTMLElement
      ).scrollTop = 600;
    });
    await settle(page);
    const top = await head.evaluate(
      (el) =>
        el.getBoundingClientRect().top -
        (
          document.querySelector('[data-slot="sticky-scope"]') as HTMLElement
        ).getBoundingClientRect().top,
    );
    expect(top).toBeGreaterThanOrEqual(0);
    expect(top).toBeLessThanOrEqual(2);
    const h = await head.evaluate((el) => el.getBoundingClientRect().height);
    expect(h / 800).toBeLessThan(0.4);

    await open(page, "packages-1204", { root: 1100, height: 499 });
    await expect(page.locator('[data-slot="table-header"]')).toHaveCSS(
      "position",
      "static",
    );

    await open(page, "packages-self", { root: 1100, height: 800 });
    const inner = await page.evaluate(async () => {
      const scroller = document.querySelector(
        '[data-slot="table-scroll"]',
      ) as HTMLElement;
      scroller.scrollTop = 200;
      await new Promise((r) => requestAnimationFrame(() => setTimeout(r, 80)));
      const header = document.querySelector(
        '[data-slot="table-header"]',
      ) as HTMLElement;
      return {
        overflowY: getComputedStyle(scroller).overflowY,
        position: getComputedStyle(header).position,
        offset:
          header.getBoundingClientRect().top -
          scroller.getBoundingClientRect().top,
        scrolled: scroller.scrollTop,
      };
    });
    expect(inner.overflowY).toBe("auto");
    expect(inner.position).toBe("sticky");
    expect(inner.scrolled).toBeGreaterThan(0);
    expect(Math.abs(inner.offset)).toBeLessThanOrEqual(1);
  });

  test("P10 TBL-17 [viewport]: CLS is 0.1 or less when rows replace the skeleton", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1200, height: 800 });
    await page.addInitScript(() => {
      const w = window as unknown as { __cls: number };
      w.__cls = 0;
      new PerformanceObserver((list) => {
        for (const e of list.getEntries() as unknown as {
          value: number;
          hadRecentInput: boolean;
        }[])
          if (!e.hadRecentInput) w.__cls += e.value;
      }).observe({ type: "layout-shift", buffered: true });
    });
    await page.goto(
      `/?${new URLSearchParams({ c: "table", s: "load-then-ready", theme: "light", w: "1134", cw: "1100", density: "compact" }).toString()}`,
    );
    await expect(
      page.locator('[data-slot="table-skeleton-row"]').first(),
    ).toBeVisible();
    await expect(page.locator(firstRow).first()).toBeVisible({ timeout: 5000 });
    await page.waitForTimeout(600);
    const cls = await page.evaluate(
      () => (window as unknown as { __cls: number }).__cls,
    );
    expect(cls).toBeLessThanOrEqual(0.1);
  });

  test("P11 TBL-15 [viewport]: forced overflow makes the first column sticky with a 1px end edge and a fade; not sticky without overflow", async ({
    page,
  }) => {
    await open(page, "overflowing", { root: 800 });
    const over = await page.evaluate(() => {
      const first = document.querySelector(
        '[data-slot="table-row"] [data-first]',
      ) as HTMLElement;
      const cs = getComputedStyle(first);
      return {
        position: cs.position,
        edge: cs.borderInlineEndWidth,
        fade: document
          .querySelector('[data-slot="table-inner"]')!
          .hasAttribute("data-fade-end"),
        flag: document
          .querySelector('[data-slot="table"]')!
          .hasAttribute("data-overflowing"),
      };
    });
    // scroll="page": the header drops its own stickiness while the scroller overflows (R-30)
    await expect(page.locator('[data-slot="table-header"]')).toHaveCSS(
      "position",
      "static",
    );
    expect(over).toEqual({
      position: "sticky",
      edge: "1px",
      fade: true,
      flag: true,
    });
    await page.evaluate(() => {
      (
        document.querySelector('[data-slot="table-scroll"]') as HTMLElement
      ).scrollLeft = 200;
    });
    await settle(page);
    await expect(page.locator('[data-slot="table-inner"]')).toHaveAttribute(
      "data-fade-start",
      "",
    );
    await content(page, 1600);
    const flat = await page.evaluate(() => {
      const first = document.querySelector(
        '[data-slot="table-row"] [data-first]',
      ) as HTMLElement;
      return {
        position: getComputedStyle(first).position,
        flag: document
          .querySelector('[data-slot="table"]')!
          .hasAttribute("data-overflowing"),
      };
    });
    expect(flat).toEqual({ position: "static", flag: false });
  });

  test("P12 TBL-01 [axe]: two-line mode keeps roles; axe is clean in both themes", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await open(page, "packages-rest", { root: 400, theme });
      await content(page, 360);
      expect(await page.getByRole("table").count()).toBe(1);
      expect(await page.getByRole("rowheader").count()).toBe(4);
      expect(await page.getByRole("row").count()).toBeGreaterThanOrEqual(5);
      expect(
        await page.getByRole("columnheader").count(),
      ).toBeGreaterThanOrEqual(6);
      const results = await new AxeBuilder({ page })
        .include('[data-slot="table"]')
        .disableRules(["region", "scrollable-region-focusable"])
        .analyze();
      expect(
        results.violations.map(
          (v) =>
            `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(" | ")}`,
        ),
        theme,
      ).toEqual([]);
    }
  });

  test("P13 G-07 G-08 [visual]: forced colors keep the selection outline and glyph; contrast more strengthens the dividers", async ({
    page,
  }) => {
    await open(page, "live-packages", { root: 1100 });
    await page.emulateMedia({ forcedColors: "active" });
    await settle(page);
    const forced = await page.evaluate(() => {
      const row = document.querySelector(
        '[data-slot="table-row"][data-selected]',
      ) as HTMLElement;
      const cs = getComputedStyle(row);
      const box = row.querySelector('[data-slot="checkbox"]') as HTMLElement;
      return {
        outline: cs.outlineStyle,
        outlineW: cs.outlineWidth,
        selected: row.getAttribute("aria-selected"),
        checked: box.getAttribute("data-state"),
        glyph: !!box.querySelector("svg"),
      };
    });
    expect(forced).toEqual({
      outline: "solid",
      outlineW: "2px",
      selected: "true",
      checked: "checked",
      glyph: true,
    });
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    await settle(page);
    const strong = await page.evaluate(`(() => {${lum}
      const row = document.querySelector('[data-slot="table-row"]');
      return getComputedStyle(row).borderBottomColor === tok('--border-strong', 'color');
    })()`);
    expect(strong).toBe(true);
  });

  test("P14 G-21 G-85 [viewport]: on a coarse pointer rows are 52px, targets 44px and 8px apart", async ({
    browser,
  }: {
    browser: Browser;
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await open(page, "upstreams", { root: 1100, density: "comfortable" });
    const got = await page.evaluate(() => {
      const rows = [
        ...document.querySelectorAll('[data-slot="table-row"]'),
      ] as HTMLElement[];
      const rects = rows.map((r) =>
        (
          r.querySelector(
            '[data-slot="table-actions-cell"] button',
          ) as HTMLElement
        ).getBoundingClientRect(),
      );
      return {
        row: rows[0]!.getBoundingClientRect().height,
        target: Math.min(...rects.map((r) => Math.min(r.width, r.height))),
        apart: rects[1]!.top - rects[0]!.bottom,
      };
    });
    expect(got.row).toBe(52);
    expect(got.target).toBeGreaterThanOrEqual(44);
    expect(got.apart).toBeGreaterThanOrEqual(8);
    await ctx.close();
  });

  test("P15 CC-46 [viewport]: no clipping from 320x568 to 2560x1080 and at 200 percent zoom", async ({
    browser,
  }) => {
    const sizes: [number, number, number][] = [
      [320, 568, 1],
      [768, 1024, 1],
      [1280, 800, 1],
      [1920, 1080, 1],
      [2560, 1080, 1],
      [640, 400, 2],
    ];
    for (const [w, h, dpr] of sizes) {
      const ctx = await browser.newContext({
        viewport: { width: w, height: h },
        deviceScaleFactor: dpr,
      });
      const page = await ctx.newPage();
      await page.goto(
        `/?${new URLSearchParams({ c: "table", s: "packages-rest", theme: "light", w: String(w - 4), cw: String(w - 40), density: "compact" }).toString()}`,
      );
      await page.waitForFunction(() => window.__KURRA_READY__ === true);
      await settle(page);
      const got = await page.evaluate(() => {
        const root = document.querySelector(
          '[data-slot="table"]',
        ) as HTMLElement;
        const clipped = [
          ...root.querySelectorAll(
            '[data-slot="table-row"], [data-slot="table-header-row"]',
          ),
        ].filter(
          (r) =>
            r.scrollWidth > r.clientWidth + 1 &&
            getComputedStyle(r).position !== "absolute",
        ).length;
        return {
          page:
            document.documentElement.scrollWidth <=
            document.documentElement.clientWidth,
          root: root.scrollWidth <= root.clientWidth + 1,
          clipped,
        };
      });
      expect(got, `${w}x${h}@${dpr}`).toEqual({
        page: true,
        root: true,
        clipped: 0,
      });
      await ctx.close();
    }
  });

  test("P17 Contrast [contrast]: header, body, hover, selected, selected edge and select checkbox edge meet the pairs in both themes", async ({
    page,
  }) => {
    const min = {
      light: {
        head: 6.11,
        body: 17.92,
        hover: 16.57,
        selected: 16.23,
        edge: 5.82,
        box: 3.3,
      },
      dark: {
        head: 6.27,
        body: 15.17,
        hover: 14.16,
        selected: 12.85,
        edge: 8.83,
        box: 3.3,
      },
    } as const;
    for (const theme of ["light", "dark"] as const) {
      await open(page, "packages-rest", { root: 1100, theme });
      await page
        .getByRole("checkbox", { name: "Select requests 2.32.3" })
        .check();
      await page.locator(firstRow).first().hover();
      const got = (await page.evaluate(`(() => {${lum}
        const head = document.querySelector('[data-slot="table-header-row"]');
        const heads = getComputedStyle(head);
        const surface = tok('--bg-surface', 'backgroundColor');
        const rows = [...document.querySelectorAll('[data-slot="table-row"]')];
        const hover = getComputedStyle(rows[0]);
        const sel = getComputedStyle(rows.find((r) => r.hasAttribute('data-selected')));
        const box = getComputedStyle(head.querySelector('[data-slot="checkbox"]'));
        return {
          head: ratio(heads.color, tok('--bg-subtle', 'backgroundColor')),
          body: ratio(tok('--fg-default', 'color'), surface),
          hover: ratio(tok('--fg-default', 'color'), hover.backgroundColor),
          selected: ratio(tok('--fg-default', 'color'), sel.backgroundColor),
          edge: ratio(sel.borderInlineStartColor, surface),
          box: ratio(box.borderTopColor, tok('--bg-subtle', 'backgroundColor')),
        };
      })()`)) as Record<string, number>;
      for (const key of [
        "head",
        "body",
        "hover",
        "selected",
        "edge",
        "box",
      ] as const) {
        expect(got[key], `${theme} ${key}`).toBeGreaterThanOrEqual(
          min[theme][key] - 0.01,
        );
      }
    }
  });

  test("E-09 the two-line row carries data-row for inline edit and drops it above 720", async ({
    page,
  }) => {
    await open(page, "tenants", { root: 1100, density: "comfortable" });
    await content(page, 500);
    await expect(page.locator(firstRow).first()).toHaveAttribute(
      "data-row",
      "two-line",
    );
    await content(page, 900);
    await expect(page.locator(firstRow).first()).not.toHaveAttribute(
      "data-row",
      "two-line",
    );
  });

  test("virtualization: 1204 rows render a window with aria-rowcount and aria-rowindex, and j keeps reaching rows", async ({
    page,
  }) => {
    await open(page, "packages-1204", { root: 1100, height: 800 });
    const info = await page.evaluate(() => {
      const table = document.querySelector(
        '[data-slot="table-element"]',
      ) as HTMLElement;
      const rows = [...document.querySelectorAll('[data-slot="table-row"]')];
      return {
        count: table.getAttribute("aria-rowcount"),
        rendered: rows.length,
        first: rows[0]!.getAttribute("aria-rowindex"),
      };
    });
    expect(info.count).toBe("1205");
    expect(info.rendered).toBeLessThan(120);
    expect(info.first).toBe("2");
    await page.keyboard.press("Tab");
    for (let i = 0; i < 81; i += 1) await page.keyboard.press("j");
    await expect
      .poll(() =>
        page.evaluate(() =>
          document.activeElement?.getAttribute("aria-rowindex"),
        ),
      )
      .toBe("82");
  });
});
