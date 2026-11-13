import { expect, test } from "@playwright/test";

import { ECOSYSTEM_IDS } from "../../src/components/ecosystem-tile/ecosystem-tile.registry";
import { openState, visualSuite } from "../support/visual";

visualSuite("ecosystem-tile");

const SIZES = { sm: [20, 12], md: [24, 16], lg: [32, 20] } as const;

test.describe("ecosystem-tile browser behavior", () => {
  test("P1 ECO-01 ECO-02 ECO-03: every glyph x 3 sizes x default, selected, disabled: tile and glyph boxes, colors", async ({
    page,
  }) => {
    await openState(page, { slug: "ecosystem-tile", stateId: "matrix" });
    const marks = page.locator('[data-slot="ecosystem-tile-mark"]');
    expect(await marks.count()).toBe(ECOSYSTEM_IDS.length * 3 * 3);
    const info = await marks.evaluateAll((els) =>
      els.map((el) => {
        const r = el.getBoundingClientRect();
        const svg = el.querySelector("svg")!;
        const g = svg.getBoundingClientRect();
        const root = el.closest("[data-slot=ecosystem-tile]")!;
        return {
          size: root.getAttribute("data-size")!,
          tone: root.hasAttribute("data-disabled")
            ? "disabled"
            : root.hasAttribute("data-selected")
              ? "selected"
              : "default",
          w: r.width,
          h: r.height,
          gw: g.width,
          gh: g.height,
          bg: getComputedStyle(el).backgroundColor,
          fg: getComputedStyle(el).color,
          fill: getComputedStyle(svg).fill,
        };
      }),
    );
    const cssVar = async (name: string, prop: "backgroundColor" | "color") =>
      page.evaluate(
        ([n, p]) => {
          const el = document.createElement("span");
          el.style[p as "color"] = `var(${n})`;
          document.body.appendChild(el);
          const v = getComputedStyle(el)[p as "color"];
          el.remove();
          return v;
        },
        [name, prop] as const,
      );
    const expected = {
      default: [
        await cssVar("--bg-subtle", "backgroundColor"),
        await cssVar("--fg-muted", "color"),
      ],
      // The tile is always neutral: selection is shown by the surface it sits on.
      selected: [
        await cssVar("--bg-subtle", "backgroundColor"),
        await cssVar("--fg-muted", "color"),
      ],
      disabled: [
        await cssVar("--bg-disabled", "backgroundColor"),
        await cssVar("--fg-disabled", "color"),
      ],
    } as const;
    for (const i of info) {
      const [tile, glyph] = SIZES[i.size as keyof typeof SIZES];
      expect([i.w, i.h]).toEqual([tile, tile]);
      expect([i.gw, i.gh]).toEqual([glyph, glyph]);
      const [bg, fg] = expected[i.tone as keyof typeof expected];
      expect(i.bg).toBe(bg);
      expect(i.fg).toBe(fg);
      expect(i.fill).toBe(fg);
    }
  });

  test("P2 ECO-08: named variant has 8px between tile and name, tile centered on the name line", async ({
    page,
  }) => {
    await openState(page, { slug: "ecosystem-tile", stateId: "unknown" });
    const tile = await page
      .locator('[data-slot="ecosystem-tile-mark"]')
      .boundingBox();
    const name = await page
      .locator('[data-slot="ecosystem-name"]')
      .boundingBox();
    expect(tile && name).toBeTruthy();
    expect(name!.x - (tile!.x + tile!.width)).toBe(8);
    const tileMid = tile!.y + tile!.height / 2;
    const nameMid = name!.y + name!.height / 2;
    expect(Math.abs(tileMid - nameMid)).toBeLessThanOrEqual(0.5);
  });

  test("P3 ECO-06: no verdict tint; in a Packages row the tile sits at least 8px from the next content", async ({
    page,
  }) => {
    await openState(page, { slug: "ecosystem-tile", stateId: "table-cells" });
    const html = await page
      .locator('[data-slot="ecosystem-tile"]')
      .first()
      .evaluate((el) => el.outerHTML);
    expect(html).not.toMatch(/verdict/);
    const rows = page.locator('[data-slot="ecosystem-tile"]');
    for (let i = 0; i < (await rows.count()); i++) {
      const tile = (await rows.nth(i).boundingBox())!;
      const next = (await rows
        .nth(i)
        .locator("xpath=following-sibling::span[1]")
        .boundingBox())!;
      expect(next.x - (tile.x + tile.width)).toBeGreaterThanOrEqual(8);
    }
  });

  test("P4 G-07 G-08: forced colors, the glyph follows the system text color", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, { slug: "ecosystem-tile", stateId: "default" });
    const r = await page.evaluate(() => {
      const svg = document.querySelector('[data-slot="ecosystem-tile"] svg')!;
      const probe = document.createElement("span");
      probe.style.color = "CanvasText";
      document.body.appendChild(probe);
      const text = getComputedStyle(probe).color;
      probe.remove();
      return { fill: getComputedStyle(svg).fill, text };
    });
    expect(r.fill).toBe(r.text);
  });

  test("P5 G-83: boxes are identical across default, selected, disabled and loading", async ({
    page,
  }) => {
    const boxes: unknown[] = [];
    for (const stateId of ["default", "selected", "disabled", "loading"]) {
      await openState(page, { slug: "ecosystem-tile", stateId });
      const el = page.locator(".harness .state > :not(.lbl)").first();
      const b = (await el.boundingBox())!;
      boxes.push([b.width, b.height]);
    }
    expect(new Set(boxes.map((b) => JSON.stringify(b))).size).toBe(1);
    // Loading does not shift layout: the live loading root keeps the box before and after the skeleton shows.
    await openState(page, { slug: "ecosystem-tile", stateId: "loading-live" });
    const root = page.locator('[data-slot="ecosystem-tile"]');
    const before = (await root.boundingBox())!;
    await expect(root.locator('[data-slot="skeleton"]')).toBeVisible();
    const after = (await root.boundingBox())!;
    expect([after.width, after.height]).toEqual([before.width, before.height]);
    expect([before.width, before.height]).toEqual([24, 24]);
  });

  test("container widths: the tile is 24px at 360 and 1280 stage widths, coarse pointer unchanged", async ({
    page,
    browser,
  }) => {
    for (const width of [360, 1280]) {
      await openState(page, {
        slug: "ecosystem-tile",
        stateId: "default",
        width,
      });
      const b = (await page
        .locator('[data-slot="ecosystem-tile-mark"]')
        .boundingBox())!;
      expect([b.width, b.height]).toEqual([24, 24]);
    }
    const touch = await browser.newContext({ hasTouch: true });
    const tp = await touch.newPage();
    await openState(tp, { slug: "ecosystem-tile", stateId: "default" });
    const tb = (await tp
      .locator('[data-slot="ecosystem-tile-mark"]')
      .boundingBox())!;
    expect([tb.width, tb.height]).toEqual([24, 24]);
    await touch.close();
  });

  test("reduced motion: the fill and glyph color change is instant; otherwise it eases", async ({
    page,
  }) => {
    const dur = () =>
      page
        .locator('[data-slot="ecosystem-tile-mark"]')
        .evaluate((el) => getComputedStyle(el).transitionDuration);
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await openState(page, { slug: "ecosystem-tile", stateId: "default" });
    expect(await dur()).not.toBe("0s");
    await page.emulateMedia({ reducedMotion: "reduce" });
    expect(await dur()).toBe("0s");
  });

  test("layering and focus: the tile is not a focus stop and a glyph tooltip opens on hover", async ({
    page,
  }) => {
    await openState(page, { slug: "ecosystem-tile", stateId: "default" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    const focusedIsTile = await page.evaluate(
      () => !!document.activeElement?.closest('[data-slot="ecosystem-tile"]'),
    );
    expect(focusedIsTile).toBe(false);
    await page.getByRole("img", { name: "Terraform" }).hover();
    await expect(page.getByRole("tooltip")).toHaveText("Terraform");
  });

  test("ancestor data-selected leaves the tile neutral", async ({ page }) => {
    await openState(page, { slug: "ecosystem-tile", stateId: "selected-card" });
    const r = await page
      .locator('[data-slot="ecosystem-tile-mark"]')
      .evaluate((el) => {
        const p = document.createElement("span");
        p.style.color = "var(--fg-muted)";
        p.style.backgroundColor = "var(--bg-subtle)";
        document.body.appendChild(p);
        const want = getComputedStyle(p);
        const out = {
          color: getComputedStyle(el).color,
          bg: getComputedStyle(el).backgroundColor,
          muted: want.color,
          subtle: want.backgroundColor,
        };
        p.remove();
        return out;
      });
    expect(r.color).toBe(r.muted);
    expect(r.bg).toBe(r.subtle);
  });
});
