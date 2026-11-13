import { execFileSync } from "node:child_process";

import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { CONTEXT_OPTIONS } from "../support/chromium";
import { openState } from "../support/visual";

const SLUG = "command-palette";
const FAMILIES = [
  "open-empty",
  "typing-packages",
  "loading-packages",
  "no-results",
  "search-error",
] as const;
type Theme = "light" | "dark";
const THEMES: Theme[] = ["light", "dark"];

// ---------------------------------------------------------------------------------------------------------------
// Browser cases (P1 to P12): the real CommandPalette mounted through the overlay stack in the `live` state.
// ---------------------------------------------------------------------------------------------------------------
const panel = (page: Page) => page.locator('[data-slot="command-palette"]');
const box = (page: Page) =>
  page.locator('[data-slot="command-palette-input"] input');
const optionsOf = (page: Page) => page.getByRole("option");

async function openLive(
  page: Page,
  {
    viewport = { width: 1000, height: 800 },
    theme = "light" as Theme,
    stateId = "live",
    short = false,
  } = {},
) {
  await page.setViewportSize(viewport);
  await openState(page, { slug: SLUG, stateId, theme, width: 840 });
  if (short) {
    // The shell writes data-short on the overlay root (R-23); the harness has no shell.
    await page.evaluate(() =>
      document
        .querySelector("[data-overlay-root]")!
        .setAttribute("data-short", ""),
    );
  }
  await page.getByRole("button", { name: "Open command palette" }).click();
  await expect(panel(page)).toBeVisible();
  await page.waitForFunction(
    () =>
      getComputedStyle(document.querySelector('[data-slot="command-palette"]')!)
        .opacity === "1",
  );
  await expect(box(page)).toBeFocused();
}

const rectOf = (page: Page, selector: string) =>
  page
    .locator(selector)
    .first()
    .evaluate((el) => {
      const r = el.getBoundingClientRect();
      return {
        x: r.x,
        y: r.y,
        w: r.width,
        h: r.height,
        b: r.bottom,
        r: r.right,
      };
    });

test.describe("command-palette browser behavior", () => {
  test("P1 CMD-04 [viewport]: a 640px panel at 15dvh from 480 wide, a full-width sheet with a 56px input under 480, no horizontal scroll", async ({
    page,
  }) => {
    // 1366x600: the full 640px panel, top at 15dvh (90px).
    await openLive(page, { viewport: { width: 1366, height: 600 } });
    let r = await rectOf(page, '[data-slot="command-palette"]');
    expect(r.w).toBe(640);
    expect(r.y).toBeCloseTo(90, 0);
    expect(r.x + r.w / 2).toBeCloseTo(683, 0);
    await page.keyboard.press("Escape");
    await expect(panel(page)).toHaveCount(0);

    // 480: centered, 100% minus 32px; 479: a sheet flush with the top and both sides.
    await page.setViewportSize({ width: 480, height: 800 });
    await page.getByRole("button", { name: "Open command palette" }).click();
    await expect(panel(page)).toBeVisible();
    r = await rectOf(page, '[data-slot="command-palette"]');
    expect(r.w).toBe(448);
    expect(r.x).toBe(16);
    expect(r.y).toBeGreaterThanOrEqual(48);
    expect(
      await page.evaluate(
        () =>
          getComputedStyle(
            document.querySelector('[data-slot="command-palette"]')!,
          ).borderTopLeftRadius,
      ),
    ).toBe("8px");
    await page.keyboard.press("Escape");
    await expect(panel(page)).toHaveCount(0);

    for (const viewport of [
      { width: 479, height: 800 },
      { width: 390, height: 844 },
      { width: 320, height: 568 },
    ]) {
      await page.setViewportSize(viewport);
      await page.getByRole("button", { name: "Open command palette" }).click();
      await expect(panel(page)).toBeVisible();
      await page.waitForFunction(
        () =>
          getComputedStyle(
            document.querySelector('[data-slot="command-palette"]')!,
          ).opacity === "1",
      );
      r = await rectOf(page, '[data-slot="command-palette"]');
      expect(r.x, `${viewport.width}: flush left`).toBe(0);
      expect(r.w, `${viewport.width}: full width`).toBe(viewport.width);
      expect(r.y, `${viewport.width}: flush top`).toBe(0);
      const cs = await panel(page).evaluate((el) => {
        const s = getComputedStyle(el);
        return {
          top: s.borderTopLeftRadius,
          bottom: s.borderBottomLeftRadius,
          borderTop: s.borderTopWidth,
        };
      });
      expect(cs).toEqual({ top: "0px", bottom: "8px", borderTop: "0px" });
      const input = await rectOf(page, '[data-slot="command-palette-input"]');
      expect(input.h, "sheet input row (specimen 56px; contract 44px)").toBe(
        56,
      );
      expect(
        await page.evaluate(() => {
          const root = document.querySelector("[data-overlay-root]")!;
          const p = document.querySelector('[data-slot="command-palette"]')!;
          const list = document.querySelector(
            '[data-slot="command-palette-list"]',
          )!.parentElement!;
          return (
            root.scrollWidth <= root.clientWidth &&
            p.scrollWidth <= p.clientWidth &&
            list.scrollWidth <= list.clientWidth
          );
        }),
      ).toBe(true);
      await page.keyboard.press("Escape");
      await expect(panel(page)).toHaveCount(0);
    }

    // 844x390 (a phone on its side): wider than 480, so the centered panel; it stays inside the viewport and the list scrolls.
    await page.setViewportSize({ width: 844, height: 390 });
    await page.getByRole("button", { name: "Open command palette" }).click();
    await expect(panel(page)).toBeVisible();
    r = await rectOf(page, '[data-slot="command-palette"]');
    expect(r.y).toBeGreaterThanOrEqual(48);
    expect(r.b).toBeLessThanOrEqual(390);
    const scroller = await page
      .locator('[data-slot="command-palette-list"]')
      .evaluate((el) => {
        const s = el.parentElement!;
        return {
          client: s.clientHeight,
          scroll: s.scrollHeight,
          overflow: getComputedStyle(s).overflowY,
        };
      });
    expect(scroller.overflow).toBe("auto");
    expect(scroller.scroll).toBeGreaterThan(scroller.client);
    await page.keyboard.press("Escape");
    await expect(panel(page)).toHaveCount(0);

    // Short sheet (data-short, under 500px tall and under 480 wide): the panel fills the height, the list scrolls.
    await page.setViewportSize({ width: 390, height: 400 });
    await page.evaluate(() =>
      document
        .querySelector("[data-overlay-root]")!
        .setAttribute("data-short", ""),
    );
    await page.getByRole("button", { name: "Open command palette" }).click();
    await expect(panel(page)).toBeVisible();
    r = await rectOf(page, '[data-slot="command-palette"]');
    expect(r.y).toBe(0);
    expect(r.h).toBe(400);
    expect(
      await page.evaluate(
        () =>
          getComputedStyle(
            document.querySelector('[data-slot="command-palette"]')!,
          ).borderBottomLeftRadius,
      ),
    ).toBe("0px");
    const short = await page
      .locator('[data-slot="command-palette-list"]')
      .evaluate((el) => {
        const s = el.parentElement!;
        return { client: s.clientHeight, scroll: s.scrollHeight };
      });
    expect(short.scroll).toBeGreaterThan(short.client);
    expect(
      await page.evaluate(() => {
        const root = document.querySelector("[data-overlay-root]")!;
        const p = document.querySelector('[data-slot="command-palette"]')!;
        const list = document.querySelector(
          '[data-slot="command-palette-list"]',
        )!.parentElement!;
        return (
          root.scrollWidth <= root.clientWidth &&
          p.scrollWidth <= p.clientWidth &&
          list.scrollWidth <= list.clientWidth
        );
      }),
    ).toBe(true);
  });

  test("P2 CMD-04 [visual]: the scrim and panel sit above the content, below toasts and tooltips, portaled to the document root", async ({
    page,
  }) => {
    await openLive(page);
    const layers = await page.evaluate(() => {
      const root = getComputedStyle(document.documentElement);
      const num = (name: string) => Number(root.getPropertyValue(name));
      const p = document.querySelector('[data-slot="command-palette"]')!;
      const scrim = document.querySelector(
        '[data-slot="overlay-stack-scrim"]',
      )!;
      const button = [...document.querySelectorAll("button")].find(
        (b) => b.textContent === "Open command palette",
      )!;
      const br = button.getBoundingClientRect();
      const hit = document.elementFromPoint(
        br.x + br.width / 2,
        br.y + br.height / 2,
      );
      return {
        panelZ: Number(getComputedStyle(p).zIndex),
        scrimZ: Number(getComputedStyle(scrim).zIndex),
        dialog: num("--z-dialog"),
        scrimToken: num("--z-scrim"),
        toast: num("--z-toast"),
        tooltip: num("--z-tooltip"),
        hitSlot: hit?.getAttribute("data-slot") ?? hit?.tagName,
        parentIsRoot:
          p.closest("[data-overlay-root]")?.parentElement === document.body,
      };
    });
    expect(layers.panelZ).toBe(layers.dialog);
    expect(layers.scrimZ).toBe(layers.scrimToken);
    expect(layers.scrimZ).toBeLessThan(layers.panelZ);
    expect(layers.panelZ).toBeLessThan(layers.toast);
    expect(layers.toast).toBeLessThan(layers.tooltip);
    expect(layers.hitSlot).toBe("overlay-stack-scrim");
    expect(layers.parentIsRoot).toBe(true);
  });

  test("P3 CMD state tables [visual]: every row is 36px on a fine pointer, in every state", async ({
    page,
  }) => {
    await openLive(page);
    await box(page).fill("up");
    await expect(optionsOf(page).first()).toBeVisible();
    for (const h of await optionsOf(page).evaluateAll((els) =>
      els.map((e) => e.getBoundingClientRect().height),
    )) {
      expect(h).toBe(36);
    }
    await box(page).fill("");
    await page.keyboard.press("End");
    const unavailable = page.getByRole("option", { name: /Invite member/ });
    expect((await unavailable.boundingBox())!.height).toBe(36);
    // The skeleton rows are 36px too (G-83), so nothing moves when results replace them.
    await box(page).fill("lodash");
    await expect(page.locator('[data-slot="skeleton"]').first()).toBeVisible({
      timeout: 3000,
    });
    const skeletonRows = await page
      .locator('[data-slot="skeleton"]')
      .evaluateAll((els) =>
        els.map((e) => e.parentElement!.getBoundingClientRect().height),
      );
    expect(skeletonRows.length).toBeGreaterThan(0);
    for (const h of skeletonRows) expect(h).toBe(36);
    await expect(page.getByRole("option", { name: /lodash-es/ })).toBeVisible();
  });

  test("P4 CMD-08 [visual]: package rows show mono name and version, the verdict pill, an ecosystem glyph and the Tenant chip", async ({
    page,
  }) => {
    await openLive(page);
    await box(page).fill("lod");
    const row = page.getByRole("option", { name: /lodash-es/ });
    await expect(row).toBeVisible();
    const info = await row.evaluate((el) => {
      const label = el.querySelector('[data-slot="command-palette-package"]')!;
      const pill = el.querySelector('[data-slot="verdict-pill"]')!;
      const tile = el.querySelector('[data-slot="ecosystem-tile"]')!;
      return {
        font: getComputedStyle(label).fontFamily,
        pill: pill.textContent,
        tile: tile.getAttribute("aria-label"),
        glyph: !!tile.querySelector("svg"),
        h: el.getBoundingClientRect().height,
        pillInside:
          el.getBoundingClientRect().right >=
          pill.getBoundingClientRect().right,
      };
    });
    expect(info.font.toLowerCase()).toContain("mono");
    expect(info.pill).toBe("Allowed");
    expect(info.tile).toBe("npm");
    expect(info.glyph).toBe(true);
    expect(info.h).toBe(36);
    expect(info.pillInside).toBe(true);
    await expect(
      page.locator('[data-slot="command-palette-footer"]'),
    ).toContainText("platform-team");
    await expect(
      page
        .getByRole("option", { name: /lodash 4/ })
        .locator('[data-slot="verdict-pill"]'),
    ).toHaveText("Quarantined");
  });

  test("P4 CMD-08 G-41 [visual]: a package name that does not fit is cut at the end and carries its full text as a title; one that fits carries none", async ({
    page,
  }) => {
    await openLive(page, { viewport: { width: 390, height: 844 } });
    await box(page).fill("lod");
    const long = page.getByRole("option", { name: /sirupsen/ });
    await expect(long).toBeVisible();
    const label = long.locator('[data-slot="command-palette-package"]');
    expect(await label.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(
      true,
    );
    await expect(label).toHaveAttribute(
      "title",
      "github.com/sirupsen/logrus v1.9.3",
    );
    const short = page
      .getByRole("option", { name: /lodash-es/ })
      .locator('[data-slot="command-palette-package"]');
    expect(await short.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(
      false,
    );
    await expect(short).not.toHaveAttribute("title", /.*/);
  });

  test("P5 G-21 [viewport]: a coarse pointer gets 52px rows (tokens win over the contract's 44px) and no key hints", async ({
    browser,
  }) => {
    const context = await browser.newContext({
      hasTouch: true,
      viewport: { width: 390, height: 844 },
      ...CONTEXT_OPTIONS,
    });
    const page = await context.newPage();
    try {
      await openLive(page, { viewport: { width: 390, height: 844 } });
      const heights = await optionsOf(page).evaluateAll((els) =>
        els.map((e) => e.getBoundingClientRect().height),
      );
      expect(heights.length).toBeGreaterThan(5);
      for (const h of heights) expect(h).toBe(52);
      await expect(
        page.locator('[data-slot="command-palette-footer"] > span').first(),
      ).toBeHidden();
      await expect(
        page
          .getByRole("option", { name: /^Registry/ })
          .locator('[data-slot="kbd"]'),
      ).toBeHidden();
    } finally {
      await context.close();
    }
  });

  test("P6 G-27 [keyboard]: real focus shows the input row's bottom brand line; the active row is fill and edge with no second ring", async ({
    page,
  }) => {
    await openLive(page);
    await page.keyboard.press("Tab");
    await page.keyboard.press("Shift+Tab");
    await expect(box(page)).toBeFocused();
    // The edge is --brand (compare through a probe element painted with the token).
    const brand = await page.evaluate(() => {
      const probe = document.createElement("i");
      probe.style.color = "var(--brand)";
      document.body.append(probe);
      const c = getComputedStyle(probe).color;
      probe.remove();
      return c;
    });
    // Focus shows as a 2px brand line along the bottom of the input row, not an outline on the input.
    const ring = await box(page).evaluate((el) => ({
      outline: getComputedStyle(el).outlineStyle,
      line: getComputedStyle(el.closest('[data-slot="command-palette-input"]')!)
        .boxShadow,
    }));
    expect(ring.outline).toBe("none");
    expect(ring.line).toContain(`${brand} 0px -2px 0px 0px inset`);
    const row = await page
      .locator('[data-slot="command-palette-item"][aria-selected="true"]')
      .evaluate((el) => {
        const s = getComputedStyle(el);
        const root = getComputedStyle(document.documentElement);
        return {
          outline: s.outlineStyle,
          edge: s.borderLeftWidth,
          edgeColor: s.borderLeftColor,
          fill: s.backgroundColor,
          brand: root.getPropertyValue("--brand").trim(),
        };
      });
    expect(row.outline).toBe("none");
    expect(row.edge).toBe("2px");
    expect(row.fill).not.toBe("rgba(0, 0, 0, 0)");
    expect(row.edgeColor).toBe(brand);
  });

  test("P7 G-07 G-08 [visual]: prefers-contrast more and forced colors keep an outline on the active row and the match underline", async ({
    page,
  }) => {
    await openLive(page);
    await box(page).fill("up");
    const active = page.locator(
      '[data-slot="command-palette-item"][aria-selected="true"]',
    );
    await expect(active).toBeVisible();
    await page.emulateMedia({ contrast: "more" });
    const more = await active.evaluate((el) => {
      const s = getComputedStyle(el);
      return { style: s.outlineStyle, width: parseFloat(s.outlineWidth) };
    });
    expect(more.style).toBe("solid");
    expect(more.width).toBe(1);
    await page.emulateMedia({
      contrast: "no-preference",
      forcedColors: "active",
    });
    const forced = await active.evaluate((el) => {
      const s = getComputedStyle(el);
      return { style: s.outlineStyle, width: parseFloat(s.outlineWidth) };
    });
    expect(forced.style).toBe("solid");
    expect(forced.width).toBeGreaterThanOrEqual(2);
    const mark = await page
      .locator('[data-slot="command-palette-match"]')
      .first()
      .evaluate((el) => getComputedStyle(el).textDecorationLine);
    expect(mark).toContain("underline");
    await page.emulateMedia({ forcedColors: "none" });
    expect(
      await page
        .locator('[data-slot="command-palette-match"]')
        .first()
        .evaluate((el) => getComputedStyle(el).textDecorationLine),
    ).toContain("underline");
  });

  test("P8 G-32 [visual]: reduced motion has no rise and 0ms; otherwise the panel fades and rises over the slow duration", async ({
    browser,
  }) => {
    const reduced = await browser.newContext({
      ...CONTEXT_OPTIONS,
      reducedMotion: "reduce",
      viewport: { width: 1000, height: 800 },
    });
    const calm = await browser.newContext({
      ...CONTEXT_OPTIONS,
      reducedMotion: "no-preference",
      viewport: { width: 1000, height: 800 },
    });
    try {
      const a = await reduced.newPage();
      await openLive(a);
      const off = await panel(a).evaluate((el) => {
        const s = getComputedStyle(el);
        return { duration: s.transitionDuration, translate: s.translate };
      });
      expect(off.duration.split(",").every((d) => parseFloat(d) === 0)).toBe(
        true,
      );
      expect(off.translate).toBe("none");

      const b = await calm.newPage();
      await b.setViewportSize({ width: 1000, height: 800 });
      await openState(b, {
        slug: SLUG,
        stateId: "live",
        theme: "light",
        width: 840,
      });
      await b.getByRole("button", { name: "Open command palette" }).click();
      await expect(panel(b)).toBeVisible();
      const on = await panel(b).evaluate(
        (el) => getComputedStyle(el).transitionDuration,
      );
      expect(on.split(",").some((d) => parseFloat(d) > 0)).toBe(true);
    } finally {
      await reduced.close();
      await calm.close();
    }
  });

  test("P9 G-82 [viewport]: with the virtual keyboard up (a short visual viewport) the input and the first result stay visible", async ({
    page,
  }) => {
    await openLive(page, { viewport: { width: 390, height: 844 } });
    await page.setViewportSize({ width: 390, height: 360 });
    await page.evaluate(() =>
      document
        .querySelector("[data-overlay-root]")!
        .setAttribute("data-short", ""),
    );
    await expect(box(page)).toBeFocused();
    const inputBox = (await box(page).boundingBox())!;
    const firstOption = (await optionsOf(page).first().boundingBox())!;
    expect(inputBox.y).toBeGreaterThanOrEqual(0);
    expect(inputBox.y + inputBox.height).toBeLessThanOrEqual(360);
    expect(firstOption.y + firstOption.height).toBeLessThanOrEqual(360);
    // The same at a centered width.
    await page.setViewportSize({ width: 1000, height: 300 });
    const centered = (await optionsOf(page).first().boundingBox())!;
    expect(centered.y + centered.height).toBeLessThanOrEqual(300);
    expect((await box(page).boundingBox())!.y).toBeGreaterThanOrEqual(0);
  });

  test("P10 CMD-02 [axe]: no violations in the live palette (both themes; empty, typing, unavailable, loading, error) and in the static states", async ({
    page,
  }) => {
    for (const theme of THEMES) {
      await openLive(page, { theme });
      const scan = async (label: string) => {
        const results = await new AxeBuilder({ page })
          .include('[data-slot="command-palette"]')
          .analyze();
        expect(
          results.violations.map(
            (v) =>
              `${v.id}: ${v.nodes.map((n) => `${`${n.target.join(" ")} ${n.html.slice(0, 200)} ${n.any.map((a) => a.message + JSON.stringify(a.relatedNodes?.map((r) => r.html.slice(0, 100)))).join("; ")}`} ${n.html.slice(0, 160)} ${n.any.map((a) => a.message).join("; ")}`).join(" | ")}`,
          ),
          `${theme} ${label}`,
        ).toEqual([]);
      };
      await scan("empty");
      await page.keyboard.press("End");
      await scan("unavailable active");
      await box(page).fill("lodash");
      await expect(page.locator('[data-slot="skeleton"]').first()).toBeVisible({
        timeout: 3000,
      });
      await scan("loading");
      await expect(
        page.getByRole("option", { name: /lodash-es/ }),
      ).toBeVisible();
      await scan("typing with packages");
      await box(page).fill("q");
      await expect(
        page.locator('[data-slot="command-palette-empty"]'),
      ).toBeVisible();
      await scan("no results");
      await page.keyboard.press("Escape");
      await openState(page, {
        slug: SLUG,
        stateId: "live-failing",
        theme,
        width: 840,
      });
      await page.getByRole("button", { name: "Open command palette" }).click();
      await box(page).fill("lod");
      await expect(
        page.locator('[data-slot="command-palette-error"]'),
      ).toBeVisible();
      await scan("error");
      for (const family of FAMILIES) {
        await openState(page, {
          slug: SLUG,
          stateId: family,
          theme,
          width: 840,
        });
        const results = await new AxeBuilder({ page })
          .include('[data-frame="stage"]')
          .analyze();
        expect(
          results.violations.map(
            (v) =>
              `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(" | ")}`,
          ),
          `${theme} ${family}`,
        ).toEqual([]);
      }
    }
  });

  test("P11 CMD-04 [contrast]: the token pairs of section 5.3 meet their ratios in light and dark", async ({
    page,
  }) => {
    const expected: Record<Theme, Record<string, number>> = {
      light: {
        label: 17.92,
        active: 15.59,
        hint: 6.07,
        group: 5.79,
        match: 12.9,
      },
      dark: { label: 14.16, active: 11.25, hint: 5.26, group: 6.02, match: 7 },
    };
    for (const theme of THEMES) {
      await openLive(page, { theme });
      await box(page).fill("up");
      await expect(
        page.locator('[data-slot="command-palette-match"]').first(),
      ).toBeVisible();
      const ratios = await page.evaluate(() => {
        const rgb = (c: string) =>
          (c.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
        const lum = ([r, g, b]: number[]) => {
          const f = (v: number) => {
            const s = v / 255;
            return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
          };
          return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
        };
        const ratio = (fg: string, bg: string) => {
          const [a, b] = [lum(rgb(fg)), lum(rgb(bg))];
          return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
        };
        const panelBg = getComputedStyle(
          document.querySelector('[data-slot="command-palette"]')!,
        ).backgroundColor;
        const active = document.querySelector(
          '[data-slot="command-palette-item"][aria-selected="true"]',
        )!;
        const idle = [
          ...document.querySelectorAll('[data-slot="command-palette-item"]'),
        ].find((el) => el.getAttribute("aria-selected") === "false")!;
        const color = (el: Element | null) => getComputedStyle(el!).color;
        const activeBg = getComputedStyle(active).backgroundColor;
        const mark = document.querySelector(
          '[data-slot="command-palette-match"]',
        )!;
        return {
          label: ratio(color(idle.children[1]!), panelBg),
          active: ratio(color(active.children[1]!), activeBg),
          hint: ratio(color(active.children[2]!), activeBg),
          group: ratio(
            color(document.querySelector("[cmdk-group-heading]")),
            panelBg,
          ),
          match: ratio(color(mark), getComputedStyle(mark).backgroundColor),
        };
      });
      for (const [pair, want] of Object.entries(expected[theme])) {
        const got = ratios[pair as keyof typeof ratios];
        if (pair === "match" && theme === "dark")
          expect(got, `${theme} ${pair}`).toBeGreaterThanOrEqual(want);
        else
          expect(got, `${theme} ${pair}`).toBeGreaterThanOrEqual(want - 0.05);
      }
      console.log(`CONTRAST ${theme} ${JSON.stringify(ratios)}`);
    }
  });

  test("P12 CMD-04 [lint]: kurra/no-numeric-z, no-raw-color and no-viewport-breakpoint are clean on the component", async () => {
    const out = execFileSync(
      "npx",
      [
        "eslint",
        "--max-warnings=0",
        "-f",
        "json",
        "src/components/command-palette",
      ],
      { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] },
    );
    const report = JSON.parse(out) as {
      messages: { ruleId: string | null }[];
    }[];
    const hits = report
      .flatMap((f) => f.messages)
      .filter((m) =>
        /kurra\/(no-numeric-z|no-raw-color|no-viewport-breakpoint)/.test(
          m.ruleId ?? "",
        ),
      );
    expect(hits).toEqual([]);
  });

  test("CMD-01 [keyboard]: Ctrl or Cmd K opens the palette from the page and from an editable field; Escape closes; focus returns to the trigger", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1000, height: 800 });
    await openState(page, {
      slug: SLUG,
      stateId: "live",
      theme: "light",
      width: 840,
    });
    const trigger = page.getByRole("button", { name: "Open command palette" });
    await expect(trigger).toHaveAttribute(
      "aria-keyshortcuts",
      "Control+K Meta+K",
    );
    await trigger.focus();
    await page.keyboard.press("Control+k");
    await expect(panel(page)).toBeVisible();
    await expect(box(page)).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(panel(page)).toHaveCount(0);
    await expect(trigger).toBeFocused();
    await page.keyboard.press("Meta+k");
    await expect(panel(page)).toBeVisible();
    // A run reports the selection and closes.
    await page
      .getByRole("group", { name: "Recent" })
      .getByRole("option", { name: /^Governance/ })
      .click();
    await expect(
      page.getByText(
        "selected destination governance /compliance/governance tab false",
      ),
    ).toBeVisible();
    await expect(panel(page)).toHaveCount(0);
  });
});
