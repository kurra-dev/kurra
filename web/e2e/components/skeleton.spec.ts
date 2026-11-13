import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("skeleton");

// Browser cases for the rows a screenshot of the specimen cannot show. They mount a small region
// (src/components/skeleton/skeleton.probe.tsx, imported through Vite) into the harness page, so the
// stage container `vp`, tokens, density and pointer are the real ones.
type Probe = { set: (v: "ready" | "loading" | "error") => void };
declare global {
  interface Window {
    __probe: Probe;
    __cls: number;
  }
}

async function mount(page: Page, kind: "table" | "panel") {
  await page.evaluate(async (k) => {
    window.__cls = 0;
    new PerformanceObserver((list) => {
      for (const e of list.getEntries() as unknown as {
        value: number;
        hadRecentInput: boolean;
      }[]) {
        if (!e.hadRecentInput) window.__cls += e.value;
      }
    }).observe({ type: "layout-shift", buffered: false });
    const url = "/src/components/skeleton/skeleton.probe.tsx";
    const mod = (await import(/* @vite-ignore */ url)) as {
      mountProbe: (h: HTMLElement, k: "table" | "panel") => Probe;
    };
    const host = document.createElement("div");
    host.id = "probe-host";
    document.querySelector(".state")!.appendChild(host);
    window.__probe = mod.mountProbe(host, k);
  }, kind);
  await page.locator('[data-probe="region"]').waitFor();
}

const setStatus = (page: Page, v: "ready" | "loading" | "error") =>
  page.evaluate((s) => window.__probe.set(s), v);

const rowHeights = (page: Page) =>
  page.evaluate(() =>
    [...document.querySelectorAll('[data-slot="skeleton-row"]')].map(
      (r) => r.getBoundingClientRect().height,
    ),
  );

const showSkeleton = async (page: Page) => {
  await setStatus(page, "loading");
  await page.waitForTimeout(400);
  await expect(
    page.locator('[data-probe="region"] [data-slot="skeleton"]').first(),
  ).toBeVisible();
};

test.describe("skeleton browser behavior", () => {
  // P1 SKL-03. `vp` measures the content box: stage width minus 32.
  for (const [vp, twoLine, p3] of [
    [719, true, false],
    [720, false, false],
    [959, false, false],
    [960, false, true],
  ] as const) {
    test(`P1 SKL-03 [viewport]: vp ${vp}px, two-line rows ${twoLine}, priority 3 ${p3 ? "shown" : "hidden"}`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: 1200, height: 900 });
      await openState(page, {
        slug: "skeleton",
        stateId: "text-line",
        width: vp + 32,
      });
      const measured = await page.evaluate(() => {
        const st = getComputedStyle(document.querySelector(".stage")!);
        return (
          parseFloat(st.width) -
          parseFloat(st.paddingLeft) -
          parseFloat(st.paddingRight) -
          (st.boxSizing === "border-box"
            ? parseFloat(st.borderLeftWidth) + parseFloat(st.borderRightWidth)
            : 0)
        );
      });
      expect(Math.round(measured)).toBe(vp);
      await mount(page, "table");
      await showSkeleton(page);
      const [h] = await rowHeights(page);
      expect(h).toBe(twoLine ? 60 : 40);
      const p3Visible = await page
        .locator('[data-slot="skeleton-row"]')
        .first()
        .locator('[data-priority="3"]')
        .isVisible();
      expect(p3Visible).toBe(p3);
      const secondBar = await page
        .locator('[data-slot="skeleton-row"]')
        .first()
        .locator("> div")
        .nth(1)
        .locator('[data-slot="skeleton"]')
        .count();
      expect(secondBar).toBeGreaterThan(0);
    });
  }

  // P2 SKL-02: pending, skeleton and content heights, and the shift of what sits below.
  for (const kind of ["panel", "table"] as const) {
    test(`P2 SKL-02 [viewport]: ${kind} region height within 1px, CLS at most 0.1`, async ({
      page,
    }) => {
      await openState(page, { slug: "skeleton", stateId: "text-line" });
      await mount(page, kind);
      const region = page.locator('[data-probe="region"]');
      const after = page.locator('[data-probe="after"]');
      const measure = async () => ({
        h: (await region.boundingBox())!.height,
        top: (await after.boundingBox())!.y,
      });
      const content = await measure();
      await setStatus(page, "loading");
      await page.waitForTimeout(100);
      await expect(region.locator('[data-slot="skeleton"]')).toHaveCount(0);
      const pending = await measure();
      await page.waitForTimeout(300);
      await expect(
        page.locator('[data-probe="region"] [data-slot="skeleton"]').first(),
      ).toBeVisible();
      const shown = await measure();
      await setStatus(page, "ready");
      await page.waitForTimeout(700);
      await expect(region.locator('[data-slot="skeleton"]')).toHaveCount(0);
      const after2 = await measure();
      for (const m of [pending, shown, after2]) {
        expect(Math.abs(m.h - content.h)).toBeLessThanOrEqual(1);
        expect(Math.abs(m.top - content.top)).toBeLessThanOrEqual(1);
      }
      expect(await page.evaluate(() => window.__cls)).toBeLessThanOrEqual(0.1);
    });
  }

  // P4 G-08: the 1px transparent border becomes a visible system color, box size unchanged.
  test("P4 G-08 [visual]: forced colors show the 1px border and keep the box size", async ({
    page,
  }) => {
    await openState(page, { slug: "skeleton", stateId: "text-line" });
    await mount(page, "panel");
    await showSkeleton(page);
    const bar = page
      .locator('[data-probe="region"] [data-slot="skeleton"]')
      .first();
    const before = await bar.boundingBox();
    await page.emulateMedia({ forcedColors: "active" });
    await page.waitForTimeout(100);
    const info = await bar.evaluate((el) => {
      const s = getComputedStyle(el);
      return {
        c: s.borderTopColor,
        w: s.borderTopWidth,
        style: s.borderTopStyle,
      };
    });
    expect(info.w).toBe("1px");
    expect(info.style).toBe("solid");
    expect(info.c).not.toMatch(/rgba\(0, 0, 0, 0\)|transparent/);
    const forced = await bar.boundingBox();
    expect(forced!.width).toBe(before!.width);
    expect(forced!.height).toBe(before!.height);
  });

  // P5 SKL-04: nothing animates in either motion mode, and the pixels are identical.
  test("P5 SKL-04 [visual]: reduced and normal motion are identical, no animation", async ({
    page,
  }) => {
    await openState(page, { slug: "skeleton", stateId: "text-line" });
    await mount(page, "panel");
    await showSkeleton(page);
    const region = page.locator('[data-probe="region"]');
    const shots: Buffer[] = [];
    for (const reducedMotion of ["reduce", "no-preference"] as const) {
      await page.emulateMedia({ reducedMotion });
      await page.waitForTimeout(150);
      const anim = await page
        .locator('[data-slot="skeleton"]')
        .evaluateAll((els) =>
          els.map((e) => {
            const s = getComputedStyle(e);
            return [s.animationName, s.transitionDuration];
          }),
        );
      for (const [name, dur] of anim) {
        expect(name).toBe("none");
        expect(dur).toBe("0s");
      }
      shots.push(await region.screenshot({ animations: "allow" }));
      await page.waitForTimeout(300);
      shots.push(await region.screenshot({ animations: "allow" }));
    }
    for (const s of shots) expect(s.equals(shots[0]!)).toBe(true);
  });

  // P6 SKL-13: focus stays on an outside control through show and swap; nothing inside is focusable.
  test("P6 SKL-13 [keyboard]: focus stays through show and swap, region has no tab stop", async ({
    page,
  }) => {
    await openState(page, { slug: "skeleton", stateId: "text-line" });
    await mount(page, "table");
    const before = page.locator('[data-probe="before"]');
    await before.focus();
    await showSkeleton(page);
    await expect(before).toBeFocused();
    await setStatus(page, "ready");
    await page.waitForTimeout(700);
    await expect(before).toBeFocused();
    await setStatus(page, "loading");
    await page.waitForTimeout(400);
    await page.keyboard.press("Tab");
    await expect(page.locator('[data-probe="next"]')).toBeFocused();
    expect(
      await page
        .locator('[data-probe="region"]')
        .locator("a, button, input, select, textarea, [tabindex]")
        .count(),
    ).toBe(0);
  });

  // P7 G-21: on a touch device the rows follow the coarse row token (D-21: 52px, not the map's 48).
  test("P7 G-21 [viewport]: hasTouch rows use the coarse row height", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      hasTouch: true,
      viewport: { width: 1200, height: 900 },
    });
    const page = await ctx.newPage();
    await openState(page, {
      slug: "skeleton",
      stateId: "text-line",
      width: 1000,
    });
    await mount(page, "table");
    await showSkeleton(page);
    const token = await page.evaluate(() =>
      parseFloat(
        getComputedStyle(document.documentElement).getPropertyValue(
          "--row-h",
        ) || getComputedStyle(document.body).getPropertyValue("--row-h"),
      ),
    );
    const rows = await rowHeights(page);
    expect(rows).toHaveLength(5);
    for (const h of rows) {
      expect(h).toBeGreaterThanOrEqual(44);
      expect(h).toBe(token);
    }
    await ctx.close();
  });

  // P9: decorative fills are exempt from contrast; the tokens must exist in both themes.
  for (const theme of ["light", "dark"] as const) {
    test(`P9 contrast [contrast]: skeleton tokens exist (${theme})`, async ({
      page,
    }) => {
      await openState(page, { slug: "skeleton", stateId: "text-line", theme });
      const t = await page.evaluate(() => {
        const s = getComputedStyle(document.documentElement);
        return [
          "--skeleton-base",
          "--skeleton-shine",
          "--skeleton-delay",
          "--skeleton-min",
        ].map((n) => s.getPropertyValue(n).trim());
      });
      for (const v of t) expect(v).not.toBe("");
      expect(t[2]).toBe("300ms");
      expect(t[3]).toBe("500ms");
    });
  }
});
