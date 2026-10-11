import fs from "node:fs";
import http from "node:http";
import path from "node:path";
import type { AddressInfo } from "node:net";

import { expect, test, type Browser, type Page } from "@playwright/test";
import pixelmatch from "pixelmatch";
import { PNG } from "pngjs";

import {
  CONTEXT_OPTIONS,
  COARSE_CONTEXT_OPTIONS,
  SCREENSHOT_OPTIONS,
} from "../support/chromium";
import {
  expectNoAxeViolations,
  openState,
  visualSuite,
} from "../support/visual";

visualSuite("radio");

const SLUG = "radio";
const row = (page: Page) => page.locator('[data-slot="radio-row"]');
const circle = (page: Page) => page.locator('[data-slot="radio"]');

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
    const s = (v ?? 0) / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
};
const ratio = (a: number[], b: number[]) => {
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return (hi! + 0.05) / (lo! + 0.05);
};

test.describe("radio group: the Delete scope and Credential type panels match the specimen", () => {
  // The specimen draws these two groups outside its .state cells, so the reference tooling cannot capture them.
  // This case loads the specimen page itself (built under .visual/ds by the visual suite) and diffs each panel.
  const DS = path.resolve(".visual/ds/dist/component-spec.html");
  const FONTS = ["geist", "geist-mono"];

  async function serveSpecimen() {
    const server = http.createServer((req, res) => {
      const url = decodeURIComponent((req.url ?? "/").split("?")[0] ?? "/");
      let file: string | null = url === "/component-spec.html" ? DS : null;
      const m = /^\/__fonts__\/([^/]+)\/files\/([^/]+)$/.exec(url);
      if (m?.[1] && m[2])
        file = path.resolve("node_modules/@fontsource", m[1], "files", m[2]);
      if (!file || !fs.existsSync(file)) return void res.writeHead(404).end();
      res.writeHead(200, {
        "content-type": file.endsWith(".woff2") ? "font/woff2" : "text/html",
      });
      fs.createReadStream(file).pipe(res);
    });
    await new Promise<void>((r) => server.listen(0, "127.0.0.1", () => r()));
    return {
      url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`,
      close: () => server.close(),
    };
  }

  function fontCss() {
    let css = "";
    for (const pkg of FONTS)
      for (const w of pkg === "geist" ? ["400", "500", "600"] : ["400", "500"])
        css += fs
          .readFileSync(
            path.resolve("node_modules/@fontsource", pkg, `${w}.css`),
            "utf8",
          )
          .replaceAll("url(./files/", `url(/__fonts__/${pkg}/files/`);
    return css;
  }

  async function specimenPanels(
    browser: Browser,
    theme: "light" | "dark",
    width: number,
  ) {
    const server = await serveSpecimen();
    const context = await browser.newContext({
      ...CONTEXT_OPTIONS,
      viewport: { width: 1600, height: 1000 },
    });
    try {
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
      await page.goto(`${server.url}/component-spec.html`);
      await page.addStyleTag({ content: fontCss() });
      await page.evaluate(
        ({ w, t }) => {
          const st = document.createElement("style");
          st.textContent =
            ".hero,.ctl,.layout{display:none!important}#ref-root{margin:0;padding:0;width:max-content}#ref-root>article{margin:0}#ref-root .cmp{padding:0!important;border:0!important;gap:0!important}#ref-root .cmp-h,#ref-root .viol,#ref-root .top-rules{display:none!important}#ref-root .stage-wrap{max-width:none!important;flex:none}";
          document.head.appendChild(st);
          const root = document.createElement("div");
          root.id = "ref-root";
          document.body.appendChild(root);
          root.appendChild(document.getElementById("c-radio")!);
          document
            .querySelectorAll<HTMLElement>("#c-radio .stage-wrap")
            .forEach((s) => (s.style.width = `${w + 2}px`));
          document.documentElement.dataset.theme = t;
          window.dispatchEvent(new Event("resize"));
        },
        { w: width, t: theme },
      );
      await page.evaluate(async () => {
        await document.fonts.ready;
        await new Promise((r) =>
          requestAnimationFrame(() => requestAnimationFrame(r)),
        );
      });
      const panels = page.locator("#c-radio .x-select-row fieldset");
      await expect(panels).toHaveCount(2);
      const shots: Buffer[] = [];
      for (let i = 0; i < 2; i++)
        shots.push(await panels.nth(i).screenshot(SCREENSHOT_OPTIONS));
      return shots;
    } finally {
      await context.close();
      server.close();
    }
  }

  for (const theme of ["light", "dark"] as const) {
    for (const width of [360, 840, 1280]) {
      for (const [i, name] of [
        [0, "Delete scope"],
        [1, "Credential type"],
      ] as const) {
        // Under 480 the horizontal group stacks (RAD-08); the specimen row does not, by contract.
        const stacks = i === 1 && width < 480;
        test(`${name} panel [${theme}, ${width}px]${stacks ? " stacks under 480 (RAD-08)" : ""}`, async ({
          browser,
        }, testInfo) => {
          test.setTimeout(120_000);
          test.skip(!fs.existsSync(DS), "specimen page not built");
          const refs = await specimenPanels(browser, theme, width);
          const context = await browser.newContext({
            ...CONTEXT_OPTIONS,
            viewport: { width: Math.max(width + 64, 480), height: 900 },
          });
          const page = await context.newPage();
          try {
            // cw: the specimen row spans the stage content box (stage width minus 32).
            await page.goto(
              `/?${new URLSearchParams({ c: SLUG, s: "groups", theme, w: String(width), cw: String(width - 32) })}`,
            );
            await page.waitForFunction(
              () =>
                (window as unknown as { __KURRA_READY__?: boolean })
                  .__KURRA_READY__ === true,
            );
            await page.evaluate(() => document.fonts.ready);
            const ours = await page
              .locator(".harness .state fieldset")
              .nth(i)
              .screenshot(SCREENSHOT_OPTIONS);
            const a = PNG.sync.read(ours);
            const b = PNG.sync.read(refs[i]!);
            fs.mkdirSync(".visual/out/radio", { recursive: true });
            const tag = `groups-${i}.${theme}.${width}`;
            fs.writeFileSync(`.visual/out/radio/${tag}.actual.png`, ours);
            fs.writeFileSync(
              `.visual/out/radio/${tag}.reference.png`,
              refs[i]!,
            );
            if (stacks) {
              // Stacked: same width, taller than the specimen row.
              expect(a.height).toBeGreaterThan(b.height);
              return;
            }
            expect([a.width, a.height], "panel size").toEqual([
              b.width,
              b.height,
            ]);
            const diff = new PNG({ width: a.width, height: a.height });
            const n = pixelmatch(a.data, b.data, diff.data, a.width, a.height, {
              threshold: 0.1,
            });
            fs.writeFileSync(
              `.visual/out/radio/${tag}.diff.png`,
              PNG.sync.write(diff),
            );
            testInfo.annotations.push({
              type: "diff-px",
              description: String(n),
            });
            expect(n, `${tag} differing px`).toBeLessThanOrEqual(25);
          } finally {
            await context.close();
          }
        });
      }
    }
  }
});

test.describe("radio browser behavior", () => {
  // P1 RAD-08: a horizontal group stacks under 480 (vp content box), stays a row at 480.
  for (const [stage, stacked] of [
    [511, true],
    [512, false],
  ] as const) {
    test(`P1 RAD-08 [viewport]: vp ${stage - 32} ${stacked ? "stacks" : "stays horizontal"}`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: stage + 64, height: 900 });
      await openState(page, {
        slug: SLUG,
        stateId: "horizontal",
        width: stage,
      });
      const [a, b] = await row(page).all();
      const ya = (await a!.boundingBox())!.y;
      const yb = (await b!.boundingBox())!.y;
      if (stacked) expect(yb).toBeGreaterThan(ya);
      else expect(yb).toBe(ya);
    });
  }

  // P2 G-21 G-85: row 32 / 28 / 44 (--control-h), circle 16.
  for (const [density, touch, h] of [
    ["comfortable", false, 32],
    ["compact", false, 28],
    ["comfortable", true, 44],
  ] as const) {
    test(`P2 G-21 [viewport]: row height ${h} (${density}${touch ? ", coarse" : ""}), circle 16`, async ({
      browser,
    }) => {
      const context = await browser.newContext(
        touch ? COARSE_CONTEXT_OPTIONS : {},
      );
      const page = await context.newPage();
      try {
        await openState(page, { slug: SLUG, stateId: "default", density });
        expect((await row(page).boundingBox())!.height).toBe(h);
        const c = (await circle(page).boundingBox())!;
        expect([c.width, c.height]).toEqual([16, 16]);
      } finally {
        await context.close();
      }
    });
  }

  test("P2 G-21 [viewport]: coarse pointer gap is space-3", async ({
    browser,
  }) => {
    const context = await browser.newContext(COARSE_CONTEXT_OPTIONS);
    const page = await context.newPage();
    try {
      await openState(page, { slug: SLUG, stateId: "default" });
      expect(
        await row(page).evaluate((el) => getComputedStyle(el).columnGap),
      ).toBe("12px");
    } finally {
      await context.close();
    }
  });

  // P3 RAD-05: circle and row boxes are identical in every state (G-83), and selection changes shape.
  test("P3 RAD-05 [visual]: circle and row box constant across states", async ({
    page,
  }) => {
    const boxes: string[] = [];
    for (const s of ["default", "selected", "error", "disabled"]) {
      await openState(page, { slug: SLUG, stateId: s });
      const c = (await circle(page).boundingBox())!;
      const r = (await row(page).boundingBox())!;
      boxes.push(`${c.width}x${c.height} ${r.height}`);
    }
    expect(new Set(boxes).size).toBe(1);
    await openState(page, { slug: SLUG, stateId: "selected" });
    const dot = await page.locator('[data-slot="radio-circle"]').boundingBox();
    expect([dot!.width, dot!.height]).toEqual([8, 8]);
    const c = (await circle(page).boundingBox())!;
    // dot centered by inset, no transform (G-87)
    expect(dot!.x - c.x).toBe(4);
    expect(dot!.y - c.y).toBe(4);
    await openState(page, { slug: SLUG, stateId: "default" });
    await expect(page.locator('[data-slot="radio-circle"]')).toHaveCount(0);
  });

  test("P3 RAD-05 [visual]: description wraps and never truncates (G-69); rows keep their height with a description", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 400, height: 900 });
    await openState(page, { slug: SLUG, stateId: "compound", width: 336 });
    const rows = await row(page).all();
    expect((await rows[0]!.boundingBox())!.height).toBeGreaterThanOrEqual(44);
    const overflow = await page.evaluate(() =>
      [
        ...document.querySelectorAll<HTMLElement>(
          '[data-slot="radio-description"]',
        ),
      ].some((e) => e.scrollWidth > e.clientWidth),
    );
    expect(overflow).toBe(false);
  });

  // P4 G-07 G-08: forced colors and prefers-contrast.
  test("P4 G-08 [visual]: forced colors keep the ring and dot visible", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, { slug: SLUG, stateId: "selected" });
    const s = await page.evaluate(() => {
      const c = document.querySelector('[data-slot="radio"]')!;
      const d = document.querySelector('[data-slot="radio-circle"]')!;
      const cs = getComputedStyle(c);
      const ds = getComputedStyle(d);
      return {
        border: cs.borderTopColor,
        fill: cs.backgroundColor,
        dot: ds.backgroundColor,
        adjust: ds.forcedColorAdjust,
      };
    });
    // The dot keeps its own fill (not forced to the canvas) and differs from the circle fill and the ring.
    expect(s.adjust).toBe("none");
    expect(s.dot).not.toBe("rgba(0, 0, 0, 0)");
    expect(s.dot).not.toBe(s.fill);
    expect(s.border).not.toBe(s.fill);
  });

  test("P4 G-07 [visual]: prefers-contrast more draws a 3px focus ring", async ({
    page,
  }) => {
    await page.emulateMedia({ contrast: "more" });
    await openState(page, { slug: SLUG, stateId: "default" });
    await page.keyboard.press("Tab");
    await expect(circle(page)).toBeFocused();
    expect(
      await circle(page).evaluate((el) => getComputedStyle(el).outlineWidth),
    ).toBe("3px");
  });

  // P5 G-27: Tab ring on the circle, 2px, offset 2px; a mouse click draws none.
  test("P5 G-27 [keyboard]: Tab ring is 2px with offset 2px on the circle", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default" });
    await page.keyboard.press("Tab");
    await expect(circle(page)).toBeFocused();
    const o = await circle(page).evaluate((el) => {
      const s = getComputedStyle(el);
      return [s.outlineWidth, s.outlineStyle, s.outlineOffset];
    });
    expect(o).toEqual(["2px", "solid", "2px"]);
  });

  test("P5 G-27 [keyboard]: a pointer click does not draw the ring", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default" });
    await row(page).click();
    await expect(circle(page)).toBeFocused();
    expect(
      await circle(page).evaluate((el) => getComputedStyle(el).outlineStyle),
    ).toBe("none");
  });

  test("P5 G-95 [keyboard]: the ring is not clipped by the row", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "compound" });
    await page.keyboard.press("Tab");
    const clip = await page.evaluate(() => {
      const el = document.querySelector<HTMLElement>(
        '[data-slot="radio-row"]',
      )!;
      const s = getComputedStyle(el);
      return [s.overflow, getComputedStyle(el.parentElement!).overflow];
    });
    expect(clip).toEqual(["visible", "visible"]);
  });

  // P6 G-32: reduced motion 0ms; otherwise the fast duration.
  test("P6 G-32 [visual]: transitions are 0ms under reduced motion and --dur-fast otherwise", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "default" });
    const dur = () =>
      circle(page).evaluate((el) => getComputedStyle(el).transitionDuration);
    expect(await dur()).toBe("0s");
    await page.emulateMedia({ reducedMotion: "no-preference" });
    expect(await dur()).toBe("0.1s");
  });

  // P7 RAD-05 [contrast]: section 5.3 pairs, both themes.
  for (const theme of ["light", "dark"] as const) {
    test(`P7 RAD-05 [contrast]: edge, ring and text pairs [${theme}]`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "groups", theme });
      const c = await page.evaluate(() => {
        const cs = getComputedStyle(document.documentElement);
        const g = (n: string) => cs.getPropertyValue(n).trim();
        return {
          surface: g("--bg-surface"),
          edge: g("--border-control"),
          brand: g("--brand"),
          fg: g("--fg-default"),
          muted: g("--fg-muted"),
        };
      });
      const surface = await rgbOf(page, c.surface);
      expect(ratio(await rgbOf(page, c.edge), surface)).toBeGreaterThanOrEqual(
        3,
      );
      expect(ratio(await rgbOf(page, c.brand), surface)).toBeGreaterThanOrEqual(
        4.5,
      );
      expect(ratio(await rgbOf(page, c.fg), surface)).toBeGreaterThanOrEqual(
        4.5,
      );
      expect(ratio(await rgbOf(page, c.muted), surface)).toBeGreaterThanOrEqual(
        4.5,
      );
    });
  }

  // P8: every visual state is axe-scanned by the suite; the behavioral states are scanned here, both themes.
  for (const theme of ["light", "dark"] as const) {
    for (const s of ["compound", "unavailable", "horizontal", "groups"]) {
      test(`P8 axe [axe]: ${s} [${theme}]`, async ({ page }) => {
        await openState(page, { slug: SLUG, stateId: s, theme });
        await expectNoAxeViolations(page);
      });
    }
  }

  // RAD-03 in the browser: real Tab order and arrow selection, Home and End.
  test("RAD-03 [keyboard]: one Tab stop, arrows and Home/End select, unavailable keeps focus", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "unavailable" });
    await page.keyboard.press("Tab");
    const names = page.getByRole("radio");
    await expect(names.nth(0)).toBeFocused();
    await page.keyboard.press("ArrowDown");
    await expect(names.nth(1)).toBeFocused();
    await expect(names.nth(0)).toHaveAttribute("aria-checked", "true");
    await expect(names.nth(1)).toHaveAttribute("aria-checked", "false");
    await expect(page.getByRole("tooltip")).toContainText(
      "Requires credentials:write",
    );
    await page.keyboard.press("ArrowDown");
    await expect(names.nth(2)).toBeFocused();
    await expect(names.nth(2)).toHaveAttribute("aria-checked", "true");
    await page.keyboard.press("Home");
    await expect(names.nth(0)).toBeFocused();
    await expect(names.nth(0)).toHaveAttribute("aria-checked", "true");
    await page.keyboard.press("End");
    await expect(names.nth(2)).toBeFocused();
    await expect(names.nth(2)).toHaveAttribute("aria-checked", "true");
    await page.keyboard.press("Tab");
    await expect(names.nth(2)).not.toBeFocused();
  });
});
