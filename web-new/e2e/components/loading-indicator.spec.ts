import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("loading-indicator");

const SLUG = "loading-indicator";

async function rgbOf(page: Page, css: string) {
  return page.evaluate((c) => {
    const probe = document.createElement("i");
    probe.style.color = c;
    document.body.append(probe);
    const resolved = getComputedStyle(probe).color;
    probe.remove();
    const ctx = document.createElement("canvas").getContext("2d")!;
    ctx.fillStyle = "#000";
    ctx.fillStyle = resolved;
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

// The 300 ms delay (LDG-01) hides live indicators right after mount.
const settle = (page: Page) => page.waitForTimeout(450);

test.describe("loading-indicator browser behavior", () => {
  // P1 LDG-10: the spinner box center never moves while the arc turns.
  test("P1 LDG-10 [visual]: center identical to 0.01px over 20 frames at 12, 16 and 20", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "live-spinners" });
    await settle(page);
    const frames = await page.evaluate(
      () =>
        new Promise<
          { size: string; box: number[]; arc: number[]; turn: string }[][]
        >((resolve) => {
          const spinners = [
            ...document.querySelectorAll<HTMLElement>('[data-slot="spinner"]'),
          ];
          const out: {
            size: string;
            box: number[];
            arc: number[];
            turn: string;
          }[][] = [];
          const sample = () => {
            out.push(
              spinners.map((s) => {
                const b = s.getBoundingClientRect();
                const a = s.querySelector("svg")!.getBoundingClientRect();
                return {
                  size: s.dataset["size"]!,
                  box: [b.x + b.width / 2, b.y + b.height / 2],
                  arc: [a.x + a.width / 2, a.y + a.height / 2],
                  turn: getComputedStyle(s.querySelector("svg")!).transform,
                };
              }),
            );
            if (out.length < 20) requestAnimationFrame(sample);
            else resolve(out);
          };
          requestAnimationFrame(sample);
        }),
    );
    expect(frames).toHaveLength(20);
    for (let i = 0; i < 3; i++) {
      const first = frames[0]![i]!;
      for (const f of frames) {
        const s = f[i]!;
        expect(Math.abs(s.box[0]! - first.box[0]!)).toBeLessThan(0.01);
        expect(Math.abs(s.box[1]! - first.box[1]!)).toBeLessThan(0.01);
        expect(Math.abs(s.arc[0]! - first.box[0]!)).toBeLessThan(0.01);
        expect(Math.abs(s.arc[1]! - first.box[1]!)).toBeLessThan(0.01);
      }
      // The arc really turns (not a vacuous pass).
      expect(new Set(frames.map((f) => f[i]!.turn)).size).toBeGreaterThan(1);
    }
    expect(frames[0]!.map((s) => s.size)).toEqual(["12", "16", "20"]);
  });

  // P2 LDG-02: the busy button keeps its box.
  test("P2 LDG-02 [visual]: button width and height equal before and after busy, label kept", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "live-button" });
    const busy = page.locator('[data-probe="busy"]');
    const before = (await busy.boundingBox())!;
    await page.locator('[data-probe="toggle"]').click();
    await expect(busy).toHaveAttribute("aria-busy", "true");
    await expect(busy).toHaveAttribute("aria-disabled", "true");
    // Busy semantics are at once; the reserved spinner slot stays hidden until the delay.
    await expect(page.locator('[data-slot="spinner"]')).toBeHidden();
    await settle(page);
    await expect(page.locator('[data-slot="spinner"]')).toBeVisible();
    const after = (await busy.boundingBox())!;
    expect(after.width).toBe(before.width);
    expect(after.height).toBe(before.height);
    await expect(busy).toContainText("Rotate credential");
    await busy.focus();
    await expect(busy).toBeFocused();
  });

  // P4 G-07 G-08: forced colors and contrast more.
  test("P4 G-07 G-08 [visual]: forced colors fill Highlight, border CanvasText, numbers kept; contrast more edge", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "live-progress" });
    await settle(page);
    await page.emulateMedia({ forcedColors: "active" });
    const bar = page.locator('[data-slot="loading-progress-bar"]').first();
    const fill = bar.locator("> div");
    const highlight = await page.evaluate(() => {
      const probe = document.createElement("div");
      probe.style.background = "Highlight";
      probe.style.borderColor = "CanvasText";
      probe.style.borderStyle = "solid";
      document.body.append(probe);
      const c = getComputedStyle(probe);
      const r = [c.backgroundColor, c.borderTopColor];
      probe.remove();
      return r;
    });
    expect(
      await fill.evaluate((e) => getComputedStyle(e).backgroundColor),
    ).toBe(highlight[0]);
    const edge = await bar.evaluate((e) => {
      const c = getComputedStyle(e);
      return [c.borderTopWidth, c.borderTopColor];
    });
    expect(edge[0]).toBe("1px");
    expect(edge[1]).toBe(highlight[1]);
    await expect(page.getByText("48 of 120 packages")).toBeVisible();
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    const strong = await rgbOf(page, "var(--border-strong)");
    const more = await bar.evaluate((e) => {
      const c = getComputedStyle(e);
      return [c.borderTopWidth, c.borderTopColor];
    });
    expect(more[0]).toBe("1px");
    expect(more[1]).toBe(`rgb(${strong.join(", ")})`);
  });

  // P5 LDG-08: reduced motion slows the spinner and stills the indeterminate bar.
  test("P5 LDG-08 [visual]: reduced motion spinner 2400 ms, indeterminate static half fill; otherwise 900 ms and sliding", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "live-progress" });
    await settle(page);
    await page.emulateMedia({ reducedMotion: "reduce" });
    const read = () =>
      page.evaluate(() => {
        const spin = document.createElement("span");
        spin.dataset["slot"] = "spinner";
        spin.innerHTML = "<svg></svg>";
        document.body.append(spin);
        const s = getComputedStyle(spin.firstElementChild!);
        const spinner = [s.animationDuration, s.animationName];
        spin.remove();
        const bars = document.querySelectorAll(
          '[data-slot="loading-progress-bar"]',
        );
        const track = bars[1]!;
        const fill = track.firstElementChild as HTMLElement;
        const f = getComputedStyle(fill);
        return {
          spinner,
          animation: f.animationName,
          fillW: fill.getBoundingClientRect().width,
          trackW: track.getBoundingClientRect().width,
          text: document.body.innerText,
        };
      });
    const reduced = await read();
    expect(reduced.spinner).toEqual(["2.4s", "loading-indicator-spin"]);
    expect(reduced.animation).toBe("none");
    expect(Math.abs(reduced.fillW - reduced.trackW / 2)).toBeLessThan(0.5);
    expect(reduced.text).toContain("Runs in the background.");
    await page.emulateMedia({ reducedMotion: "no-preference" });
    const full = await read();
    expect(full.spinner).toEqual(["0.9s", "loading-indicator-spin"]);
    expect(full.animation).toBe("loading-indicator-slide");
    expect(full.fillW).toBeLessThan(full.trackW / 2);
  });

  // P6 LDG-09: toggling refreshing shifts nothing.
  test("P6 LDG-09 [viewport]: siblings do not move and CLS is 0 when refreshing toggles", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "live-refresh" });
    const box = async (probe: string) =>
      (await page.locator(`[data-probe="${probe}"]`).boundingBox())!;
    const before = [
      await box("before"),
      await box("refresh"),
      await box("after"),
    ];
    await page.evaluate(() => {
      const w = window as unknown as { __cls: number };
      w.__cls = 0;
      new PerformanceObserver((list) => {
        for (const e of list.getEntries() as (PerformanceEntry & {
          value: number;
          hadRecentInput: boolean;
        })[])
          if (!e.hadRecentInput) w.__cls += e.value;
      }).observe({ type: "layout-shift", buffered: true });
    });
    await page.locator('[data-probe="toggle"]').click();
    await settle(page);
    await expect(page.locator('[data-slot="spinner"]')).toBeVisible();
    await page.locator('[data-probe="toggle"]').click();
    await page.waitForTimeout(900);
    for (const [i, probe] of ["before", "refresh", "after"].entries()) {
      expect(await box(probe)).toEqual(before[i]);
    }
    expect(
      await page.evaluate(() => (window as unknown as { __cls: number }).__cls),
    ).toBe(0);
  });

  // P7 part 11: label wraps, never clips, no horizontal scroll at vp 479 and 480.
  for (const [w, vp] of [
    [511, 479],
    [512, 480],
  ] as const) {
    test(`P7 part 11 [viewport]: vp ${vp} the long label wraps above the bar, no horizontal scroll`, async ({
      page,
    }) => {
      await openState(page, {
        slug: SLUG,
        stateId: "live-long-label",
        width: w,
      });
      await settle(page);
      const label = (await page
        .locator('[data-slot="loading-progress-label"]')
        .boundingBox())!;
      const bar = (await page
        .locator('[data-slot="loading-progress-bar"]')
        .boundingBox())!;
      expect(label.height).toBeGreaterThan(20);
      expect(label.y + label.height).toBeLessThanOrEqual(bar.y);
      const scroll = await page.evaluate(() => {
        const root = document.querySelector<HTMLElement>(
          '[data-slot="loading-progress"]',
        )!;
        return [
          document.documentElement.scrollWidth -
            document.documentElement.clientWidth,
          root.scrollWidth - root.clientWidth,
        ];
      });
      expect(scroll).toEqual([0, 0]);
      expect(bar.width).toBeGreaterThanOrEqual(160);
    });
  }

  // P9 5.3 pairs.
  for (const theme of ["light", "dark"] as const) {
    test(`P9 5.3 [contrast]: spinner and fill pairs meet 3:1 in ${theme}`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "live-progress", theme });
      await settle(page);
      const c = await page.evaluate(() => {
        const cs = (e: Element) => getComputedStyle(e);
        const surface = cs(document.body).backgroundColor;
        const bar = document.querySelector(
          '[data-slot="loading-progress-bar"]',
        )!;
        return {
          surface,
          track: cs(bar).backgroundColor,
          fill: cs(bar.firstElementChild!).backgroundColor,
        };
      });
      const brandOnTrack = ratio(
        await rgbOf(page, c.fill),
        await rgbOf(page, c.track),
      );
      expect(brandOnTrack).toBeGreaterThanOrEqual(3);
      const brand = await rgbOf(page, "var(--brand)");
      const onBrand = await rgbOf(page, "var(--on-brand)");
      expect(ratio(brand, onBrand)).toBeGreaterThanOrEqual(3);
      const surface = await rgbOf(page, "var(--bg-surface)");
      expect(ratio(brand, surface)).toBeGreaterThanOrEqual(3);
    });
  }
});
