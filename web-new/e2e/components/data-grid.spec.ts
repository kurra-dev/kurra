import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";

import { expect, test, type Browser, type Page } from "@playwright/test";

import { CONTEXT_OPTIONS, SCREENSHOT_OPTIONS } from "../support/chromium";
import { DEFECTS } from "../../src/components/data-grid/data-grid.defects";
import { referencePaths } from "../support/manifest";
import {
  expectMatchesSpec,
  expectNoAxeViolations,
  visualSuite,
  type Theme,
} from "../support/visual";

visualSuite("data-grid");

// The specimen draws its grids in ~400px cells. GRD-07 makes anything under 720 the table form, so the grid form is
// compared against the same specimen HTML recaptured in a single full-width column (`.x-data1-cols` set to 1fr).
const SPECIMEN = path.resolve(".visual/ds/dist/component-spec.html");
const HOST = "http://specimen.test";
const WIDTHS = [840, 1280];
const THEMES: Theme[] = ["light", "dark"];

type Wide = {
  id: string;
  label: string;
  interaction?: "active";
  /** Specimen selectors removed before the capture (the state renders only the matching part). */
  hide?: string;
};
const WIDE: Wide[] = [
  {
    id: "matrix-grid-wide",
    label: "matrix grid: arrow keys move, Space toggles (script-driven)",
  },
  {
    id: "selection-grid-wide",
    label: "selection grid: range, resize, chooser",
    interaction: "active",
  },
  {
    id: "selection-grid-only-wide",
    label: "selection grid: range, resize, chooser",
    interaction: "active",
    hide: ".x-data1-pop",
  },
  {
    id: "chooser-wide",
    label: "selection grid: range, resize, chooser",
    hide: ".x-data1-grid, .x-data1-gstat",
  },
  { id: "editing-cell-wide", label: "editing cell" },
];

const FONTS = [
  ["geist", ["400", "500", "600"]],
  ["geist-mono", ["400", "500"]],
] as const;

function fontCss(): string {
  let css = "";
  for (const [pkg, weights] of FONTS)
    for (const w of weights)
      css +=
        fs
          .readFileSync(
            path.resolve("node_modules", "@fontsource", pkg, `${w}.css`),
            "utf8",
          )
          .replaceAll("url(./files/", `url(${HOST}/__fonts__/${pkg}/files/`) +
        "\n";
  return css;
}

async function captureWide(
  browser: Browser,
  spec: Wide,
  theme: Theme,
  width: number,
) {
  const context = await browser.newContext({
    ...CONTEXT_OPTIONS,
    viewport: { width: 1600, height: 1000 },
  });
  await context.route(`${HOST}/**`, async (route) => {
    const url = new URL(route.request().url());
    const font = /^\/__fonts__\/([^/]+)\/files\/([^/]+)$/.exec(url.pathname);
    if (url.pathname === "/component-spec.html")
      return route.fulfill({ path: SPECIMEN, contentType: "text/html" });
    if (font?.[1] && font[2])
      return route.fulfill({
        path: path.resolve(
          "node_modules",
          "@fontsource",
          font[1],
          "files",
          font[2],
        ),
      });
    return route.abort();
  });
  await context.route(/fonts\.(googleapis|gstatic)\.com/, (r) => r.abort());
  await context.addInitScript(
    ({ w }) =>
      localStorage.setItem(
        "kurra-spec",
        JSON.stringify({
          theme: "light",
          contrast: "normal",
          density: "comfortable",
          vp: "custom",
          w,
          h: 800,
          viol: false,
        }),
      ),
    { w: width },
  );
  const page = await context.newPage();
  await page.goto(`${HOST}/component-spec.html`, { waitUntil: "load" });
  await page.addStyleTag({ content: fontCss() });
  await page.evaluate(
    ({ label, theme: t, w, hide }) => {
      const st = document.createElement("style");
      st.textContent = `.hero,.ctl,.layout{display:none!important}
#ref-root{margin:0;padding:0;width:max-content}
#ref-root>article{display:none;margin:0}
#ref-root>article.ref-current{display:grid}
#ref-root .cmp{padding:0!important;border:0!important;gap:0!important}
#ref-root .cmp-h,#ref-root .viol,#ref-root .top-rules{display:none!important}
#ref-root .stage-wrap{max-width:none!important;flex:none}
#ref-root .x-data1-cols{grid-template-columns:1fr!important}${
        hide
          ? `\n#ref-root ${hide
              .split(",")
              .map((h) => h.trim())
              .join(", #ref-root ")}{display:none!important}`
          : ""
      }`;
      document.head.appendChild(st);
      const root = document.createElement("div");
      root.id = "ref-root";
      document.body.appendChild(root);
      const art = document.getElementById("c-data-grid");
      if (!art) throw new Error("no article#c-data-grid");
      root.appendChild(art);
      art.classList.add("ref-current");
      art.querySelectorAll<HTMLElement>(".stage-wrap").forEach((wrap) => {
        wrap.style.width = `${w + 2}px`;
      });
      window.dispatchEvent(new Event("resize"));
      document.documentElement.setAttribute("data-theme", t);
      document.body.setAttribute("data-density", "comfortable");
      const target = [...art.querySelectorAll<HTMLElement>(".state")].find(
        (s) =>
          [...s.children].some(
            (c) =>
              c.classList.contains("lbl") &&
              (c.textContent ?? "").replace(/\s+/g, " ").trim() === label,
          ),
      );
      if (!target) throw new Error(`no state ${label}`);
      target.setAttribute("data-ref-target", "");
      const lbl = [...target.children].find((c) =>
        c.classList.contains("lbl"),
      ) as HTMLElement;
      lbl.style.visibility = "hidden";
      document.querySelectorAll<HTMLElement>(".state").forEach((n) => {
        if (n !== target && !target.contains(n)) n.style.visibility = "hidden";
      });
    },
    { label: spec.label, theme, w: width, hide: spec.hide },
  );
  await page.evaluate(async () => {
    await document.fonts.ready;
    await new Promise<void>((r) =>
      requestAnimationFrame(() => requestAnimationFrame(() => r())),
    );
  });
  const box = await page.evaluate(() => {
    const r = document
      .querySelector("[data-ref-target]")
      ?.getBoundingClientRect();
    if (!r) throw new Error("no target");
    return {
      width: Number(r.width.toFixed(3)),
      height: Number(r.height.toFixed(3)),
    };
  });
  const ref = referencePaths("data-grid", spec.id, theme, width);
  fs.mkdirSync(path.dirname(ref.png), { recursive: true });
  await page
    .locator("[data-ref-target]")
    .screenshot({ path: ref.png, ...SCREENSHOT_OPTIONS });
  fs.writeFileSync(
    ref.json,
    JSON.stringify({
      slug: "data-grid",
      id: spec.id,
      label: spec.label,
      theme,
      width,
      cellWidth: box.width,
      cellHeight: box.height,
    }),
  );
  await context.close();
}

test.describe("data-grid grid form against the specimen in one column", () => {
  for (const spec of WIDE)
    for (const theme of THEMES)
      for (const width of WIDTHS)
        test(`${spec.id} ${theme} ${width}`, async ({ browser }, testInfo) => {
          await captureWide(browser, spec, theme, width);
          const context = await browser.newContext({
            ...testInfo.project.use,
            viewport: { width: width + 64, height: 900 },
          });
          const page = await context.newPage();
          try {
            const metrics = await expectMatchesSpec(page, testInfo, {
              slug: "data-grid",
              stateId: spec.id,
              theme,
              width,
              interaction: spec.interaction ?? null,
              mask: ["svg.lucide"],
              knownSpecDefect: DEFECTS[spec.id],
            });
            expect(metrics.width).toBeGreaterThan(700);
          } finally {
            await context.close();
          }
        });
});

// ---------- browser behavior (contract section 13) ----------
// The cell takes the stage content width (as the specimen's single-column cell), so the grid sees a real container.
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
