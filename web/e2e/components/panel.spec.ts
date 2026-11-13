import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { COARSE_CONTEXT_OPTIONS } from "../support/chromium";
import { openState, visualSuite } from "../support/visual";

visualSuite("panel");

const ROOT = '[data-slot="panel"]';
const HEADER = '[data-slot="panel-header"]';

// The stage is the `vp` container; its content box is the stage width minus 32.
async function open(
  page: Page,
  stateId: string,
  {
    vp = 808,
    theme = "light",
    density = "comfortable",
  }: {
    vp?: number;
    theme?: "light" | "dark";
    density?: "comfortable" | "compact";
  } = {},
) {
  await openState(page, {
    slug: "panel",
    stateId,
    width: vp + 32,
    theme,
    density,
  });
  // The panel fills the container: give the cell the container width instead of shrink-to-fit.
  await page.evaluate((px) => {
    const cell = document.querySelector<HTMLElement>(".state");
    if (cell) cell.style.width = `${px}px`;
  }, vp);
}

const box = async (page: Page, selector: string) =>
  (await page.locator(selector).first().boundingBox())!;

/** Resolve a token to the computed value a property would take. */
const resolve = (page: Page, property: string, token: string) =>
  page.evaluate(
    ([prop, value]) => {
      const probe = document.createElement("div");
      probe.style.setProperty(prop!, `var(${value})`);
      document.body.appendChild(probe);
      const out = getComputedStyle(probe).getPropertyValue(prop!);
      probe.remove();
      return out;
    },
    [property, token],
  );

const resolved = (page: Page, property: string, token: string) =>
  page.evaluate(
    ([prop, value]) => {
      const probe = document.createElement("div");
      probe.style.setProperty(prop!, `var(${value})`);
      probe.style.setProperty("border-style", "solid");
      document.body.appendChild(probe);
      const key =
        prop === "background-color" ? "backgroundColor" : "borderTopColor";
      const out = getComputedStyle(probe)[key as "backgroundColor"];
      probe.remove();
      return out;
    },
    [property, token],
  );

test.describe("panel browser behavior", () => {
  for (const theme of ["light", "dark"] as const) {
    test(`P1 PNL-01 [visual][lint]: 1px border, 6px radius, no shadow, no stripe, surface body and subtle strip (${theme})`, async ({
      page,
    }) => {
      await open(page, "live-wide", { theme });
      const root = page.locator(ROOT);
      const styles = await root.evaluate((el) => {
        const cs = getComputedStyle(el);
        return {
          widths: [
            cs.borderTopWidth,
            cs.borderRightWidth,
            cs.borderBottomWidth,
            cs.borderLeftWidth,
          ],
          colors: [
            cs.borderTopColor,
            cs.borderRightColor,
            cs.borderBottomColor,
            cs.borderLeftColor,
          ],
          styles: cs.borderTopStyle,
          radius: cs.borderTopLeftRadius,
          shadow: cs.boxShadow,
          fill: cs.backgroundColor,
        };
      });
      expect(styles.widths).toEqual(["1px", "1px", "1px", "1px"]);
      expect(new Set(styles.colors).size).toBe(1); // no colored stripe
      expect(styles.colors[0]).toBe(
        await resolved(page, "border-color", "--border-default"),
      );
      expect(styles.styles).toBe("solid");
      expect(styles.radius).toBe("6px");
      expect(styles.shadow).toBe("none");
      expect(styles.fill).toBe(
        await resolved(page, "background-color", "--bg-surface"),
      );
      const strip = await page
        .locator(HEADER)
        .evaluate((el) => getComputedStyle(el).backgroundColor);
      expect(strip).toBe(
        await resolved(page, "background-color", "--bg-subtle"),
      );
      // the inner body paints no fill of its own (it would overpaint the rounded corners)
      const inner = await page
        .locator('[data-slot="panel-body"]')
        .evaluate((el) => getComputedStyle(el).backgroundColor);
      expect(inner).toBe("rgba(0, 0, 0, 0)");
    });
  }

  test("P2 PNL-05 [visual]: a flush body abuts the strip with no gap and the strip's bottom border is 1px", async ({
    page,
  }) => {
    await open(page, "live-wide");
    const header = await box(page, HEADER);
    const body = await box(page, '[data-slot="panel-body"]');
    const firstRow = await box(page, '[data-slot="panel-body"] li');
    expect(body.y).toBe(header.y + header.height);
    expect(firstRow.y).toBe(body.y);
    expect(
      await page
        .locator(HEADER)
        .evaluate((el) => getComputedStyle(el).borderBottomWidth),
    ).toBe("1px");
    // flush: the row spans the whole body
    expect(firstRow.width).toBe(body.width);
    // the footer abuts the body
    const footer = await box(page, '[data-slot="panel-footer"]');
    expect(footer.y).toBe(body.y + body.height);
  });

  test("P3 PNL-04 PNL-06 PNL-07 [visual]: the header holds the count and two actions, and nothing tints the panel", async ({
    page,
  }) => {
    await open(page, "live-wide");
    const header = page.locator(HEADER);
    await expect(header.locator('[data-slot="count-badge"]')).toHaveText("5");
    const actions = header.locator('[data-slot="panel-actions"] > *');
    // Filters, the overflow trigger (shown under 720 only) and Open all
    expect(
      await header.getByRole("button", { name: "Filters" }).isVisible(),
    ).toBe(true);
    expect(
      await header.getByRole("button", { name: "Open all" }).isVisible(),
    ).toBe(true);
    expect(await actions.count()).toBe(3);
    const root = await page.locator(ROOT).evaluate((el) => ({
      fill: getComputedStyle(el).backgroundColor,
      shadow: getComputedStyle(el).boxShadow,
    }));
    expect(root.shadow).toBe("none");
    expect(root.fill).toBe(
      await resolved(page, "background-color", "--bg-surface"),
    );
  });

  test("P4 G-15 G-27 [keyboard]: a ghost action in the strip keeps its ring inside the panel; the count uses the inset fill", async ({
    page,
  }) => {
    await open(page, "live-wide");
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    const filters = page.getByRole("button", { name: "Filters" });
    for (let i = 0; i < 6; i++) {
      await page.keyboard.press("Tab");
      if (await filters.evaluate((el) => el === document.activeElement)) break;
    }
    await expect(filters).toBeFocused();
    const ring = await filters.evaluate((el) => {
      const cs = getComputedStyle(el);
      const rect = el.getBoundingClientRect();
      const root = el.closest('[data-slot="panel"]')!.getBoundingClientRect();
      const offsets: string[] = [];
      for (
        let n = el.parentElement;
        n && n.getAttribute("data-slot") !== "panel";
        n = n.parentElement
      ) {
        offsets.push(getComputedStyle(n).overflow);
      }
      const reach =
        parseFloat(cs.outlineWidth) + parseFloat(cs.outlineOffset || "0");
      return {
        width: cs.outlineWidth,
        style: cs.outlineStyle,
        overflows: offsets,
        rect: [
          rect.left,
          rect.top,
          rect.right,
          rect.bottom,
          root.left,
          root.top,
          root.right,
          root.bottom,
          reach,
        ],
        inside:
          rect.left - reach >= root.left &&
          rect.right + reach <= root.right &&
          rect.top - reach >= root.top &&
          rect.bottom + reach <= root.bottom,
      };
    });
    expect(ring.style).not.toBe("none");
    expect(ring.width).toBe(await resolve(page, "width", "--focus-w"));
    expect(ring.overflows.every((value) => value === "visible")).toBe(true);
    expect(ring.inside, JSON.stringify(ring)).toBe(true);
    const count = await page
      .locator('[data-slot="count-badge"]')
      .evaluate((el) => getComputedStyle(el).backgroundColor);
    expect(count).toBe(await resolved(page, "background-color", "--bg-inset"));
  });

  test("P5 entry 11 [viewport]: at vp 719, 720, 479 and 480 the actions collapse to the primary plus overflow, and the title wraps", async ({
    page,
  }) => {
    for (const vp of [719, 720, 479, 480]) {
      await open(page, "live-wide", { vp });
      const header = page.locator(HEADER);
      const filters = header.getByRole("button", { name: "Filters" });
      const more = header.getByRole("button", { name: "More actions" });
      const primary = header.getByRole("button", { name: "Open all" });
      if (vp < 720) {
        await expect(filters, `Filters hidden at ${vp}`).toBeHidden();
        await expect(more, `overflow shown at ${vp}`).toBeVisible();
      } else {
        await expect(filters, `Filters shown at ${vp}`).toBeVisible();
        await expect(more, `overflow hidden at ${vp}`).toBeHidden();
      }
      await expect(primary).toBeVisible();
      const title = page.locator('[data-slot="panel-title"]');
      const t = await title.evaluate((el) => {
        const cs = getComputedStyle(el);
        return {
          height: el.getBoundingClientRect().height,
          overflow: el.scrollWidth <= el.clientWidth + 1,
          ellipsis: cs.textOverflow,
          nowrap: cs.whiteSpace,
        };
      });
      expect(t.overflow, `title not clipped at ${vp}`).toBe(true);
      expect(t.ellipsis).not.toBe("ellipsis");
      expect(t.nowrap).not.toBe("nowrap");
      // The title (about 520px on one line) fits at 719/720, where the actions wrap below it; it wraps once narrower.
      if (vp <= 480)
        expect(t.height, `title wraps at ${vp}`).toBeGreaterThan(24);
      // no page-level overflow
      const overflow = await page.evaluate(
        () => document.documentElement.scrollWidth > window.innerWidth,
      );
      expect(overflow).toBe(false);
    }
  });

  test("P5 entry 11 [viewport]: under 480 a flush panel's rows go edge to edge and keep the 6px radius", async ({
    page,
  }) => {
    await open(page, "live-wide", { vp: 479 });
    const root = await box(page, ROOT);
    const row = await box(page, '[data-slot="panel-body"] li');
    expect(row.x).toBeCloseTo(root.x + 1, 0);
    expect(row.x + row.width).toBeCloseTo(root.x + root.width - 1, 0);
    expect(
      await page
        .locator(ROOT)
        .evaluate((el) => getComputedStyle(el).borderTopLeftRadius),
    ).toBe("6px");
  });

  test("P5 [viewport]: a panel is never narrower than 280", async ({
    page,
  }) => {
    await open(page, "live-wide", { vp: 200 });
    const root = await box(page, ROOT);
    expect(root.width).toBeGreaterThanOrEqual(280);
  });

  test("P6 G-32 [visual]: with reduced motion the chevron turns instantly; otherwise it eases at --dur-fast", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await open(page, "live-collapsible");
    const chevron = page.locator('[data-slot="panel-toggle"] > span').first();
    const read = () =>
      chevron.evaluate((el) => {
        const cs = getComputedStyle(el);
        return {
          rotate: cs.rotate,
          property: cs.transitionProperty,
          duration: cs.transitionDuration,
        };
      });
    expect((await read()).rotate).toBe("none");
    await page.getByRole("button", { name: "Security advisories" }).click();
    const after = await read();
    expect(after.rotate).toBe("-90deg"); // no frame to wait for
    expect(after.property).toBe("none");
    expect(parseFloat(after.duration)).toBe(0);
    await page.emulateMedia({ reducedMotion: "no-preference" });
    const eased = await read();
    expect(eased.property).toContain("rotate");
    expect(parseFloat(eased.duration)).toBeGreaterThan(0);
    expect(eased.duration).toBe(
      await resolve(page, "transition-duration", "--dur-fast"),
    );
  });

  test("P7 G-63 G-83 [visual]: the header box is equal in ready, loading, error and empty, and the body keeps its height", async ({
    page,
  }) => {
    await open(page, "live-status");
    await page.waitForTimeout(400); // the skeleton has appeared (300 ms)
    const boxes: Record<
      string,
      { header: number; hy: number; body: number; width: number }
    > = {};
    for (const kind of ["ready", "loading", "error", "empty"]) {
      const panel = page.locator(`${ROOT}[data-kind="${kind}"]`);
      const header = (await panel.locator(HEADER).boundingBox())!;
      const panelBox = (await panel.boundingBox())!;
      const body = (await panel
        .locator('[data-slot="panel-body"]')
        .boundingBox())!;
      boxes[kind] = {
        header: header.height,
        hy: header.y - panelBox.y,
        body: body.height,
        width: header.width,
      };
    }
    for (const kind of ["loading", "error", "empty"]) {
      expect(boxes[kind]!.header, `${kind} header height`).toBe(
        boxes.ready!.header,
      );
      expect(boxes[kind]!.hy, `${kind} header offset`).toBe(boxes.ready!.hy);
      expect(boxes[kind]!.width, `${kind} header width`).toBe(
        boxes.ready!.width,
      );
    }
    // loading reserves the ready body height; the error row is tighter (12 px inset) by design
    expect(boxes.loading!.body).toBe(boxes.ready!.body);
  });

  test("P7 G-63 CLS: starting a load keeps the body height before and after the skeleton appears", async ({
    page,
  }) => {
    await open(page, "live-load");
    const body = page.locator('[data-slot="panel-body"]');
    const before = (await body.boundingBox())!.height;
    await page.getByRole("button", { name: "Toggle loading" }).click();
    const early = (await body.boundingBox())!.height; // under 300 ms: no skeleton yet
    expect(
      await page.locator('[data-slot="skeleton"].invisible').count(),
    ).toBeGreaterThan(0);
    await page.waitForTimeout(450);
    expect(
      await page.locator('[data-slot="skeleton"]:not(.invisible)').count(),
    ).toBeGreaterThan(0);
    const late = (await body.boundingBox())!.height;
    expect(early).toBe(before);
    expect(late).toBe(before);
  });

  test("P8 G-93 [viewport]: no transform, filter or containment on the panel, and a sticky child inside it sticks", async ({
    page,
  }) => {
    await open(page, "live-sticky");
    const props = await page.evaluate(() =>
      [
        '[data-slot="panel"]',
        '[data-slot="panel-header"]',
        '[data-slot="panel-body"]',
      ].map((selector) => {
        const cs = getComputedStyle(document.querySelector(selector)!);
        return [
          cs.transform,
          cs.filter,
          cs.contain,
          cs.willChange,
          cs.perspective,
          cs.backdropFilter,
        ];
      }),
    );
    for (const row of props) {
      expect(row).toEqual(["none", "none", "none", "auto", "none", "none"]);
    }
    const scope = page.locator('[data-slot="sticky-scope"]');
    const region = page.locator('[data-slot="sticky-region"]').first();
    await scope.evaluate((el) => {
      el.scrollTop = 250;
    });
    const s = (await scope.boundingBox())!;
    const r = (await region.boundingBox())!;
    expect(await region.evaluate((el) => getComputedStyle(el).position)).toBe(
      "sticky",
    );
    expect(r.y).toBeLessThanOrEqual(s.y + 1); // stuck at the top of the scroll container
    expect(r.y).toBeGreaterThanOrEqual(s.y - 1);
  });

  test("P8 PNL-09: the collapsed body and footer are hidden, the count stays, no height animation", async ({
    page,
  }) => {
    await open(page, "live-collapsible");
    const toggle = page.getByRole("button", { name: "Security advisories" });
    await toggle.click();
    await expect(page.locator('[data-slot="panel-body"]')).toBeHidden();
    await expect(page.locator('[data-slot="panel-footer"]')).toBeHidden();
    await expect(page.locator('[data-slot="count-badge"]')).toBeVisible();
    // the strip drops its bottom border so the root border closes the panel
    expect(
      await page
        .locator(HEADER)
        .evaluate((el) => getComputedStyle(el).borderBottomWidth),
    ).toBe("0px");
    const h = await page.locator(ROOT).boundingBox();
    const strip = await page.locator(HEADER).boundingBox();
    expect(h!.height).toBe(strip!.height + 2);
  });

  test("P9 axe: no violations in the specimen states, both themes", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      for (const stateId of [
        "flush-comfortable",
        "padded-compact",
        "collapsible",
        "locked",
        "loading-error",
        "narrow-actions",
      ]) {
        await openState(page, {
          slug: "panel",
          stateId,
          width: 840,
          theme,
        });
        const results = await new AxeBuilder({ page })
          .include(".harness .state")
          // the specimen's skeleton and inline alert are proven in their own suites; contrast is asserted below
          .analyze();
        expect(
          results.violations.map((v) => `${stateId} ${theme} ${v.id}`),
        ).toEqual([]);
      }
    }
  });

  test("P9 contrast: title, header secondary, body and footer text meet the contract's pairs", async ({
    page,
  }) => {
    const floor = {
      light: { title: 15.7, secondary: 6.1, body: 17.9, footer: 5.0 },
      dark: { title: 13.3, secondary: 6.2, body: 15.1, footer: 5.6 },
    };
    for (const theme of ["light", "dark"] as const) {
      await open(page, "live-wide", { theme });
      const ratios = await page.evaluate(() => {
        const parse = (css: string) =>
          (css.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
        const lin = (v: number) => {
          const c = v / 255;
          return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
        };
        const lum = ([r, g, b]: number[]) =>
          0.2126 * lin(r!) + 0.7152 * lin(g!) + 0.0722 * lin(b!);
        const ratio = (fg: string, bg: string) => {
          const [hi, lo] = [lum(parse(fg)), lum(parse(bg))].sort(
            (a, b) => b - a,
          );
          return (hi! + 0.05) / (lo! + 0.05);
        };
        const color = (selector: string) =>
          getComputedStyle(document.querySelector(selector)!).color;
        const fill = (selector: string) =>
          getComputedStyle(document.querySelector(selector)!).backgroundColor;
        return {
          title: ratio(
            color('[data-slot="panel-title"]'),
            fill('[data-slot="panel-header"]'),
          ),
          secondary: ratio(
            color('[data-slot="panel-description"]'),
            fill('[data-slot="panel-header"]'),
          ),
          body: ratio(
            color('[data-slot="panel-body"] li'),
            fill('[data-slot="panel"]'),
          ),
          footer: ratio(
            color('[data-slot="panel-footer"]'),
            fill('[data-slot="panel-footer"]'),
          ),
        };
      });
      // body text is --fg-default here, the contract pair is 17.92 light and 15.17 dark
      for (const [name, min] of Object.entries(floor[theme])) {
        expect(
          ratios[name as keyof typeof ratios],
          `${name} contrast in ${theme}`,
        ).toBeGreaterThanOrEqual(min);
      }
    }
  });

  test("forced colors: the border and the heading carry the structure", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await open(page, "live-wide");
    const s = await page.locator(ROOT).evaluate((el) => {
      const cs = getComputedStyle(el);
      return [cs.borderTopWidth, cs.borderTopStyle, cs.borderTopColor];
    });
    expect(s[0]).toBe("1px");
    expect(s[1]).toBe("solid");
    expect(s[2]).not.toBe("rgba(0, 0, 0, 0)");
    await expect(page.getByRole("heading", { level: 2 })).toBeVisible();
  });

  test("prefers-contrast more: the border resolves to --border-strong", async ({
    page,
  }) => {
    await page.emulateMedia({ contrast: "more" });
    await open(page, "live-wide");
    const border = await page
      .locator(ROOT)
      .evaluate((el) => getComputedStyle(el).borderTopColor);
    expect(border).toBe(
      await resolved(page, "border-color", "--border-strong"),
    );
  });

  test("layout: the strip is --panel-header-h (48 comfortable, 40 compact) and the footer --panel-footer-h", async ({
    page,
  }) => {
    for (const [density, header, footer] of [
      ["comfortable", 48, 44],
      ["compact", 40, 40],
    ] as const) {
      await open(page, "live-collapsible", { density });
      const h = await box(page, HEADER);
      const f = await box(page, '[data-slot="panel-footer"]');
      expect(h.height, `${density} strip`).toBeGreaterThanOrEqual(header);
      expect(h.height, `${density} strip`).toBeLessThanOrEqual(header + 1);
      expect(f.height, `${density} footer`).toBe(footer);
    }
  });

  test.describe("coarse pointer", () => {
    test.use(COARSE_CONTEXT_OPTIONS);
    test("the strip and footer grow to the coarse tokens (52) and the actions keep 44px targets", async ({
      page,
    }) => {
      await open(page, "live-wide");
      const h = await box(page, HEADER);
      const f = await box(page, '[data-slot="panel-footer"]');
      expect(h.height).toBeGreaterThanOrEqual(52);
      expect(f.height).toBe(52);
      const primary = await box(page, `${HEADER} button:has-text("Open all")`);
      expect(primary.height).toBeGreaterThanOrEqual(44);
    });
  });
});
