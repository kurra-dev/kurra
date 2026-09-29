import { expect, test, type Page } from "@playwright/test";

import {
  planStickyStack,
  type StickyKind,
} from "../../src/components/sticky-regions/sticky-plan";
import { openState, visualSuite } from "../support/visual";

visualSuite("sticky-regions");

// Behavior that needs scrolling and real layout: the fixture module is imported from the dev server
// and mounted over the harness page (see sticky-regions.fixtures.ts).
const ALL: StickyKind[] = [
  "top-bar",
  "condensed-header",
  "toolbar",
  "column-header",
  "bottom-bar",
];

const FIXTURE = "/src/components/sticky-regions/sticky-regions.fixtures.ts";

type Opts = {
  kinds: StickyKind[];
  secondBottom?: boolean;
  rows?: number;
  input?: boolean;
  trapped?: boolean;
};

async function mount(
  page: Page,
  opts: Opts,
  theme: "light" | "dark" = "light",
) {
  await openState(page, { slug: "sticky-regions", stateId: "live", theme });
  await page.evaluate(
    async ({ o, mod }) => {
      const m = await import(/* @vite-ignore */ mod);
      const host = document.createElement("div");
      host.id = "fx";
      host.style.cssText =
        "position:fixed;inset:0;z-index:var(--z-toast);background:var(--bg-surface)";
      document.body.appendChild(host);
      m.mountStickyFixture(host, o);
    },
    { o: opts, mod: FIXTURE },
  );
  await page.locator('[data-fixture="scope"]').waitFor();
  await page.waitForFunction(() => {
    const el = document.querySelector<HTMLElement>('[data-fixture="scope"]');
    return !!el && el.style.getPropertyValue("--x-sticky-stack-h") !== "";
  });
  await page.waitForTimeout(100);
}

const positioned = (page: Page, root = "#fx") =>
  page.evaluate((rootSel) => {
    return [...document.querySelectorAll<HTMLElement>(`${rootSel} *`)]
      .filter((el) =>
        ["sticky", "fixed"].includes(getComputedStyle(el).position),
      )
      .map((el) => ({
        fixture: el.getAttribute("data-fixture"),
        slot: el.getAttribute("data-slot"),
        height: el.getBoundingClientRect().height,
      }));
  }, root);

const viewports = [
  [1440, 900],
  [1366, 600],
  [844, 390],
  [720, 900],
  [390, 844],
  [640, 450], // 200% zoom of 1280x900
] as const;

test.describe("sticky-regions browser behavior", () => {
  for (const [w, h] of viewports) {
    test(`P1 STK-01 [viewport]: ${w}x${h} keeps sticky and fixed elements within 40 percent`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: w, height: h });
      await mount(page, { kinds: ALL });
      const sum = (await positioned(page)).reduce((n, e) => n + e.height, 0);
      expect(sum).toBeLessThanOrEqual(0.4 * h);
    });
  }

  for (const h of [499, 500, 639, 640]) {
    test(`P2 STK-02 [viewport]: height ${h} releases what planStickyStack releases`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: 1280, height: h });
      await mount(page, { kinds: ALL });
      const measured = await page.evaluate(() =>
        [
          ...document.querySelectorAll<HTMLElement>(
            '#fx [data-slot="sticky-region"]',
          ),
        ].map((el) => ({
          kind: el.getAttribute("data-fixture") as string,
          height: el.getBoundingClientRect().height,
          position: getComputedStyle(el).position,
        })),
      );
      const plan = planStickyStack({
        layoutHeight: h,
        visualHeight: h,
        editableFocused: false,
        regions: measured.map((m) => ({
          kind: m.kind as StickyKind,
          height: m.height,
        })),
      });
      const isStatic = measured
        .filter((m) => m.position === "static")
        .map((m) => m.kind)
        .sort();
      expect(isStatic).toEqual([...plan.released].sort());
      if (h === 499)
        expect(isStatic).toEqual([
          "column-header",
          "condensed-header",
          "toolbar",
        ]);
      if (h === 500) expect(isStatic).toEqual(["condensed-header"]);
      if (h === 640) expect(isStatic).toEqual([]);
    });
  }

  for (const theme of ["light", "dark"] as const) {
    test(`P3 STK-07 [visual]: stuck regions get a 1px edge, --shadow-sticky, an opaque fill and no shift (${theme})`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: 1280, height: 900 });
      await mount(page, { kinds: ALL }, theme);
      const before = await page.evaluate(() =>
        [
          ...document.querySelectorAll<HTMLElement>(
            '#fx [data-slot="sticky-region"]',
          ),
        ].map((el) => el.getBoundingClientRect().height),
      );
      await page
        .locator('[data-fixture="scope"]')
        .evaluate((el) => (el.scrollTop = 500));
      await expect(page.locator('[data-fixture="bottom-bar"]')).toHaveAttribute(
        "data-stuck",
        "",
      );
      const res = await page.evaluate(() => {
        const probe = document.createElement("div");
        probe.style.cssText =
          "border:1px solid var(--border-default);box-shadow:var(--shadow-sticky)";
        document.body.appendChild(probe);
        const pcs = getComputedStyle(probe);
        const expected = { border: pcs.borderTopColor, shadow: pcs.boxShadow };
        probe.remove();
        const regions = [
          ...document.querySelectorAll<HTMLElement>(
            '#fx [data-slot="sticky-region"]',
          ),
        ].map((el) => {
          const cs = getComputedStyle(el);
          const edge =
            el.getAttribute("data-fixture") === "bottom-bar" ? "Top" : "Bottom";
          return {
            kind: el.getAttribute("data-fixture"),
            stuck: el.hasAttribute("data-stuck"),
            width: (cs as unknown as Record<string, string>)[
              `border${edge}Width`
            ],
            color: (cs as unknown as Record<string, string>)[
              `border${edge}Color`
            ],
            shadow: cs.boxShadow,
            bg: cs.backgroundColor,
            height: el.getBoundingClientRect().height,
          };
        });
        return { expected, regions };
      });
      expect(res.regions).toHaveLength(5);
      res.regions.forEach((r, i) => {
        expect(r.stuck, r.kind ?? "").toBe(true);
        expect(r.width).toBe("1px");
        expect(r.color).toBe(res.expected.border);
        expect(r.shadow).toContain(res.expected.shadow);
        expect(r.bg).toMatch(/^rgb\(/); // opaque: no alpha channel
        expect(r.height).toBe(before[i]);
      });
    });
  }

  test("P3 STK-07 [visual]: not stuck at scroll 0, the edge is reserved and transparent", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 900 });
    await mount(page, { kinds: ["top-bar", "toolbar"] });
    const toolbar = page.locator('[data-fixture="toolbar"]');
    await expect(toolbar).not.toHaveAttribute("data-stuck", "");
    const cs = await toolbar.evaluate((el) => {
      const s = getComputedStyle(el);
      return {
        w: s.borderBottomWidth,
        c: s.borderBottomColor,
        shadow: s.boxShadow,
      };
    });
    expect(cs).toEqual({ w: "1px", c: "rgba(0, 0, 0, 0)", shadow: "none" });
  });

  test("P4 STK-07 [visual]: forced-colors removes the shadow and keeps the 1px border", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.emulateMedia({ forcedColors: "active" });
    await mount(page, { kinds: ["top-bar", "toolbar"] });
    await page
      .locator('[data-fixture="scope"]')
      .evaluate((el) => (el.scrollTop = 300));
    const toolbar = page.locator('[data-fixture="toolbar"]');
    await expect(toolbar).toHaveAttribute("data-stuck", "");
    const cs = await toolbar.evaluate((el) => {
      const s = getComputedStyle(el);
      return {
        w: s.borderBottomWidth,
        style: s.borderBottomStyle,
        shadow: s.boxShadow,
      };
    });
    expect(cs).toEqual({ w: "1px", style: "solid", shadow: "none" });
  });

  test("P5 STK-06 [keyboard][viewport]: Tab and Shift+Tab never leave a control under the stack", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 900 });
    await mount(page, {
      kinds: ["top-bar", "toolbar", "column-header"],
      rows: 60,
    });
    const scope = page.locator('[data-fixture="scope"]');
    const check = () =>
      scope.evaluate((sc) => {
        const a = document.activeElement as HTMLElement;
        const stack = parseFloat(
          sc.style.getPropertyValue("--x-sticky-stack-h"),
        );
        const measured = [
          ...sc.querySelectorAll<HTMLElement>('[data-slot="sticky-region"]'),
        ].reduce((n, r) => n + r.getBoundingClientRect().height, 0);
        return {
          gap:
            a.getBoundingClientRect().top -
            (sc.getBoundingClientRect().top + stack),
          padding: getComputedStyle(sc).scrollPaddingTop,
          stack,
          measured,
        };
      });
    await page.locator("button", { hasText: "Row 0" }).focus();
    for (let i = 0; i < 40; i++) {
      await page.keyboard.press("Tab");
      const r = await check();
      expect(r.gap).toBeGreaterThanOrEqual(-0.5);
      expect(r.padding).toBe(`${r.stack}px`);
      expect(r.stack).toBe(r.measured);
    }
    for (let i = 0; i < 40; i++) {
      await page.keyboard.press("Shift+Tab");
      expect((await check()).gap).toBeGreaterThanOrEqual(-0.5);
    }
  });

  test("P6 STK-08 [viewport][keyboard]: a 60 percent visual viewport hides the bottom bar while a field has focus", async ({
    page,
  }) => {
    await page.addInitScript(() => {
      const listeners: (() => void)[] = [];
      Object.defineProperty(window, "visualViewport", {
        configurable: true,
        value: {
          get height() {
            return window.innerHeight * 0.6;
          },
          addEventListener: (_: string, fn: () => void) => listeners.push(fn),
          removeEventListener: () => undefined,
        },
      });
    });
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize({ width: 390, height: 844 });
    await mount(page, {
      kinds: ["top-bar", "toolbar", "bottom-bar"],
      input: true,
    });
    const bar = page.locator('[data-fixture="bottom-bar"]');
    await expect(bar).toBeVisible();
    await page.getByRole("textbox", { name: "Note" }).focus();
    await expect(bar).toBeHidden();
    await expect
      .poll(() =>
        page.evaluate(() => {
          const r = document.querySelector("input")?.getBoundingClientRect();
          return !!r && r.top >= 0 && r.bottom <= window.innerHeight * 0.6 + 1;
        }),
      )
      .toBe(true);
    await page.getByRole("textbox", { name: "Note" }).blur();
    await expect(bar).toBeVisible();
  });

  test("P7 STK-05 [viewport]: two bottom bars mount, only one is bottom-fixed; padding equals the safe inset", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await openState(page, { slug: "sticky-regions", stateId: "live" });
    await page.evaluate(() =>
      document.documentElement.style.setProperty("--safe-b", "34px"),
    );
    await mount(page, { kinds: ["top-bar", "bottom-bar"], secondBottom: true });
    await page.evaluate(() =>
      document.documentElement.style.setProperty("--safe-b", "34px"),
    );
    const bottoms = (await positioned(page)).filter((e) =>
      e.fixture?.startsWith("bottom-bar"),
    );
    expect(bottoms.map((b) => b.fixture)).toEqual(["bottom-bar"]);
    const pad = await page
      .locator('[data-fixture="bottom-bar"]')
      .evaluate((el) => getComputedStyle(el).paddingBottom);
    expect(pad).toBe("34px");
    expect(
      await page
        .locator('[data-fixture="bottom-bar-2"]')
        .evaluate((el) => getComputedStyle(el).position),
    ).toBe("static");
  });

  test("P8 STK-04 [lint][visual]: only sticky regions are sticky or fixed on the specimen state", async ({
    page,
  }) => {
    await openState(page, { slug: "sticky-regions", stateId: "live" });
    const found = await positioned(page, "body");
    expect(found.length).toBeGreaterThan(0);
    // the app-wide overlay root and live-region dev log are fixed by their own contracts
    const own = found.filter(
      (f) =>
        f.slot !== "overlay-stack-root" && !f.slot?.startsWith("live-region"),
    );
    expect(own.length).toBeGreaterThan(0);
    for (const f of own) expect(f.slot).toBe("sticky-region");
  });

  test("P10 G-32 [visual]: reduced motion leaves edge and shadow with a 0s transition", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize({ width: 1280, height: 900 });
    await mount(page, { kinds: ["top-bar", "toolbar"] });
    const d = await page
      .locator('[data-fixture="toolbar"]')
      .evaluate((el) => getComputedStyle(el).transitionDuration);
    expect(d).toBe("0s");
  });

  test("P11 G-93 [viewport]: a region under a transformed ancestor logs a dev error", async ({
    page,
  }) => {
    const errors: string[] = [];
    page.on("console", (m) => m.type() === "error" && errors.push(m.text()));
    await page.setViewportSize({ width: 1280, height: 900 });
    await mount(page, { kinds: ["toolbar"], trapped: true });
    expect(errors.some((e) => e.includes("G-93"))).toBe(true);
  });

  test("P13 STK-10 [viewport]: scroll-padding-bottom equals the bottom bar, focus never ends under it", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await mount(page, {
      kinds: ["top-bar", "bottom-bar"],
      rows: 40,
      input: true,
    });
    const scope = page.locator('[data-fixture="scope"]');
    const barHeight = await page
      .locator('[data-fixture="bottom-bar"]')
      .evaluate((el) => el.getBoundingClientRect().height);
    expect(
      await scope.evaluate((el) => getComputedStyle(el).scrollPaddingBottom),
    ).toBe(`${barHeight}px`);
    await page.locator("button", { hasText: "Row 0" }).focus();
    for (let i = 0; i < 41; i++) {
      await page.keyboard.press("Tab");
      const gap = await page.evaluate(() => {
        const a = document.activeElement as HTMLElement;
        const bar = document.querySelector(
          '[data-fixture="bottom-bar"]',
        ) as HTMLElement;
        return (
          bar.getBoundingClientRect().top - a.getBoundingClientRect().bottom
        );
      });
      expect(gap).toBeGreaterThanOrEqual(-0.5);
    }
  });

  test("P13 STK-10 [viewport]: scroll-padding-bottom is 0 with no bottom bar", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await mount(page, { kinds: ["top-bar", "toolbar"] });
    expect(
      await page
        .locator('[data-fixture="scope"]')
        .evaluate((el) => getComputedStyle(el).scrollPaddingBottom),
    ).toBe("0px");
  });

  test("P13 STK-10 [viewport]: scroll-padding-bottom is 0 while the keyboard is open", async ({
    page,
  }) => {
    await page.addInitScript(() => {
      Object.defineProperty(window, "visualViewport", {
        configurable: true,
        value: {
          get height() {
            return window.innerHeight * 0.6;
          },
          addEventListener: () => undefined,
          removeEventListener: () => undefined,
        },
      });
    });
    await page.setViewportSize({ width: 390, height: 844 });
    await mount(page, { kinds: ["top-bar", "bottom-bar"], input: true });
    await page.getByRole("textbox", { name: "Note" }).focus();
    await expect(page.locator('[data-fixture="bottom-bar"]')).toBeHidden();
    expect(
      await page
        .locator('[data-fixture="scope"]')
        .evaluate((el) => getComputedStyle(el).scrollPaddingBottom),
    ).toBe("0px");
  });
});
