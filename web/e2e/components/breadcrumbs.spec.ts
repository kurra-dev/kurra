import { visualSuite } from "../support/visual";

visualSuite("breadcrumbs");

import { expect, test, type Page } from "@playwright/test";

import { openState } from "../support/visual";

// The stage is the `vp` container; its content box is the stage width minus 32.
const vpWidth = (vp: number) => vp + 32;
const nav = 'nav[data-slot="breadcrumbs"]';

async function open(
  page: Page,
  stateId: string,
  vp = 808,
  theme: "light" | "dark" = "light",
) {
  await openState(page, {
    slug: "breadcrumbs",
    stateId,
    width: vpWidth(vp),
    theme,
  });
  // The trail sits in a full-width header: give the cell the container width instead of shrink-to-fit.
  await page.evaluate((px) => {
    const cell = document.querySelector<HTMLElement>(".state");
    if (cell) cell.style.width = `${px}px`;
  }, vp);
}

test.describe("breadcrumbs browser behavior", () => {
  test("P1 BRC-07 [viewport]: 480 shows the full trail, 479 only the parent link, 359 caps it at 20ch; one line, no overflow", async ({
    page,
  }) => {
    for (const vp of [480, 479, 360, 359]) {
      await open(page, "responsive", vp);
      const list = page.locator("[data-slot=breadcrumbs-list]");
      const parent = page.locator('[data-slot="breadcrumbs-parent"]');
      const listBox = (await list.boundingBox())!;
      if (vp >= 480) {
        await expect(parent).toBeHidden();
        expect(listBox.height).toBeGreaterThanOrEqual(24);
        expect(listBox.width).toBeGreaterThan(50);
      } else {
        await expect(parent).toBeVisible();
        await expect(parent).toHaveText("Upstreams");
        expect(listBox.width).toBeLessThanOrEqual(1);
        expect(listBox.height).toBeLessThanOrEqual(1);
        expect(
          await page.locator("[data-slot=breadcrumbs-list] a").count(),
        ).toBe(2);
      }
      const fits = await page
        .locator(nav)
        .evaluate((el) => el.scrollWidth <= el.clientWidth);
      expect(fits).toBe(true);
      const h = (await page.locator(nav).boundingBox())!.height;
      expect(h).toBeLessThan(30);
    }
    await open(page, "long-parent", 359);
    const parent = page.locator('[data-slot="breadcrumbs-parent"]');
    const ch = await parent.evaluate((el) => {
      const probe = document.createElement("span");
      probe.style.cssText = "position:absolute;visibility:hidden;font:inherit";
      probe.textContent = "0";
      el.appendChild(probe);
      const w = probe.getBoundingClientRect().width;
      probe.remove();
      return w;
    });
    const box = (await parent.boundingBox())!;
    expect(box.width).toBeLessThanOrEqual(20 * ch + 1 + 16 + 4);
    expect(box.height).toBeLessThan(30);
    await open(page, "long-parent", 400);
    const wide = (await parent.boundingBox())!;
    expect(wide.width).toBeLessThanOrEqual(24 * ch + 1 + 16 + 4);
    expect(wide.width).toBeGreaterThan(box.width);
  });

  test("P2 BRC-05 [viewport]: a five-level trail at 480 and 720 collapses the middle before any name truncates", async ({
    page,
  }) => {
    for (const vp of [480, 720]) {
      await open(page, "deep-trail-collapsed", vp);
      const text = await page
        .locator("[data-slot=breadcrumbs-list]")
        .innerText();
      expect(text.replace(/\s+/g, " ")).toBe("Registry … npmjs Credentials");
      // Separators are generated content: three between four slots, none in the text.
      const seps = await page
        .locator("[data-slot=breadcrumbs-list] > li")
        .evaluateAll((els) =>
          els.map((el) => getComputedStyle(el, "::before").content),
        );
      expect(seps[0]).toBe("none");
      seps.slice(1).forEach((c) => expect(c.startsWith('"/"')).toBe(true));
      const cut = await page
        .locator(
          "[data-slot=breadcrumbs-list] a, [data-slot=breadcrumbs-list] [aria-current]",
        )
        .evaluateAll((els) =>
          els.some((el) => el.scrollWidth > el.clientWidth),
        );
      expect(cut).toBe(false);
    }
  });

  test("P3 BRC-06: a digest current item middle-truncates in a narrow trail and stays on one line", async ({
    page,
  }) => {
    await open(page, "long-current", 520);
    const cur = page.locator('[data-slot="breadcrumbs-middle"]');
    const head = cur.locator("> span").first();
    expect(await head.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(
      true,
    );
    expect(await head.evaluate((el) => getComputedStyle(el).textOverflow)).toBe(
      "ellipsis",
    );
    expect(
      (await page.locator("[data-slot=breadcrumbs-list]").boundingBox())!
        .height,
    ).toBeLessThan(30);
    await head.hover();
    await expect(page.getByRole("tooltip")).toContainText("sha256:9f2c41d0");
  });

  test("P4 BRC-08 [viewport]: links are at least 24px tall and 8px from the next; a coarse parent link is 44px", async ({
    page,
    browser,
  }) => {
    await open(page, "default");
    const boxes = await page
      .locator("[data-slot=breadcrumbs-list] a")
      .evaluateAll((els) =>
        els.map((el) => {
          const r = el.getBoundingClientRect();
          return { left: r.left, right: r.right, height: r.height };
        }),
      );
    boxes.forEach((b) => expect(b.height).toBeGreaterThanOrEqual(24));
    expect(boxes[1]!.left - boxes[0]!.right).toBeGreaterThanOrEqual(8);
    const cur = (await page.locator("[aria-current]").boundingBox())!;
    expect(cur.x - boxes[1]!.right).toBeGreaterThanOrEqual(8);

    const touch = await browser.newContext({ hasTouch: true });
    const tp = await touch.newPage();
    await open(tp, "responsive", 400);
    const parent = (await tp
      .locator('[data-slot="breadcrumbs-parent"]')
      .boundingBox())!;
    expect(parent.height).toBeGreaterThanOrEqual(44);
    await touch.close();
  });

  test("CLS G-83: the loading current item and the ready one have the same trail height and the ancestors do not move", async ({
    page,
  }) => {
    await open(page, "loading-current-item");
    const loading = (await page.locator(nav).boundingBox())!;
    const link = (await page
      .locator("[data-slot=breadcrumbs-list] a")
      .first()
      .boundingBox())!;
    await open(page, "default");
    const ready = (await page.locator(nav).boundingBox())!;
    const link2 = (await page
      .locator("[data-slot=breadcrumbs-list] a")
      .first()
      .boundingBox())!;
    expect(loading.height).toBe(ready.height);
    expect(link.y).toBe(link2.y);
    await open(page, "loading-current-item");
    const skel = (await page.locator('[data-slot="skeleton"]').boundingBox())!;
    expect(skel.width).toBe(80);
    expect(skel.height).toBeLessThanOrEqual(20);
    await expect(page.locator(nav)).toHaveAttribute("aria-busy", "true");
  });

  test("P5 G-07 G-08 [visual]: prefers-contrast more underlines every link; forced-colors keeps the current weight and a focus outline", async ({
    page,
  }) => {
    await open(page, "default");
    const link = page.locator("[data-slot=breadcrumbs-list] a").first();
    expect(
      await link.evaluate((el) => getComputedStyle(el).textDecorationLine),
    ).toBe("none");
    await page.emulateMedia({ contrast: "more" });
    expect(
      await link.evaluate((el) => getComputedStyle(el).textDecorationLine),
    ).toContain("underline");
    await page.emulateMedia({
      contrast: "no-preference",
      forcedColors: "active",
    });
    expect(
      await page
        .locator("[aria-current]")
        .evaluate((el) => getComputedStyle(el).fontWeight),
    ).toBe("600");
    await page.keyboard.press("Tab");
    const outline = await link.evaluate((el) => {
      const c = getComputedStyle(el);
      return [c.outlineStyle, parseFloat(c.outlineWidth)] as const;
    });
    expect(outline[0]).toBe("solid");
    expect(outline[1]).toBeGreaterThanOrEqual(2);
  });

  test("P6 G-27 [keyboard]: a real Tab shows the 2px brand ring on the link and on the collapse button", async ({
    page,
  }) => {
    await open(page, "deep-trail-collapsed");
    const brand = await page.evaluate(() => {
      const probe = document.createElement("i");
      probe.style.color = "var(--brand)";
      document.body.appendChild(probe);
      const c = getComputedStyle(probe).color;
      probe.remove();
      return c;
    });
    for (const selector of [
      "[data-slot=breadcrumbs-list] a",
      '[data-slot="breadcrumbs-collapse"]',
    ]) {
      await page.locator("body").click({ position: { x: 1, y: 1 } });
      const target = page.locator(selector).first();
      for (let i = 0; i < 6; i++) {
        await page.keyboard.press("Tab");
        if (await target.evaluate((el) => el === document.activeElement)) break;
      }
      await expect(target).toBeFocused();
      const ring = await target.evaluate((el) => {
        const c = getComputedStyle(el);
        return {
          style: c.outlineStyle,
          width: c.outlineWidth,
          color: c.outlineColor,
        };
      });
      expect(ring).toEqual({ style: "solid", width: "2px", color: brand });
    }
  });

  test("P7 G-32 [visual]: reduced motion leaves no transition on links", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await open(page, "default");
    const durations = await page
      .locator("[data-slot=breadcrumbs-list] a")
      .evaluateAll((els) =>
        els.map((el) => getComputedStyle(el).transitionDuration),
      );
    durations.forEach((d) =>
      expect(d.split(",").every((x) => x.trim() === "0s")).toBe(true),
    );
  });

  test("P8 BRC-01 [axe] and layering: the collapse menu opens above the page, in both themes, with hidden ancestors as links", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      await open(page, "deep-trail-collapsed", 808, theme);
      await page.locator('[data-slot="breadcrumbs-collapse"]').click();
      const menu = page.getByRole("menu");
      await expect(menu).toBeVisible();
      await expect(menu.getByRole("menuitem")).toHaveCount(2);
      const z = await menu.evaluate((el) => {
        const r = el.getBoundingClientRect();
        const top = document.elementFromPoint(r.left + 8, r.top + 8);
        return el.contains(top);
      });
      expect(z).toBe(true);
      await page.keyboard.press("Escape");
      await expect(menu).toBeHidden();
      await expect(
        page.locator('[data-slot="breadcrumbs-collapse"]'),
      ).toBeFocused();
    }
  });
});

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
    const c = (v ?? 0) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
};
const ratio = (a: number[], b: number[]) => {
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return (hi! + 0.05) / (lo! + 0.05);
};
const token = (page: Page, name: string) =>
  page.evaluate((t) => {
    const probe = document.createElement("i");
    probe.style.color = `var(${t})`;
    document.body.appendChild(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    return c;
  }, name);

test.describe("breadcrumbs contrast", () => {
  for (const theme of ["light", "dark"] as const) {
    test(`P9 BRC-02 [contrast]: the 5.3 pairs hold on surface and canvas (${theme})`, async ({
      page,
    }) => {
      await open(page, "default", 808, theme);
      const computed = async (sel: string, pseudo?: string) =>
        rgbOf(
          page,
          await page
            .locator(sel)
            .first()
            .evaluate(
              (el, ps) => getComputedStyle(el, ps ?? null).color,
              pseudo,
            ),
        );
      const surface = await rgbOf(page, await token(page, "--bg-surface"));
      const canvas = await rgbOf(page, await token(page, "--bg-canvas"));
      const light = theme === "light";
      const pairs: [string, number[], number, number][] = [
        [
          "ancestor link",
          await computed("[data-slot=breadcrumbs-list] a"),
          light ? 6.97 : 7.1,
          light ? 6.51 : 7.5,
        ],
        [
          "current item",
          await computed("[aria-current]"),
          light ? 17.92 : 15.17,
          light ? 16.71 : 16.03,
        ],
        [
          "separator",
          await computed(
            "[data-slot=breadcrumbs-list] > li:nth-child(2)",
            "::before",
          ),
          light ? 5.79 : 6.45,
          light ? 5.4 : 6.82,
        ],
      ];
      for (const [name, fg, onSurface, onCanvas] of pairs) {
        expect(
          ratio(fg, surface),
          `${name} on surface ${theme}`,
        ).toBeGreaterThanOrEqual(onSurface - 0.05);
        expect(
          ratio(fg, canvas),
          `${name} on canvas ${theme}`,
        ).toBeGreaterThanOrEqual(onCanvas - 0.05);
        expect(ratio(fg, canvas)).toBeGreaterThanOrEqual(4.5);
      }
    });
  }
});
