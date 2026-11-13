import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { CONTEXT_OPTIONS } from "../support/chromium";
import { visualSuite } from "../support/visual";

visualSuite("shell");

const SLUG = "shell";
type Theme = "light" | "dark";
const THEMES: Theme[] = ["light", "dark"];

// ---------------------------------------------------------------------------------------------------------------
// Browser cases (P1 to P14): the whole shell on the `page` states. `cw` forces the width of the shell root, which is
// the width the `x-shell` container measures (no viewport query anywhere).
// ---------------------------------------------------------------------------------------------------------------
async function openPage(
  page: Page,
  {
    width,
    height = 900,
    theme = "light" as Theme,
    state = "page",
  }: { width: number; height?: number; theme?: Theme; state?: string },
) {
  await page.setViewportSize({ width: width + 96, height });
  await page.goto(
    `/?${new URLSearchParams({ c: SLUG, s: state, theme, w: String(width + 32), cw: String(width), density: "comfortable", pointer: "fine" })}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(async () => {
    await document.fonts.ready;
  });
  await page.waitForTimeout(300);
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
        r: r.right,
        b: r.bottom,
      };
    });
const visible = (page: Page, selector: string) =>
  page.locator(selector).first().isVisible();
const primary = (page: Page) =>
  page.getByRole("navigation", { name: "Primary" });

test.describe("shell browser behavior", () => {
  test("P1 SHL-01 [viewport]: exactly one of drawer, rail and menu at 767, 768, 1279, 1280 and the matrix widths", async ({
    page,
  }) => {
    test.setTimeout(120_000);
    const rows: [number, "drawer" | "rail" | "full"][] = [
      [320, "drawer"],
      [390, "drawer"],
      [640, "drawer"],
      [720, "drawer"],
      [767, "drawer"],
      [768, "rail"],
      [844, "rail"],
      [1024, "rail"],
      [1279, "rail"],
      [1280, "full"],
      [1366, "full"],
      [1440, "full"],
      [1920, "full"],
      [2560, "full"],
    ];
    for (const [width, mode] of rows) {
      await openPage(page, { width });
      const shown = {
        drawer: await visible(page, '[data-shell-part="menu-button"]'),
        rail: await visible(page, '[data-slot="shell-rail"]'),
        full: await visible(page, '[data-slot="shell-menu"]'),
      };
      expect(shown, `${width}`).toEqual({
        drawer: mode === "drawer",
        rail: mode === "rail",
        full: mode === "full",
      });
      // One Primary landmark in the accessibility tree; the drawer is not rendered until it opens.
      await expect(primary(page), `${width}`).toHaveCount(
        mode === "drawer" ? 0 : 1,
      );
    }
    await openPage(page, { width: 390 });
    await page.getByRole("button", { name: "Open menu" }).click();
    await expect(primary(page)).toHaveCount(1);
    await expect(page.getByRole("dialog")).toBeVisible();
  });

  test("P2 SHL-19 [viewport]: no horizontal overflow at 320, safe-area padding on the top bar, data-short at 844x390", async ({
    page,
  }) => {
    await openPage(page, { width: 320, height: 568 });
    // The chrome never scrolls sideways: the top bar fits and the panel stays inside the shell (the tabs measure hidden
    // copies of their links, which the root scroll width would count, so the panel and the bar are measured).
    const fit = await page.evaluate(() => {
      const bar = document.querySelector('[data-slot="shell-top-bar"]')!;
      const root = document
        .querySelector('[data-slot="shell"]')!
        .getBoundingClientRect();
      const panel = document
        .querySelector('[data-slot="shell-panel"]')!
        .getBoundingClientRect();
      return {
        bar: bar.scrollWidth - bar.clientWidth,
        panel: panel.right - root.right,
      };
    });
    expect(fit.bar).toBeLessThanOrEqual(0);
    expect(fit.panel).toBeLessThanOrEqual(0);
    await page.addStyleTag({
      content: ":root{--safe-t:20px;--safe-l:10px;--safe-r:6px}",
    });
    const bar = await page
      .locator('[data-slot="shell-top-bar"]')
      .evaluate((el) => {
        const cs = getComputedStyle(el);
        return {
          pt: cs.paddingTop,
          pl: cs.paddingLeft,
          pr: cs.paddingRight,
          h: el.getBoundingClientRect().height,
        };
      });
    expect(bar).toEqual({ pt: "20px", pl: "22px", pr: "18px", h: 68 });
    await openPage(page, { width: 844, height: 390 });
    await expect(page.locator('[data-slot="shell-panel"]')).toHaveAttribute(
      "data-short",
      "",
    );
    await expect(page.locator("[data-overlay-root]")).toHaveAttribute(
      "data-short",
      "",
    );
  });

  test("P4 SHL-10 [viewport]: rail items are 40x36 (44x44 coarse) with a hairline under Search", async ({
    page,
    browser,
  }) => {
    await openPage(page, { width: 1000 });
    const items = page.locator('[data-slot="shell-rail-item"]');
    await expect(items).toHaveCount(5);
    for (let i = 0; i < 5; i++) {
      const r = await items.nth(i).evaluate((el) => {
        const b = el.getBoundingClientRect();
        return [b.width, b.height];
      });
      expect(r).toEqual([40, 36]);
    }
    const rule = await rectOf(
      page,
      '[data-slot="shell-rail"] > [aria-hidden="true"]',
    );
    const search = await rectOf(page, 'a[data-slot="shell-rail-item"]');
    expect(rule.h).toBe(1);
    expect(rule.y).toBeGreaterThanOrEqual(search.b);

    const context = await browser.newContext({
      ...CONTEXT_OPTIONS,
      hasTouch: true,
      viewport: { width: 1100, height: 900 },
    });
    const touch = await context.newPage();
    await openPage(touch, { width: 1000 });
    const coarse = await touch
      .locator('[data-slot="shell-rail-item"]')
      .first()
      .evaluate((el) => {
        const b = el.getBoundingClientRect();
        return [b.width, b.height];
      });
    expect(coarse).toEqual([44, 44]);
    await context.close();
  });

  test("P5 SHL-12 [viewport]: the drawer is 280 wide (at most 100% minus 40), slides over --dur-slow and locks page scroll", async ({
    page,
  }) => {
    await openPage(page, { width: 390 });
    await page.getByRole("button", { name: "Open menu" }).click();
    const drawer = page.locator('[data-shell-part="drawer"]');
    await expect(drawer).toBeVisible();
    expect((await rectOf(page, '[data-shell-part="drawer"]')).w).toBe(280);
    const timing = await drawer.evaluate((el) => {
      const slow = getComputedStyle(document.documentElement)
        .getPropertyValue("--dur-slow")
        .trim();
      const secs = (v: string) =>
        v.endsWith("ms") ? parseFloat(v) / 1000 : parseFloat(v);
      return {
        want: secs(slow),
        got: secs(
          getComputedStyle(el).transitionDuration.split(",")[0]!.trim(),
        ),
        left: getComputedStyle(el).left,
      };
    });
    expect(timing.got).toBeCloseTo(timing.want, 3);
    expect(timing.left).toBe("0px");
    expect(
      await page.evaluate(
        () => getComputedStyle(document.documentElement).overflow,
      ),
    ).toBe("hidden");
    await page.keyboard.press("Escape");
    await expect(drawer).toHaveCount(0);
    // A narrow box: 100% minus 40.
    await openPage(page, { width: 300 });
    await page.setViewportSize({ width: 300, height: 900 });
    await page.getByRole("button", { name: "Open menu" }).click();
    await expect(page.locator('[data-shell-part="drawer"]')).toBeVisible();
    expect((await rectOf(page, '[data-shell-part="drawer"]')).w).toBe(260);
  });

  test("P6 G-27 [keyboard]: real Tab order, 2px ring (3px with more contrast) inside the menu and not clipped", async ({
    page,
  }) => {
    await openPage(page, { width: 1400 });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    const seen: string[] = [];
    for (let i = 0; i < 40; i++) {
      await page.keyboard.press("Tab");
      seen.push(
        await page.evaluate(() => {
          const a = document.activeElement as HTMLElement;
          return (
            a.getAttribute("data-slot") ??
            a.getAttribute("data-shell-part") ??
            a.tagName
          );
        }),
      );
      if (seen.at(-1) === "shell-section-trigger") break;
    }
    expect(seen[0]).toBe("shell-skip-link");
    const idx = (s: string) => seen.indexOf(s);
    expect(idx("shell-scope")).toBeGreaterThan(idx("shell-skip-link"));
    expect(idx("shell-search-link")).toBeGreaterThan(idx("account"));
    expect(seen.at(-1)).toBe("shell-section-trigger");
    const ring = () =>
      page.evaluate(() => {
        const a = document.activeElement as HTMLElement;
        const cs = getComputedStyle(a);
        const list = document
          .querySelector('[data-slot="shell-menu"] div.overflow-y-auto')!
          .getBoundingClientRect();
        return {
          w: cs.outlineWidth,
          o: cs.outlineOffset,
          s: cs.outlineStyle,
          room: a.getBoundingClientRect().left - list.left,
        };
      });
    const normal = await ring();
    expect(normal).toMatchObject({ w: "2px", o: "0px", s: "solid" });
    expect(normal.room).toBeGreaterThanOrEqual(2);
    await page.emulateMedia({ contrast: "more" });
    expect((await ring()).w).toBe("3px");
  });

  test("P7 SHL-11 [viewport]: the flyout of the last rail item stays inside a 1024x400 viewport", async ({
    page,
  }) => {
    await openPage(page, { width: 1024, height: 400 });
    await page
      .locator('[data-slot="shell-rail-item"][aria-label="Organization"]')
      .hover();
    const fly = page.locator('[data-slot="shell-rail-flyout"]');
    await expect(fly).toBeVisible();
    const r = await fly.evaluate((el) => {
      const b = el.getBoundingClientRect();
      return { t: b.top, b: b.bottom, l: b.left, r: b.right };
    });
    expect(r.t).toBeGreaterThanOrEqual(0);
    expect(r.b).toBeLessThanOrEqual(400);
    expect(r.r).toBeLessThanOrEqual(1024 + 96);
  });

  test("P8 SHL-14 [viewport]: under 768 the scope shows the Tenant only, end-truncated at 160 with a tooltip", async ({
    page,
  }) => {
    await openPage(page, { width: 600, state: "page-long-tenant" });
    const trigger = page.locator('[data-slot="shell-scope"]');
    await expect(trigger).toHaveAccessibleName(
      "Acme Corp, platform-engineering-shared-services: switch organization or tenant",
    );
    await expect(trigger.getByText("Acme Corp")).toBeHidden();
    const tenant = trigger.locator("span.truncate");
    const m = await tenant.evaluate((el) => ({
      w: el.getBoundingClientRect().width,
      cut: el.scrollWidth > el.clientWidth,
      overflow: getComputedStyle(el).textOverflow,
    }));
    expect(m.w).toBeLessThanOrEqual(160);
    expect(m.cut).toBe(true);
    expect(m.overflow).toBe("ellipsis");
    await trigger.hover();
    await expect(page.getByRole("tooltip")).toHaveText(
      "platform-engineering-shared-services",
    );
    await openPage(page, { width: 1000, state: "page-long-tenant" });
    await expect(
      page.locator('[data-slot="shell-scope"]').getByText("Acme Corp"),
    ).toBeVisible();
  });

  test("P9 G-07 G-08 [visual]: forced colors keep the focus outline, the chip border and the glyphs; more contrast strengthens the chip edge", async ({
    page,
  }) => {
    await openPage(page, { width: 1400 });
    await page.emulateMedia({ forcedColors: "active" });
    const link = page.locator(
      '[data-slot="shell-nav-link"][aria-current="page"]',
    );
    const chip = await link.evaluate((el) => {
      const cs = getComputedStyle(el);
      return { w: cs.borderTopWidth, s: cs.borderTopStyle };
    });
    expect(chip).toEqual({ w: "1px", s: "solid" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    for (let i = 0; i < 40; i++) {
      await page.keyboard.press("Tab");
      const on = await page.evaluate(
        () =>
          (document.activeElement as HTMLElement).getAttribute("data-slot") ===
          "shell-section-trigger",
      );
      if (on) break;
    }
    const outline = await page.evaluate(() => {
      const cs = getComputedStyle(document.activeElement as HTMLElement);
      return { s: cs.outlineStyle, w: parseFloat(cs.outlineWidth) };
    });
    expect(outline.s).toBe("solid");
    expect(outline.w).toBeGreaterThanOrEqual(2);
    await expect(
      page.locator('[data-slot="shell-menu"] svg').first(),
    ).toBeVisible();
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    const edge = await link.evaluate((el) => {
      const probe = document.createElement("i");
      probe.style.color = "var(--border-strong)";
      document.body.appendChild(probe);
      const strong = getComputedStyle(probe).color;
      probe.remove();
      return { border: getComputedStyle(el).borderTopColor, strong };
    });
    expect(edge.border).toBe(edge.strong);
  });

  test("P10 G-32 [visual]: reduced motion zeroes the drawer and the flyout, no translation", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openPage(page, { width: 390 });
    await page.getByRole("button", { name: "Open menu" }).click();
    const drawer = page.locator('[data-shell-part="drawer"]');
    await expect(drawer).toBeVisible();
    const d = await drawer.evaluate((el) => {
      const cs = getComputedStyle(el);
      return {
        t: cs.transitionDuration.split(",")[0]!.trim(),
        x: cs.translate,
      };
    });
    expect(parseFloat(d.t)).toBe(0);
    expect(d.x === "none" || d.x === "0px").toBe(true);
    await page.keyboard.press("Escape");
    await openPage(page, { width: 1000 });
    await page
      .locator('[data-slot="shell-rail-item"][aria-label^="Compliance"]')
      .focus();
    await page.keyboard.press("Enter");
    const fly = page.locator('[data-slot="shell-rail-flyout"]');
    await expect(fly).toBeVisible();
    expect(await fly.evaluate((el) => getComputedStyle(el).animationName)).toBe(
      "none",
    );
  });

  test("P11 SHL-15 [contrast]: the Search trigger sits on --bg-surface, label 4.5:1 on it, edge documented against canvas", async ({
    page,
  }) => {
    const ratios: Record<
      string,
      { label: number; edge: number; fill: boolean }
    > = {};
    for (const theme of THEMES) {
      await openPage(page, { width: 1400, theme });
      // The top bar trigger: the menu's Search entry is a plain nav link with no fill.
      ratios[theme] = await page
        .locator('[data-shell-part="search-trigger"]')
        .evaluate((el) => {
          const px = (v: string) => {
            const probe = document.createElement("i");
            probe.style.color = v;
            document.body.appendChild(probe);
            const c = getComputedStyle(probe)
              .color.match(/[\d.]+/g)!
              .map(Number) as [number, number, number];
            probe.remove();
            return c;
          };
          const lum = ([r, g, b]: number[]) => {
            const f = (c: number) =>
              (c /= 255) <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
            return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
          };
          const ratio = (a: number[], b: number[]) => {
            const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
            return (hi! + 0.05) / (lo! + 0.05);
          };
          const cs = getComputedStyle(el);
          const surface = px("var(--bg-surface)");
          return {
            fill: cs.backgroundColor === `rgb(${surface.join(", ")})`,
            label: ratio(px(cs.color), surface),
            edge: ratio(px("var(--border-strong)"), px("var(--bg-canvas)")),
          };
        });
    }
    for (const theme of THEMES) {
      expect(ratios[theme]!.fill, `${theme} fill`).toBe(true);
      expect(ratios[theme]!.label, `${theme} label`).toBeGreaterThanOrEqual(
        4.5,
      );
    }
    // E-03: 2.96 in light on canvas alone (which is why the fill is mandatory), 3.25 in dark.
    expect(ratios.light!.edge).toBeCloseTo(2.96, 1);
    expect(ratios.dark!.edge).toBeGreaterThanOrEqual(3);
  });

  test("P12 SHL section 5 [viewport]: the panel is flush beside the rail or menu and to the right edge; content capped at 1600 and centered in it", async ({
    page,
  }) => {
    const gaps = async (width: number) => {
      await openPage(page, { width });
      const root = await rectOf(page, '[data-slot="shell"]');
      const panel = await rectOf(page, '[data-slot="shell-panel"]');
      const body = await rectOf(page, '[data-slot="shell-panel"] > div');
      return {
        left: panel.x - root.x,
        right: root.r - panel.r,
        panel,
        body,
      };
    };
    // No gutter: the panel starts at the rail or menu edge and runs to the window edge.
    expect(await gaps(500)).toMatchObject({ left: 0, right: 0 });
    expect(await gaps(1000)).toMatchObject({ left: 56, right: 0 });
    expect(await gaps(1400)).toMatchObject({ left: 212, right: 0 });
    for (const width of [1920, 2560]) {
      const g = await gaps(width);
      expect(g.right).toBe(0);
      expect(g.body.w).toBe(1600);
      const before = g.body.x - g.panel.x;
      const after = g.panel.r - g.body.r;
      // The panel's 1px left edge.
      expect(Math.abs(before - after)).toBeLessThanOrEqual(1);
    }
  });

  test("P13 SHL-01 G-90 [lint]: the panel declares the vp container and the shell measures its own x-shell container", async ({
    page,
  }) => {
    await openPage(page, { width: 1400 });
    expect(
      await page
        .locator('[data-slot="shell-panel"]')
        .evaluate((el) => getComputedStyle(el).containerName),
    ).toBe("vp");
    expect(
      await page
        .locator('[data-slot="shell"]')
        .evaluate((el) => getComputedStyle(el).containerName),
    ).toBe("x-shell");
    // No ancestor of a sticky or overlay element traps its containing block (G-93).
    const trapped = await page.evaluate(() => {
      const bar = document.querySelector('[data-slot="shell-top-bar"]')!;
      const bad: string[] = [];
      for (let el = bar.parentElement; el; el = el.parentElement) {
        const cs = getComputedStyle(el);
        if (
          cs.transform !== "none" ||
          cs.filter !== "none" ||
          cs.perspective !== "none" ||
          cs.contain.includes("paint")
        ) {
          bad.push(el.tagName);
        }
      }
      return bad;
    });
    expect(trapped).toEqual([]);
  });

  test("P14 SHL-18 [keyboard]: / in a text field types a slash, / elsewhere focuses Search, g then c navigates", async ({
    page,
  }) => {
    await openPage(page, { width: 1400 });
    const note = page.getByLabel("Note");
    await note.focus();
    await page.keyboard.press("/");
    await expect(note).toHaveValue("/");
    await page.keyboard.press("g");
    await page.keyboard.press("c");
    await expect(note).toHaveValue("/gc");
    expect(await page.evaluate(() => location.hash)).toBe("");
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("/");
    await expect(
      page.getByRole("searchbox", { name: "Filter versions" }),
    ).toBeFocused();
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("g");
    await page.keyboard.press("r");
    await expect
      .poll(() => page.evaluate(() => location.hash))
      .toBe("#registry/upstreams");
    await page.keyboard.press("g");
    await page.keyboard.press("c");
    await expect
      .poll(() => page.evaluate(() => location.hash))
      .toBe("#compliance/governance");
    // Ctrl or Cmd K belong to the palette: the shell does not react.
    await page.keyboard.press("Control+k");
    expect(
      await page.evaluate(
        () => (window as unknown as { __palette?: number }).__palette ?? 0,
      ),
    ).toBe(0);
    await page
      .getByRole("button", { name: "Search", exact: false })
      .first()
      .click();
  });

  test("scope, help and account controls: the search trigger calls the palette, Help opens the shortcut sheet, [ collapses at 1280 and up", async ({
    page,
  }) => {
    await openPage(page, { width: 1400 });
    await page.locator('[data-shell-part="search-trigger"]').click();
    expect(
      await page.evaluate(
        () => (window as unknown as { __palette?: number }).__palette,
      ),
    ).toBe(1);
    await page.getByRole("button", { name: "Help" }).click();
    await expect(
      page.getByRole("dialog", { name: /keyboard shortcuts/i }),
    ).toBeVisible();
    await page.keyboard.press("Escape");
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("[");
    await expect(page.locator('[data-slot="shell"]')).toHaveAttribute(
      "data-state",
      "closed",
    );
    await expect(page.locator('[data-slot="shell-rail"]')).toBeVisible();
    await expect(page.locator('[data-slot="shell-menu"]')).toBeHidden();
    await page.getByRole("button", { name: "Expand menu" }).click();
    await expect(page.locator('[data-slot="shell-menu"]')).toBeVisible();
  });

  for (const theme of THEMES) {
    test(`axe in the browser, page state [${theme}] (contrast included)`, async ({
      page,
    }) => {
      await openPage(page, { width: 1400, theme });
      const results = await new AxeBuilder({ page })
        .include('[data-slot="shell"]')
        .analyze();
      expect(
        results.violations.map(
          (v) =>
            `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(" | ")}`,
        ),
      ).toEqual([]);
    });
  }
});
