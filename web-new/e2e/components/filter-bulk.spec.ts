import { execFileSync } from "node:child_process";

import { expect, test, type Locator, type Page } from "@playwright/test";

import AxeBuilder from "@axe-core/playwright";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { visualSuite } from "../support/visual";

visualSuite("filter-bulk");

const SLUG = "filter-bulk";
type Theme = "light" | "dark";

async function open(
  page: Page,
  stateId: string,
  o: {
    content?: number;
    height?: number;
    theme?: Theme;
    pointer?: "fine" | "coarse";
  } = {},
) {
  const content = o.content ?? 1000;
  await page.setViewportSize({
    width: Math.max(content + 64, 480),
    height: o.height ?? 900,
  });
  await page.goto(
    `/?${new URLSearchParams({
      c: SLUG,
      s: stateId,
      theme: o.theme ?? "light",
      w: String(content + 32),
      cw: String(content),
      pointer: o.pointer ?? "fine",
    })}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
}

const slot = (page: Page, name: string) =>
  page.locator(`[data-slot="${name}"]`);
const bar = (page: Page) => slot(page, "filter-bulk-bar");
const box = async (loc: Locator, nth = 0) => {
  const b = await loc.nth(nth).boundingBox();
  if (!b) throw new Error("no box");
  return b;
};
const rowCheckbox = (page: Page, name: string) =>
  page.getByRole("checkbox", { name: `Select ${name}` });

test.describe("filter-bulk P1 FBA-08 bar placement and filters per width", () => {
  // The toolbar's own tiers decide the inline filters (TLB-03): 0 under 720, 1 to 999, 2 to 1279, 4 from 1280.
  const cases: [number, "inline" | "docked", number][] = [
    [479, "docked", 0],
    [480, "docked", 0],
    [719, "docked", 0],
    [720, "inline", 1],
    [959, "inline", 1],
    [960, "inline", 1],
  ];
  for (const [content, variant, filters] of cases) {
    test(`content ${content}: bar ${variant}, ${filters} inline filters`, async ({
      page,
    }) => {
      await open(page, "interactive", { content });
      await expect(bar(page)).toHaveAttribute("data-variant", variant);
      // DOM order: the inline bar precedes the table, the docked bar follows it.
      const order = await page.evaluate(() => {
        const b = document.querySelector('[data-slot="filter-bulk-bar"]')!;
        const t = document.querySelector('[data-slot="filter-bulk-table"]')!;
        return b.compareDocumentPosition(t) & Node.DOCUMENT_POSITION_FOLLOWING
          ? "bar-first"
          : "table-first";
      });
      expect(order).toBe(variant === "inline" ? "bar-first" : "table-first");
      // Inline filters are counted in the toolbar row itself (the drawer copy is not rendered until opened).
      const inline = await page
        .locator(
          '[data-slot="toolbar-row"] > [data-slot="toolbar-filter"], [data-slot="toolbar-row"] [data-slot="toolbar-filter"]',
        )
        .count();
      expect(inline).toBe(filters);
    });
  }
});

test.describe("filter-bulk P2 FBA-08 sticky budget", () => {
  for (const [w, h, short] of [
    [1366, 600, false],
    [844, 390, true],
  ] as const) {
    test(`${w}x${h}: sticky bar is under 40 percent of the viewport${short ? ", docked overlay, headers not sticky" : ""}`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: w, height: h });
      await page.goto(
        `/?${new URLSearchParams({ c: SLUG, s: "scroller", theme: "light", w: String(w - 32), cw: String(w - 64) })}`,
      );
      await page.waitForFunction(() => window.__KURRA_READY__ === true);
      const info = await page.evaluate(() => {
        const b = document.querySelector(
          '[data-slot="filter-bulk-bar"]',
        ) as HTMLElement;
        const head = document.querySelector(
          '[data-slot="table-header"]',
        ) as HTMLElement | null;
        return {
          variant: b.dataset["variant"],
          position: getComputedStyle(b).position,
          height: b.getBoundingClientRect().height,
          headerPosition: head ? getComputedStyle(head).position : null,
          z: getComputedStyle(b).zIndex,
        };
      });
      expect(info.position).toBe("sticky");
      expect(info.height / h).toBeLessThan(0.4);
      if (short) {
        expect(info.variant).toBe("docked");
        expect(info.headerPosition).not.toBe("sticky");
      }
    });
  }
});

test.describe("filter-bulk P3 FBA-03 FBA-11 no layout shift", () => {
  test("selecting rows swaps the toolbar row for the bar without moving the table (CLS under 0.1)", async ({
    page,
  }) => {
    await open(page, "flow", { content: 1000 });
    await page.evaluate(() => {
      const w = window as unknown as { __cls: number };
      w.__cls = 0;
      new PerformanceObserver((list) => {
        for (const e of list.getEntries() as unknown as {
          value: number;
          hadRecentInput: boolean;
        }[])
          if (!e.hadRecentInput) w.__cls += e.value;
      }).observe({ type: "layout-shift", buffered: false });
    });
    const table = slot(page, "table");
    const before = await box(table);
    const toolbarRow = await box(slot(page, "toolbar-row"));
    await rowCheckbox(page, "lodash-es 4.17.22").click();
    await expect(bar(page)).toBeVisible();
    const after = await box(table);
    expect(after.y).toBe(before.y);
    const barBox = await box(bar(page));
    // The toolbar pads its control row by 8px above and below; the bar fills that same band.
    expect(
      Math.abs(barBox.height - (toolbarRow.height + 16)),
    ).toBeLessThanOrEqual(1);
    // Deselecting brings the control row back at its full size (search field included).
    const search = slot(page, "search-field");
    await rowCheckbox(page, "lodash-es 4.17.22").click();
    await expect(bar(page)).toHaveCount(0);
    expect((await box(search)).height).toBeGreaterThan(20);
    const cls = await page.evaluate(
      () => (window as unknown as { __cls: number }).__cls,
    );
    expect(cls).toBeLessThan(0.1);
  });
});

test.describe("filter-bulk P4 G-07 G-08 forced colors and contrast preference", () => {
  test("forced colors keep the checkbox glyph, the count text and the focus outline", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await open(page, "interactive", { content: 1000 });
    await expect(bar(page)).toContainText("3 selected on this page");
    const checked = rowCheckbox(page, "lodash-es 4.17.22");
    await expect(checked).toBeChecked();
    expect(await checked.locator('[data-slot="checkbox-mark"]').count()).toBe(
      1,
    );
    await page.getByRole("button", { name: "Approve" }).focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    const outline = await page
      .getByRole("button", { name: "Approve" })
      .evaluate((e) => getComputedStyle(e).outlineStyle);
    expect(outline).not.toBe("none");
  });
  test("prefers-contrast more keeps the count and the scope words", async ({
    page,
  }) => {
    await page.emulateMedia({ contrast: "more" });
    await open(page, "interactive", { content: 1000 });
    await expect(bar(page)).toContainText("3 selected on this page");
    await expect(page.getByRole("button", { name: "Block" })).toBeVisible();
  });
});

test.describe("filter-bulk P5 G-32 G-34 reduced motion", () => {
  test("no element in a 60-row table region animates or transitions height, and selecting only changes opacity-free state", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await open(page, "sixty-rows", { content: 1000 });
    const check = () =>
      page.evaluate(() => {
        const bad: string[] = [];
        for (const el of document.querySelectorAll(
          '[data-slot="filter-bulk"] *',
        )) {
          const cs = getComputedStyle(el);
          const props = cs.transitionProperty.split(",").map((p) => p.trim());
          const dur = cs.transitionDuration
            .split(",")
            .map((d) => parseFloat(d));
          props.forEach((p, i) => {
            if (
              (p === "height" || p === "max-height" || p === "all") &&
              (dur[i % dur.length] ?? 0) > 0
            )
              bad.push(`${el.tagName}.${p}`);
          });
          if (cs.animationName !== "none" && /height/i.test(cs.animationName))
            bad.push(`${el.tagName} animation ${cs.animationName}`);
        }
        return bad;
      });
    expect(await check()).toEqual([]);
    await rowCheckbox(page, "pkg-5 1.0.4").click();
    await expect(bar(page)).toContainText("4 selected on this page");
    expect(await check()).toEqual([]);
  });
});

test.describe("filter-bulk P6 G-27 real Tab order and focus ring", () => {
  test("Tab reaches Clear selection, Approve, Quarantine, Block, each with a visible outline", async ({
    page,
  }) => {
    await open(page, "interactive", { content: 1000 });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    const seen: string[] = [];
    for (let i = 0; i < 40 && seen.length < 4; i++) {
      await page.keyboard.press("Tab");
      const info = await page.evaluate(() => {
        const e = document.activeElement as HTMLElement;
        const inBar = e.closest('[data-slot="filter-bulk-bar"]') !== null;
        const cs = getComputedStyle(e);
        return {
          inBar,
          name: e.textContent?.trim() ?? "",
          outline: cs.outlineStyle,
          width: parseFloat(cs.outlineWidth),
        };
      });
      if (info.inBar) {
        expect(info.outline).not.toBe("none");
        expect(info.width).toBeGreaterThan(0);
        seen.push(info.name);
      }
    }
    expect(seen).toEqual(["Clear selection", "Approve", "Quarantine", "Block"]);
  });
});

test.describe("filter-bulk P7 G-21 G-85 coarse pointer targets", () => {
  test("row checkboxes are at least 44px and rows at least 48px", async ({
    browser,
  }) => {
    const context = await browser.newContext({
      ...COARSE_CONTEXT_OPTIONS,
      viewport: { width: 1064, height: 900 },
    });
    const page = await context.newPage();
    try {
      await open(page, "interactive", { content: 1000, pointer: "coarse" });
      // The hit area is larger than the drawn box: a point 21px from the centre still reaches the checkbox.
      const hits = await rowCheckbox(page, "lodash-es 4.17.22").evaluate(
        (el) => {
          const r = el.getBoundingClientRect();
          const cx = r.x + r.width / 2;
          const cy = r.y + r.height / 2;
          return [
            [0, 21],
            [0, -21],
            [21, 0],
            [-21, 0],
          ].map(([dx, dy]) => {
            const hit = document.elementFromPoint(cx + dx!, cy + dy!);
            return hit === el || el.contains(hit) || !!hit?.contains(el);
          });
        },
      );
      expect(hits).toEqual([true, true, true, true]);
      const rowH = (await box(slot(page, "table-row"))).height;
      expect(rowH).toBeGreaterThanOrEqual(48);
    } finally {
      await context.close();
    }
  });
});

test.describe("filter-bulk P8 axe", () => {
  for (const theme of ["light", "dark"] as const) {
    for (const state of [
      "no-selection",
      "interactive",
      "page-selected",
      "all-matching",
      "no-permission",
      "loading",
    ]) {
      test(`${state} [${theme}] has no violations`, async ({ page }) => {
        await open(page, state, { content: 1000, theme });
        const results = await new AxeBuilder({ page })
          .include(".harness .state")
          .analyze();
        expect(
          results.violations.map(
            (v) =>
              `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(" | ")}`,
          ),
        ).toEqual([]);
      });
    }
  }
});

test.describe("filter-bulk P9 contrast pairs of 5.3", () => {
  const luminance = ([r, g, b]: number[]) => {
    const f = (c: number) => {
      const s = (c as number) / 255;
      return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
    };
    return (
      0.2126 * f(r as number) +
      0.7152 * f(g as number) +
      0.0722 * f(b as number)
    );
  };
  const ratio = (a: number[], b: number[]) => {
    const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [
      number,
      number,
    ];
    return (hi + 0.05) / (lo + 0.05);
  };
  for (const theme of ["light", "dark"] as const) {
    test(`text and outline pairs pass [${theme}]`, async ({ page }) => {
      await open(page, "page-selected", { content: 1000, theme });
      const pairs = await page.evaluate(() => {
        const rgb = (v: string) =>
          (v.match(/[\d.]+/g) ?? []).slice(0, 4).map(Number);
        const bgOf = (el: Element): number[] => {
          for (let n: Element | null = el; n; n = n.parentElement) {
            const c = rgb(getComputedStyle(n).backgroundColor);
            if (c.length === 3 || (c.length === 4 && (c[3] as number) > 0.99))
              return c.slice(0, 3);
          }
          return [255, 255, 255];
        };
        const fg = (el: Element) => rgb(getComputedStyle(el).color).slice(0, 3);
        const q = (s: string) => document.querySelector(s) as HTMLElement;
        const count = q('[data-slot="bulk-bar-count"]');
        const link = q('[data-slot="bulk-bar-select-all"]');
        const block = [...document.querySelectorAll("button")].find(
          (b) => b.textContent === "Block",
        ) as HTMLElement;
        const row = q('[data-slot="table-row"][data-selected]');
        const rowText = row.querySelector('[data-slot="table-cell"]') ?? row;
        return {
          count: [fg(count), bgOf(count)],
          link: [fg(link), bgOf(link)],
          block: [fg(block), bgOf(block)],
          blockEdge: [
            rgb(getComputedStyle(block).borderTopColor).slice(0, 3),
            bgOf(block),
          ],
          row: [fg(rowText), bgOf(rowText)],
        };
      });
      expect(ratio(pairs.count[0]!, pairs.count[1]!)).toBeGreaterThanOrEqual(
        4.5,
      );
      expect(ratio(pairs.link[0]!, pairs.link[1]!)).toBeGreaterThanOrEqual(4.5);
      expect(ratio(pairs.block[0]!, pairs.block[1]!)).toBeGreaterThanOrEqual(
        4.5,
      );
      expect(
        ratio(pairs.blockEdge[0]!, pairs.blockEdge[1]!),
      ).toBeGreaterThanOrEqual(3);
      expect(ratio(pairs.row[0]!, pairs.row[1]!)).toBeGreaterThanOrEqual(4.5);
    });
  }
});

test.describe("filter-bulk P10 lint", () => {
  test("no-jsx-literal, no-raw-color and the other kurra rules are clean", () => {
    const out = execFileSync(
      "npx",
      ["eslint", "--max-warnings=0", "src/components/filter-bulk"],
      { encoding: "utf8" },
    );
    expect(out).toBe("");
  });
});

test.describe("filter-bulk P11 full flow: Registry Packages, Block all matching", () => {
  test("header tick, Select all matching, Block, confirm, toast, Undo, focus", async ({
    page,
  }) => {
    await open(page, "flow", { content: 1000 });
    await expect(page.getByText("1,284 versions")).toBeVisible();
    await page
      .getByRole("checkbox", { name: "Select all rows on this page" })
      .click();
    await expect(bar(page)).toContainText("5 selected on this page");
    await page
      .getByRole("button", { name: "Select all 1,284 matching" })
      .click();
    await expect(bar(page)).toContainText(
      "All 1,284 matching versions selected",
    );
    await page.getByRole("button", { name: "Block", exact: true }).click();
    const dialog = page.getByRole("alertdialog", {
      name: "Block 1,284 versions?",
    });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole("button", { name: "Cancel" })).toBeFocused();
    await dialog.getByRole("button", { name: "Block 1,284 versions" }).click();
    const item = page.locator('[data-slot="toast-item"]');
    await expect(item).toContainText("Blocked 1,284 versions");
    await expect(bar(page)).toHaveCount(0);
    await expect(rowCheckbox(page, "lodash-es 4.17.22")).toBeFocused();
    await item.getByRole("button", { name: "Undo" }).click();
    await expect(item).toHaveCount(0);
  });

  test("a page selection: Approve changes the rows and Undo restores them", async ({
    page,
  }) => {
    await open(page, "flow", { content: 1000 });
    await rowCheckbox(page, "lodash-es 4.17.22").click();
    await rowCheckbox(page, "left-pad-ng 2.3.0").click();
    await page.getByRole("button", { name: "Approve" }).click();
    await expect(
      page.locator('[data-slot="toast-item"]').getByText("Approved 2 versions"),
    ).toBeVisible();
    const body = page.locator('[data-slot="table-body"]');
    await expect(body.getByText("Allowed")).toHaveCount(2);
    await page
      .locator('[data-slot="toast-item"]')
      .getByRole("button", { name: "Undo" })
      .click();
    await expect(body.getByText("Allowed")).toHaveCount(0);
    await expect(body.getByText("Quarantined")).toHaveCount(5);
  });
});

test.describe("filter-bulk P12 changing a filter clears the selection", () => {
  test("at a short height the toolbar stays; choosing Ecosystem clears, focus stays on the filter", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1064, height: 450 });
    await page.goto(
      `/?${new URLSearchParams({ c: SLUG, s: "flow", theme: "light", w: "1032", cw: "1000" })}`,
    );
    await page.waitForFunction(() => window.__KURRA_READY__ === true);
    await rowCheckbox(page, "lodash-es 4.17.22").click();
    await expect(bar(page)).toHaveAttribute("data-variant", "docked");
    const filter = page.getByRole("button", {
      name: "Ecosystem: npm",
      exact: true,
    });
    await filter.click();
    await page.getByRole("menuitemradio", { name: "PyPI" }).click();
    await expect(bar(page)).toHaveCount(0);
    await expect(rowCheckbox(page, "lodash-es 4.17.22")).not.toBeChecked();
    await expect(
      page.getByRole("button", { name: "Ecosystem: PyPI", exact: true }),
    ).toBeFocused();
  });
});

test.describe("filter-bulk P13 phone 390x844", () => {
  test("docked bar, Actions menu, Approve, one toast, and the polite region holds only the count", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(
      `/?${new URLSearchParams({ c: SLUG, s: "flow", theme: "light", w: "358", cw: "326" })}`,
    );
    await page.waitForFunction(() => window.__KURRA_READY__ === true);
    // Under 720 the select column is hidden until the Select toggle turns selecting on.
    await page.getByRole("button", { name: "Select", exact: true }).click();
    await rowCheckbox(page, "lodash-es 4.17.22").click();
    await expect(bar(page)).toHaveAttribute("data-variant", "docked");
    await bar(page).getByRole("button", { name: "Actions" }).click();
    await expect(page.getByRole("menuitem", { name: "Block" })).toBeVisible();
    await page.keyboard.press("Escape");
    await bar(page).getByRole("button", { name: "Approve" }).click();
    const item = page.locator('[data-slot="toast-item"]');
    await expect(item).toHaveCount(1);
    await expect(item).toContainText("Approved 1 version");
    const polite = await slot(page, "live-region-polite").innerText();
    expect(polite).not.toContain("Approved");
    expect(polite).toMatch(/^(|1 selected on this page)$/);
  });
});

test.describe("filter-bulk toolbar beside table.css", () => {
  test("stacked (under 480) the search field keeps its height with table.css loaded", async ({
    page,
  }) => {
    await open(page, "no-selection", { content: 328 });
    expect((await box(slot(page, "search-field"))).height).toBeGreaterThan(20);
  });
});
