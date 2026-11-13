import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { openState, visualSuite, type Theme } from "../support/visual";

visualSuite("keyboard-shortcut-sheet");

const SLUG = "keyboard-shortcut-sheet";
const panel = (page: Page) => page.locator('[data-slot="dialog-content"]');
const body = (page: Page) => page.locator('[data-slot="dialog-body"]');
const disclosure = (page: Page) =>
  page.locator('[data-slot="keyboard-shortcut-sheet-disclosure"]');

type OpenOptions = {
  stateId?: string;
  theme?: Theme;
  density?: string;
  viewport?: { width: number; height: number };
  expand?: boolean;
  short?: boolean;
  stageWidth?: number;
};

// Opens the live sheet with the real `?` key (Shift and Slash on a US layout).
async function openLive(
  page: Page,
  {
    stateId = "sheet-live",
    theme = "light",
    density = "comfortable",
    viewport = { width: 1000, height: 800 },
    expand = false,
    short = false,
    stageWidth = 840,
  }: OpenOptions = {},
) {
  await page.setViewportSize(viewport);
  await openState(page, {
    slug: SLUG,
    stateId,
    theme,
    density,
    width: stageWidth,
  });
  if (short) {
    await page.evaluate(() =>
      document
        .querySelector("[data-overlay-root]")!
        .setAttribute("data-short", ""),
    );
  }
  await page.locator("body").click({ position: { x: 1, y: 1 } });
  await page.keyboard.press("Shift+Slash");
  await expect(panel(page)).toBeVisible();
  if (expand) await disclosure(page).click();
}

async function rect(page: Page, selector: string) {
  return page.evaluate((sel) => {
    const r = document.querySelector(sel)!.getBoundingClientRect();
    return {
      x: r.x,
      y: r.y,
      w: r.width,
      h: r.height,
      bottom: r.bottom,
      right: r.right,
    };
  }, selector);
}

const columnCount = (page: Page) =>
  page.evaluate(() => {
    const grid = document.querySelector(
      '[data-slot="dialog-body"] > div.grid',
    ) as HTMLElement;
    return getComputedStyle(grid).gridTemplateColumns.split(" ").length;
  });

const tokenRgb = (page: Page, token: string) =>
  page.evaluate((t) => {
    const probe = document.createElement("i");
    probe.style.color = `var(${t})`;
    document.body.append(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    return c;
  }, token);
const luminance = (rgb: string) => {
  const [r, g, b] = (rgb.match(/[\d.]+/g) ?? []).slice(0, 3).map((v) => {
    const c = Number(v) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  }) as [number, number, number];
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
const contrast = (a: string, b: string) => {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [
    number,
    number,
  ];
  return (hi + 0.05) / (lo + 0.05);
};

test.describe("keyboard-shortcut-sheet browser behavior", () => {
  test("P1 KSH-12 [viewport]: the body container reads one column at 479 and two at 480 of content width, with no horizontal overflow", async ({
    page,
  }) => {
    for (const [content, columns] of [
      [479, 1],
      [480, 2],
    ] as const) {
      // The static panel is the stage width minus the 32px stage padding; the body adds 24px each side.
      await openState(page, {
        slug: SLUG,
        stateId: "static-fit",
        width: content + 82,
      });
      const measured = await body(page).evaluate((el) => {
        const cs = getComputedStyle(el);
        return {
          content:
            el.clientWidth -
            parseFloat(cs.paddingLeft) -
            parseFloat(cs.paddingRight),
          fits: el.scrollWidth <= el.clientWidth,
        };
      });
      expect(measured.content).toBe(content);
      expect(measured.fits).toBe(true);
      expect(await columnCount(page)).toBe(columns);
    }
  });

  for (const viewport of [
    { width: 1440, height: 900 },
    { width: 1280, height: 800 },
  ]) {
    test(`P2 KSH-12 KSH-06 [viewport]: ${viewport.width}x${viewport.height} with the disclosure expanded and 12 rows per group, the dialog fits and only the body scrolls`, async ({
      page,
    }) => {
      await openLive(page, {
        stateId: "sheet-live-full",
        viewport,
        expand: true,
      });
      const d = await rect(page, '[data-slot="dialog-content"]');
      expect(d.x).toBeGreaterThanOrEqual(0);
      expect(d.y).toBeGreaterThanOrEqual(0);
      expect(d.right).toBeLessThanOrEqual(viewport.width);
      expect(d.bottom).toBeLessThanOrEqual(viewport.height);
      expect(d.h).toBeLessThanOrEqual(viewport.height - 64);
      const scroll = await page.evaluate(() => {
        const b = document.querySelector('[data-slot="dialog-body"]')!;
        const html = document.documentElement;
        return {
          bodyScrolls: b.scrollHeight > b.clientHeight,
          bodyOverflow: getComputedStyle(b).overflowY,
          pageScrolls:
            html.scrollHeight > window.innerHeight ||
            html.scrollWidth > window.innerWidth,
          htmlOverflow: getComputedStyle(html).overflow,
        };
      });
      expect(scroll.bodyScrolls).toBe(true);
      expect(scroll.bodyOverflow).toBe("auto");
      expect(scroll.pageScrolls).toBe(false);
    });
  }

  test("P3 KSH-12 DLG-04 [viewport]: at 390x844 and 320x568 the sheet is a bottom sheet with 12px top corners and one column", async ({
    page,
  }) => {
    for (const viewport of [
      { width: 390, height: 844 },
      { width: 320, height: 568 },
    ]) {
      await openLive(page, { viewport });
      const d = await rect(page, '[data-slot="dialog-content"]');
      expect(d.x).toBe(0);
      expect(d.w).toBe(viewport.width);
      expect(d.bottom).toBe(viewport.height);
      const radius = await panel(page).evaluate((el) => {
        const cs = getComputedStyle(el);
        return [
          parseFloat(cs.borderTopLeftRadius),
          parseFloat(cs.borderBottomLeftRadius),
        ];
      });
      expect(radius).toEqual([12, 0]);
      expect(await columnCount(page)).toBe(1);
      await page.keyboard.press("Escape");
      await expect(panel(page)).toHaveCount(0);
    }
  });

  test("P3 KSH-12 DLG-05 [viewport]: a short phone fills the viewport and only the body scrolls; landscape 844x390 stays centered and fits", async ({
    page,
  }) => {
    await openLive(page, {
      stateId: "sheet-live-full",
      viewport: { width: 320, height: 300 },
      short: true,
    });
    const d = await rect(page, '[data-slot="dialog-content"]');
    expect([d.x, d.y, d.w, d.h]).toEqual([0, 0, 320, 300]);
    expect(
      await body(page).evaluate((b) => b.scrollHeight > b.clientHeight),
    ).toBe(true);
    await page.keyboard.press("Escape");

    await openLive(page, {
      stateId: "sheet-live-full",
      viewport: { width: 844, height: 390 },
      short: true,
    });
    const land = await rect(page, '[data-slot="dialog-content"]');
    expect(land.h).toBeLessThanOrEqual(390 - 64);
    expect(land.x).toBeGreaterThan(0);
    expect(
      await body(page).evaluate((b) => b.scrollHeight > b.clientHeight),
    ).toBe(true);
  });

  test("P4 KSH-10 G-21 [viewport]: on a coarse pointer rows are 44px, Close and the disclosure are at least 44px, and the help menu keeps the item but hides the ? hint", async ({
    browser,
  }) => {
    const context = await browser.newContext({
      ...COARSE_CONTEXT_OPTIONS,
      viewport: { width: 1000, height: 800 },
    });
    const page = await context.newPage();
    await openState(page, { slug: SLUG, stateId: "sheet-live", width: 840 });
    await page.keyboard.press("Shift+Slash");
    await expect(panel(page)).toBeVisible();
    const sizes = await page.evaluate(() => {
      const h = (sel: string) =>
        document.querySelector(sel)!.getBoundingClientRect().height;
      const rows = Array.from(
        document.querySelectorAll('[data-slot="keyboard-shortcut-sheet-row"]'),
      )
        .map((r) => r.getBoundingClientRect().height)
        .filter((height) => height > 0);
      return {
        minRow: Math.min(...rows),
        close: h('[data-dialog-part="close"]'),
        disclosure: h('[data-slot="keyboard-shortcut-sheet-disclosure"]'),
      };
    });
    expect(sizes.minRow).toBeGreaterThanOrEqual(44);
    expect(sizes.close).toBeGreaterThanOrEqual(44);
    expect(sizes.disclosure).toBeGreaterThanOrEqual(44);

    await openState(page, { slug: SLUG, stateId: "help-menu", width: 840 });
    await expect(
      page.getByRole("menuitem", { name: "Keyboard shortcuts" }),
    ).toBeVisible();
    await expect(page.locator('[data-slot="kbd"]')).toBeHidden();
    await context.close();
  });

  test("P5 G-79 [viewport]: at 200% zoom (640x400 CSS px) nothing clips horizontally and the page does not scroll", async ({
    page,
  }) => {
    await openLive(page, {
      stateId: "sheet-live-full",
      viewport: { width: 640, height: 400 },
      stageWidth: 560,
      expand: true,
    });
    const m = await page.evaluate(() => {
      const d = document
        .querySelector('[data-slot="dialog-content"]')!
        .getBoundingClientRect();
      const b = document.querySelector('[data-slot="dialog-body"]')!;
      const html = document.documentElement;
      return {
        left: d.left,
        right: d.right,
        bodyFits: b.scrollWidth <= b.clientWidth,
        pageScrollsX: html.scrollWidth > window.innerWidth,
      };
    });
    expect(m.left).toBeGreaterThanOrEqual(0);
    expect(m.right).toBeLessThanOrEqual(640);
    expect(m.bodyFits).toBe(true);
    expect(m.pageScrollsX).toBe(false);
  });

  for (const theme of ["light", "dark"] as const) {
    for (const density of ["comfortable", "compact"] as const) {
      test(`P6 KSH-04 [visual]: closed, open, expanded and permission-gated render in ${theme}, ${density}`, async ({
        page,
      }, testInfo) => {
        await page.setViewportSize({ width: 1000, height: 800 });
        await openState(page, {
          slug: SLUG,
          stateId: "sheet-live",
          theme,
          density,
        });
        await expect(panel(page)).toHaveCount(0);
        const shots: Record<string, Buffer> = {};
        shots.closed = await page.screenshot();
        await page.locator("body").click({ position: { x: 1, y: 1 } });
        await page.keyboard.press("Shift+Slash");
        await expect(panel(page)).toBeVisible();
        shots.open = await panel(page).screenshot();
        const collapsed = await rect(page, '[data-slot="dialog-content"]');
        await disclosure(page).click();
        shots.expanded = await panel(page).screenshot();
        const expanded = await rect(page, '[data-slot="dialog-content"]');
        expect(expanded.h).toBeGreaterThan(collapsed.h);
        await page.keyboard.press("Escape");
        await openState(page, {
          slug: SLUG,
          stateId: "sheet-live-gated",
          theme,
          density,
        });
        await page.locator("body").click({ position: { x: 1, y: 1 } });
        await page.keyboard.press("Shift+Slash");
        await expect(panel(page)).toBeVisible();
        await expect(
          page.getByText("Needs the governance:write permission.").first(),
        ).toBeVisible();
        shots.gated = await panel(page).screenshot();
        for (const [name, buffer] of Object.entries(shots)) {
          expect(buffer.length).toBeGreaterThan(1000);
          await testInfo.attach(`ksh-${name}-${theme}-${density}`, {
            body: buffer,
            contentType: "image/png",
          });
        }
      });
    }
  }

  test("P7 G-07 G-08 [visual]: contrast more gives a 3px ring and a strong key cap edge; forced colors keep an outline and the cap border", async ({
    page,
  }) => {
    await openLive(page, {});
    const kbd = page.locator('[data-slot="kbd-key"]').first();
    const normal = await kbd.evaluate(
      (el) => getComputedStyle(el).borderTopColor,
    );
    const defaultEdge = await tokenRgb(page, "--border-default");
    expect(normal).toBe(defaultEdge);
    await page.keyboard.press("Escape");

    await page.emulateMedia({ contrast: "more" });
    await openLive(page, {});
    await expect(page.locator('[data-dialog-part="close"]')).toBeFocused();
    const more = await page.evaluate(() => {
      const close = document.querySelector('[data-dialog-part="close"]')!;
      const cap = document.querySelector('[data-slot="kbd-key"]')!;
      const probe = document.createElement("i");
      probe.style.color = "var(--border-strong)";
      document.body.append(probe);
      const strong = getComputedStyle(probe).color;
      probe.remove();
      return {
        ringW: getComputedStyle(close).outlineWidth,
        ringStyle: getComputedStyle(close).outlineStyle,
        cap: getComputedStyle(cap).borderTopColor,
        strong,
      };
    });
    expect(more.ringStyle).toBe("solid");
    expect(more.ringW).toBe("3px");
    expect(more.cap).toBe(more.strong);
    await page.keyboard.press("Escape");
    await page.emulateMedia({ contrast: "no-preference" });

    await page.emulateMedia({ forcedColors: "active" });
    await openLive(page, {});
    await page.keyboard.press("Tab");
    await page.keyboard.press("Shift+Tab");
    const forced = await page.evaluate(() => {
      const cap = getComputedStyle(
        document.querySelector('[data-slot="kbd-key"]')!,
      );
      const focus = getComputedStyle(document.activeElement!);
      return {
        capW: cap.borderTopWidth,
        capStyle: cap.borderTopStyle,
        outlineStyle: focus.outlineStyle,
        outlineW: focus.outlineWidth,
      };
    });
    expect(forced.capW).toBe("1px");
    expect(forced.capStyle).toBe("solid");
    expect(forced.outlineStyle).toBe("solid");
    expect(parseFloat(forced.outlineW)).toBeGreaterThanOrEqual(2);
  });

  test("P8 KSH-01 [visual]: the scrim covers the page and the dialog sits above the scrim", async ({
    page,
  }) => {
    await openLive(page, {});
    const hits = await page.evaluate(() => {
      const scrim = document.querySelector('[data-slot="overlay-stack-scrim"]');
      const dlg = document.querySelector('[data-slot="dialog-content"]')!;
      const r = dlg.getBoundingClientRect();
      const outside = document.elementFromPoint(4, 4);
      const inside = document.elementFromPoint(r.x + r.width / 2, r.y + 30);
      const z = (el: Element | null) =>
        el ? Number(getComputedStyle(el).zIndex) || 0 : 0;
      return {
        outsideIsScrim: outside === scrim,
        insideIsDialog: !!inside && dlg.contains(inside),
        dialogZ: z(dlg),
        scrimZ: z(scrim),
        layer: dlg.getAttribute("data-layer"),
      };
    });
    expect(hits.outsideIsScrim).toBe(true);
    expect(hits.insideIsDialog).toBe(true);
    expect(hits.layer).toBe("dialog");
    expect(hits.dialogZ).toBeGreaterThan(hits.scrimZ);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P9 KSH-11 [axe]: no violations open, expanded and permission-gated in ${theme}`, async ({
      page,
    }) => {
      const scan = async () => {
        const result = await new AxeBuilder({ page }).analyze();
        expect(
          result.violations.map(
            (v) =>
              `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`,
          ),
        ).toEqual([]);
      };
      await openLive(page, { theme });
      await scan();
      await disclosure(page).click();
      await scan();
      await page.keyboard.press("Escape");
      await openLive(page, {
        theme,
        stateId: "sheet-live-gated",
        expand: true,
      });
      await scan();
    });
  }

  test("P10 KSH-01 KSH-11 [keyboard]: a real ? opens it, Tab cycles Close and the disclosure, the focus ring shows, ? closes and focus returns", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1000, height: 800 });
    await openState(page, { slug: SLUG, stateId: "sheet-live", width: 840 });
    const before = page.getByRole("button", { name: "Before" });
    await before.focus();
    await page.keyboard.press("Shift+Slash");
    await expect(panel(page)).toBeVisible();
    const close = page.locator('[data-dialog-part="close"]');
    await expect(close).toBeFocused();
    const ring = await close.evaluate((el) => {
      const cs = getComputedStyle(el);
      return { style: cs.outlineStyle, width: cs.outlineWidth };
    });
    expect(ring.style).toBe("solid");
    expect(ring.width).toBe("2px");
    await page.keyboard.press("Tab");
    await expect(disclosure(page)).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(close).toBeFocused();
    await page.keyboard.press("Shift+Slash");
    await expect(panel(page)).toHaveCount(0);
    await expect(before).toBeFocused();
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P11 KSH-04 [contrast]: description, heading, joiner, key cap and focus ring pass in ${theme}`, async ({
      page,
    }) => {
      await openLive(page, { theme });
      const c = await page.evaluate(() => {
        const color = (sel: string) =>
          getComputedStyle(document.querySelector(sel)!).color;
        const bg = (sel: string) =>
          getComputedStyle(document.querySelector(sel)!).backgroundColor;
        return {
          raised: bg('[data-slot="dialog-content"]'),
          description: color('[data-slot="keyboard-shortcut-sheet-row"] dt'),
          heading: color('[data-slot="keyboard-shortcut-sheet-group"] h3'),
          joiner: color('[data-slot="kbd-separator"]'),
          cap: color('[data-slot="kbd-key"]'),
          capBg: bg('[data-slot="kbd-key"]'),
        };
      });
      const brand = await tokenRgb(page, "--brand");
      const want =
        theme === "light"
          ? {
              description: 17.92,
              heading: 5.79,
              joiner: 6.97,
              cap: 5.08,
              ring: 5.82,
            }
          : {
              description: 14.16,
              heading: 6.02,
              joiner: 6.63,
              cap: 5.7,
              ring: 8.24,
            };
      const tol = 0.05;
      expect(contrast(c.description, c.raised)).toBeGreaterThanOrEqual(
        want.description - tol,
      );
      expect(contrast(c.heading, c.raised)).toBeGreaterThanOrEqual(
        want.heading - tol,
      );
      expect(contrast(c.joiner, c.raised)).toBeGreaterThanOrEqual(
        want.joiner - tol,
      );
      expect(contrast(c.cap, c.capBg)).toBeGreaterThanOrEqual(want.cap - tol);
      expect(contrast(brand, c.raised)).toBeGreaterThanOrEqual(want.ring - tol);
    });
  }

  test("P13 G-32 [visual]: reduced motion has no fade or rise; without the preference the dialog transitions", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openLive(page, {});
    const reduced = await panel(page).evaluate((el) => {
      const cs = getComputedStyle(el);
      return { duration: cs.transitionDuration, translate: cs.translate };
    });
    expect(reduced.duration.split(",").every((d) => parseFloat(d) === 0)).toBe(
      true,
    );
    expect(["none", "0px", "0px 0px"]).toContain(reduced.translate);
    await page.keyboard.press("Escape");
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await openState(page, { slug: SLUG, stateId: "sheet-live", width: 840 });
    await page.keyboard.press("Shift+Slash");
    await expect(panel(page)).toBeVisible();
    const motion = await panel(page).evaluate(
      (el) => getComputedStyle(el).transitionDuration,
    );
    expect(motion.split(",").some((d) => parseFloat(d) > 0)).toBe(true);
  });
});
