import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("switch");

const SLUG = "switch";
const sw = (page: Page) => page.getByRole("switch");
const track = (page: Page) => page.locator('[data-slot="switch-track"]');

const box = async (loc: ReturnType<Page["locator"]>) =>
  (await loc.boundingBox())!;
const style = (loc: ReturnType<Page["locator"]>, prop: string) =>
  loc
    .first()
    .evaluate((el, p) => getComputedStyle(el).getPropertyValue(p), prop);

function rgb(css: string) {
  return (css.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
}
const lum = (c: number[]) => {
  const [r, g, b] = c.map((v) => {
    const s = (v ?? 0) / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
};
const ratio = (a: number[], b: number[]) => {
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return (hi! + 0.05) / (lo! + 0.05);
};

const ALL = [
  "off",
  "on",
  "pending",
  "disabled",
  "permission-denied",
  "error-after-toggle",
];

test.describe("switch browser behavior", () => {
  // P1 G-83: row and track boxes are identical across off, on, pending, error, unavailable.
  test("P1 G-83 [visual]: track and row boxes are equal across states", async ({
    page,
  }) => {
    const seen: { id: string; t: [number, number]; row: number }[] = [];
    for (const id of ALL) {
      await openState(page, { slug: SLUG, stateId: id });
      const t = await box(track(page));
      const row = await box(page.locator('[data-slot="switch-row"]'));
      seen.push({ id, t: [t.width, t.height], row: row.height });
    }
    for (const s of seen) {
      expect([s.id, ...s.t]).toEqual([s.id, 32, 20]);
      expect([s.id, s.row]).toEqual([s.id, seen[0]!.row]);
    }
  });

  test("P1 G-83 [visual]: toggling and pending never move the track or grow the row", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "live-async" });
    const before = await box(track(page));
    const rowBefore = await box(page.locator('[data-slot="switch-row"]'));
    await sw(page).click();
    await expect(sw(page)).toHaveAttribute("aria-checked", "false", {
      timeout: 3000,
    });
    await expect(page.getByText("Could not save.")).toBeVisible();
    const after = await box(track(page));
    const rowAfter = await box(page.locator('[data-slot="switch-row"]'));
    expect(after).toEqual(before);
    expect(rowAfter).toEqual(rowBefore);
    await expect(sw(page)).toBeFocused();
  });

  // P2 SWT-07: track sizes per density and pointer, hit area 24px (44px coarse).
  for (const [density, w, h] of [
    ["comfortable", 32, 20],
    ["compact", 28, 16],
  ] as const) {
    test(`P2 SWT-07 [viewport]: track ${w}x${h}, hit area 24px tall, row height (${density})`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "on", density });
      const t = await box(track(page));
      expect([t.width, t.height]).toEqual([w, h]);
      const hit = await box(sw(page));
      expect(hit.height).toBe(24);
      expect(hit.width).toBe(w);
      const thumb = await box(page.locator('[data-slot="switch-thumb"]'));
      expect([thumb.width, thumb.height]).toEqual(
        density === "compact" ? [10, 10] : [14, 14],
      );
      const row = await box(page.locator('[data-slot="switch-row"]'));
      expect(row.height).toBe(density === "compact" ? 36 : 44);
    });
  }

  test("P2 SWT-07 [viewport]: coarse pointer track 40x24, hit area 44px, row 52px", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await openState(page, { slug: SLUG, stateId: "on" });
    const t = await box(track(page));
    expect([t.width, t.height]).toEqual([40, 24]);
    const hit = await box(sw(page));
    expect(hit.height).toBe(44);
    const thumb = await box(page.locator('[data-slot="switch-thumb"]'));
    expect([thumb.width, thumb.height]).toEqual([18, 18]);
    const row = await box(page.locator('[data-slot="switch-row"]'));
    expect(row.height).toBe(52);
    await ctx.close();
  });

  test("P2 SWT-07 [viewport]: the thumb sits at the start off and the end on, centered vertically", async ({
    page,
  }) => {
    for (const [id, atEnd] of [
      ["off", false],
      ["on", true],
    ] as const) {
      await openState(page, { slug: SLUG, stateId: id });
      const t = await box(track(page));
      const th = await box(page.locator('[data-slot="switch-thumb"]'));
      expect(th.y - t.y).toBe(3);
      expect(t.y + t.height - (th.y + th.height)).toBe(3);
      expect(atEnd ? t.x + t.width - (th.x + th.width) : th.x - t.x).toBe(3);
    }
  });

  // P5 G-27: the Tab ring is 2px.
  test("P5 G-27 [keyboard]: Tab shows a 2px ring around the track, not on click", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "on" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(sw(page)).toBeFocused();
    expect(await style(track(page), "outline-width")).toBe("2px");
    expect(await style(track(page), "outline-style")).toBe("solid");
    expect(await style(sw(page), "outline-style")).toBe("none");
  });

  test("P5 G-30 [keyboard]: contrast more raises the ring to 3px", async ({
    page,
  }) => {
    await page.emulateMedia({ contrast: "more" });
    await openState(page, { slug: SLUG, stateId: "on" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    expect(await style(track(page), "outline-width")).toBe("3px");
  });

  test("P5 SWT-06 [keyboard]: Space and Enter toggle in the browser; unavailable keeps focus and shows its tooltip", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "off" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await page.keyboard.press("Space");
    await expect(sw(page)).toHaveAttribute("aria-checked", "true");
    await page.keyboard.press("Enter");
    await expect(sw(page)).toHaveAttribute("aria-checked", "false");
    await openState(page, { slug: SLUG, stateId: "permission-denied" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await expect(sw(page)).toBeFocused();
    await expect(page.getByRole("tooltip").first()).toContainText(
      "Requires settings:write",
    );
    await page.keyboard.press("Space");
    await expect(sw(page)).toHaveAttribute("aria-checked", "false");
    await expect(sw(page)).toBeFocused();
  });

  // P4 G-07 G-08: forced colors and prefers-contrast more.
  test("P4 SWT-04 [visual]: forced colors keep the edge, the fill and the check glyph", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, { slug: SLUG, stateId: "on" });
    const tr = track(page);
    const thumb = page.locator('[data-slot="switch-thumb"]');
    const edge = rgb(await style(tr, "border-top-color"));
    const fill = rgb(await style(tr, "background-color"));
    const thumbFill = rgb(await style(thumb, "background-color"));
    expect(await style(tr, "border-top-width")).toBe("1px");
    expect(edge.join()).not.toBe("0,0,0,0");
    // The thumb and its glyph contrast with the track; the glyph is still drawn.
    expect(ratio(fill, thumbFill)).toBeGreaterThan(1.5);
    expect(await thumb.locator("svg").count()).toBe(1);
    expect(await box(thumb.locator("svg"))).toBeTruthy();
    await openState(page, { slug: SLUG, stateId: "off" });
    const offEdge = await style(track(page), "border-top-color");
    expect(offEdge).not.toBe("rgba(0, 0, 0, 0)");
  });

  test("P4 SWT-04 [visual]: prefers-contrast more keeps the edge and the glyph", async ({
    page,
  }) => {
    await page.emulateMedia({ contrast: "more" });
    await openState(page, { slug: SLUG, stateId: "on" });
    expect(await page.locator('[data-slot="switch-thumb"] svg').count()).toBe(
      1,
    );
    expect(await style(track(page), "border-top-width")).toBe("1px");
  });

  // P6 G-32: reduced motion, the thumb jumps.
  test("P6 G-32 [visual]: reduced motion sets the thumb and track transitions to 0s", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, { slug: SLUG, stateId: "off" });
    const thumb = page.locator('[data-slot="switch-thumb"]');
    expect(await style(thumb, "transition-duration")).toBe("0s");
    expect(await style(track(page), "transition-duration")).toBe("0s");
    expect(await style(thumb, "transform")).toBe("none");
  });

  test("P6 G-87 [visual]: without reduced motion the thumb travels by left over the fast duration, never by transform", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await openState(page, { slug: SLUG, stateId: "off" });
    const thumb = page.locator('[data-slot="switch-thumb"]');
    expect(await style(thumb, "transition-property")).toContain("left");
    expect(await style(thumb, "transform")).toBe("none");
    expect(await style(thumb, "transition-duration")).not.toBe("0s");
  });

  // P7 spec 11: description wraps below cq-sm (vp 480), the switch stays trailing, nothing overflows.
  for (const vp of [479, 480]) {
    test(`P7 spec 11 [viewport]: vp ${vp} wraps the description, switch stays trailing, no overflow`, async ({
      page,
    }) => {
      await openState(page, {
        slug: SLUG,
        stateId: "live-described",
        width: vp + 32,
      });
      const row = await box(page.locator('[data-slot="switch-row"]'));
      const hit = await box(sw(page));
      expect(Math.abs(row.x + row.width - (hit.x + hit.width))).toBeLessThan(1);
      const desc = await box(page.locator('[data-slot="switch-description"]'));
      expect(desc.height).toBeGreaterThan(16);
      const label = await box(page.locator('[data-slot="switch-label"]'));
      expect(desc.y).toBeGreaterThanOrEqual(label.y + label.height - 1);
      const overflow = await page.evaluate(
        () => document.documentElement.scrollWidth - window.innerWidth,
      );
      expect(overflow).toBeLessThanOrEqual(0);
      expect(row.height).toBeGreaterThanOrEqual(64);
    });
  }

  // P8 SWT-03: the contrast pairs of 5.3.
  for (const theme of ["light", "dark"] as const) {
    test(`P8 SWT-03 [contrast]: 5.3 pairs meet their minimum (${theme})`, async ({
      page,
    }) => {
      await openState(page, { slug: SLUG, stateId: "off", theme });
      const surface = rgb(
        await style(page.locator("body"), "background-color"),
      );
      const tr = track(page);
      const bg = rgb(await style(tr, "background-color"));
      const edge = rgb(await style(tr, "border-top-color"));
      const thumb = rgb(
        await style(
          page.locator('[data-slot="switch-thumb"]'),
          "background-color",
        ),
      );
      const label = rgb(
        await style(page.locator('[data-slot="switch-label"]'), "color"),
      );
      expect(ratio(edge, bg)).toBeGreaterThanOrEqual(3);
      expect(ratio(thumb, bg)).toBeGreaterThanOrEqual(4.5);
      expect(ratio(label, surface)).toBeGreaterThanOrEqual(4.5);
      await openState(page, { slug: SLUG, stateId: "on", theme });
      const on = rgb(await style(track(page), "background-color"));
      const onThumb = rgb(
        await style(
          page.locator('[data-slot="switch-thumb"]'),
          "background-color",
        ),
      );
      const glyph = rgb(
        await style(page.locator('[data-slot="switch-thumb"] svg'), "color"),
      );
      expect(ratio(on, bg)).toBeGreaterThanOrEqual(3);
      expect(ratio(glyph, onThumb)).toBeGreaterThanOrEqual(4.5);
    });
  }

  test("P1 SWT-05 [visual]: every state of a panel keeps its row height and track size", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "live-matrix" });
    const rows = await page.locator('[data-slot="switch-row"]').all();
    expect(rows).toHaveLength(5);
    for (const r of rows) expect((await box(r)).height).toBe(44);
    for (const t of await track(page).all()) {
      const b = await box(t);
      expect([b.width, b.height]).toEqual([32, 20]);
    }
  });
});
