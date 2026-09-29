import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("toast");

type Theme = "light" | "dark";
const item = '[data-slot="toast-item"]';
const regionSel = '[data-slot="toast-region"]';

async function live(
  page: Page,
  {
    w = 1280,
    h = 800,
    theme = "light",
  }: { w?: number; h?: number; theme?: Theme } = {},
) {
  await page.setViewportSize({ width: w, height: h });
  await openState(page, { slug: "toast", stateId: "live", theme, width: 840 });
  await page.waitForFunction(() => window.__toast !== undefined);
}

type Api = "success" | "info" | "error" | "undo" | "long";
async function show(page: Page, ...kinds: Api[]) {
  for (const kind of kinds) {
    await page.evaluate((k) => {
      const t = window.__toast!;
      if (k === "success") t.success("Approved lodash-es 4.17.22");
      if (k === "info") t.info("Copied token prefix kt_3f9a");
      if (k === "error") t.error("Could not refresh the Activity feed.");
      if (k === "undo") {
        t.success("Blocked event-stream 3.3.6", {
          action: { label: "Undo", onSelect: () => undefined },
        });
      }
      if (k === "long") {
        t.success(
          "Approved 12 versions of lodash-es across the npm and PyPI upstreams",
        );
      }
    }, kind);
  }
  await expect(page.locator(item)).toHaveCount(Math.min(kinds.length, 3));
}

const rect = (page: Page, sel: string, nth = 0) =>
  page
    .locator(sel)
    .nth(nth)
    .evaluate((el) => {
      const r = el.getBoundingClientRect();
      return {
        left: r.left,
        top: r.top,
        right: r.right,
        bottom: r.bottom,
        width: r.width,
        height: r.height,
      };
    });

const lum = `
  const lum = (rgb) => {
    const m = rgb.match(/[\\d.]+/g).map(Number);
    const [r, g, b] = m.slice(0, 3).map((v) => {
      const s = v / 255;
      return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  };
  const ratio = (a, b) => {
    const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
    return (x + 0.05) / (y + 0.05);
  };`;

test.describe("toast layout", () => {
  test("P1 TST-05 [viewport]: desktop is bottom-left, 16px from the edges, 360 wide", async ({
    page,
  }) => {
    await live(page);
    await show(page, "success", "undo");
    const list = await rect(page, regionSel);
    expect(list.left).toBe(16);
    expect(list.bottom).toBe(800 - 16);
    expect(list.width).toBe(360);
    const first = await rect(page, item, 0);
    const second = await rect(page, item, 1);
    expect(first.width).toBe(360);
    expect(second.top - first.bottom).toBe(8);
    expect(second.top).toBeGreaterThan(first.top);
  });

  test("P1 TST-05 [viewport]: at 479 the toast is full width minus 32 above the safe area and the bottom inset; at 480 it is 360 wide", async ({
    page,
  }) => {
    await live(page, { w: 479, h: 800 });
    await page.evaluate(() =>
      document.documentElement.style.setProperty("--safe-b", "34px"),
    );
    await show(page, "success");
    const narrow = await rect(page, regionSel);
    expect(narrow.width).toBe(479 - 32);
    expect(narrow.left).toBe(16);
    expect(narrow.bottom).toBe(800 - 16 - 34);
    await page.getByRole("button", { name: "Toggle sheet footer" }).click();
    await expect
      .poll(async () => (await rect(page, regionSel)).bottom)
      .toBe(800 - 16 - 34 - 64);

    await live(page, { w: 480, h: 800 });
    await show(page, "success");
    const wide = await rect(page, regionSel);
    expect(wide.width).toBe(360);
    expect(wide.bottom).toBe(800 - 16);
  });

  test("P12 TST-05 [viewport]: 320x568 is full width, 390x844 sits above a bottom sheet footer, 844x390 shows one toast", async ({
    page,
  }) => {
    await live(page, { w: 320, h: 568 });
    await show(page, "success");
    expect((await rect(page, regionSel)).width).toBe(288);

    await live(page, { w: 390, h: 844 });
    await page.getByRole("button", { name: "Toggle sheet footer" }).click();
    await show(page, "success", "info");
    const footer = await page
      .getByText("Sheet footer", { exact: true })
      .evaluate((el) => el.getBoundingClientRect().top);
    const last = await rect(page, item, 1);
    expect(last.bottom).toBeLessThanOrEqual(footer - 16);

    await live(page, { w: 844, h: 390 });
    await page.evaluate(() => {
      for (const n of [1, 2, 3]) window.__toast!.success(`Toast ${n}`);
    });
    await expect(page.locator(item)).toHaveCount(1);
    expect(
      await page.evaluate(() => window.__toastStore!.getSnapshot().queuedCount),
    ).toBe(2);
  });

  test("P3 TST-09 [visual]: two lines are not truncated and names are mono", async ({
    page,
  }) => {
    await live(page);
    await show(page, "long");
    const m = page.locator('[data-slot="toast-message"]').first();
    const box = await m.evaluate((el) => {
      const cs = getComputedStyle(el);
      return {
        h: el.getBoundingClientRect().height,
        overflow: cs.overflow,
        textOverflow: cs.textOverflow,
        clipped:
          el.scrollHeight > el.clientHeight || el.scrollWidth > el.clientWidth,
      };
    });
    expect(box.h).toBeGreaterThanOrEqual(40);
    expect(box.overflow).toBe("visible");
    expect(box.textOverflow).toBe("clip");
    expect(box.clipped).toBe(false);
    await page.getByRole("button", { name: "Show success" }).click();
    const family = await page
      .locator('[data-slot="toast-name"]')
      .first()
      .evaluate((el) => getComputedStyle(el).fontFamily);
    expect(family.toLowerCase()).toContain("mono");
  });

  test("P3 G-83 [visual]: height varies with wrap only, identical across tones", async ({
    page,
  }) => {
    await live(page);
    await show(page, "success", "info", "error");
    const heights = await page
      .locator(item)
      .evaluateAll((els) => els.map((e) => e.getBoundingClientRect().height));
    expect(new Set(heights).size).toBe(1);
  });

  test("CLS [viewport]: a toast appearing shifts nothing on the page (the stack itself grows upward)", async ({
    page,
  }) => {
    await live(page);
    await page.evaluate(() => {
      (window as unknown as { __cls: number }).__cls = 0;
      new PerformanceObserver((list) => {
        for (const e of list.getEntries()) {
          const s = e as PerformanceEntry & {
            value: number;
            hadRecentInput: boolean;
            sources: { node: Node | null }[];
          };
          const region = document.querySelector('[data-slot="toast-region"]');
          const own = s.sources.every(
            (src) => src.node && region?.contains(src.node),
          );
          if (!s.hadRecentInput && !own)
            (window as unknown as { __cls: number }).__cls += s.value;
        }
      }).observe({ type: "layout-shift", buffered: true });
    });
    await show(page, "success", "undo", "error");
    await page.waitForTimeout(400);
    expect(
      await page.evaluate(() => (window as unknown as { __cls: number }).__cls),
    ).toBe(0);
  });
});

test.describe("toast layering and keyboard", () => {
  test("P2 TST-06 [visual]: a toast above an open dialog scrim is on top, clickable and not dimmed", async ({
    page,
  }) => {
    await live(page);
    await page.getByRole("button", { name: "Open dialog" }).click();
    await expect(page.getByRole("dialog")).toBeVisible();
    await show(page, "undo");
    const li = page.locator(item).first();
    const box = await li.boundingBox();
    const hit = await page.evaluate(
      ({ x, y }) => {
        const el = document.elementFromPoint(x, y);
        return el?.closest('[data-slot="toast-item"]') !== null;
      },
      { x: box!.x + 20, y: box!.y + box!.height / 2 },
    );
    expect(hit).toBe(true);
    const layers = await page.evaluate(() => {
      const z = (el: Element | null) => Number(getComputedStyle(el!).zIndex);
      return {
        toast: z(document.querySelector('[data-slot="toast-region"]')),
        scrim: z(document.querySelector('[data-slot="overlay-stack-scrim"]')),
        dialog: z(document.querySelector('[data-slot="modal-layer-content"]')),
        opacity: getComputedStyle(
          document.querySelector('[data-slot="toast-item"]')!,
        ).opacity,
      };
    });
    expect(layers.toast).toBeGreaterThan(layers.dialog);
    expect(layers.toast).toBeGreaterThan(layers.scrim);
    expect(layers.opacity).toBe("1");
    // A press on a toast is not outside the dialog (OVS-13).
    await page.getByRole("button", { name: "Dismiss" }).click();
    await expect(page.locator(item)).toHaveCount(0);
    await expect(page.getByRole("dialog")).toBeVisible();
  });

  test("P11 OVS-08, OVS-13 [keyboard]: with a dialog open Escape closes the dialog and leaves the toast", async ({
    page,
  }) => {
    await live(page);
    await page.getByRole("button", { name: "Open dialog" }).click();
    await expect(page.getByRole("dialog")).toBeVisible();
    await show(page, "error");
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(page.locator(item)).toHaveCount(1);
  });

  test("P11 OVS-13 [keyboard]: the toast stays under a modal for assistive tech and is not inert", async ({
    page,
  }) => {
    await live(page);
    await page.getByRole("button", { name: "Open dialog" }).click();
    await expect(page.getByRole("dialog")).toBeVisible();
    await show(page, "undo");
    const state = await page.evaluate(() => {
      const li = document.querySelector('[data-slot="toast-item"]')!;
      return {
        hidden: li.closest('[aria-hidden="true"]') !== null,
        inert: li.closest("[inert]") !== null,
      };
    });
    expect(state).toEqual({ hidden: false, inert: false });
    await expect(
      page.getByRole("region", { name: "Notifications" }),
    ).toHaveCount(1);
  });

  test("P6 TST-06 [keyboard]: Tab reaches the action then Dismiss with a 2px brand ring, the region is the last tab stop, F8 focuses it and F6 does not", async ({
    page,
  }) => {
    await live(page);
    await show(page, "undo");
    await page.getByRole("button", { name: "Show long message" }).focus();
    const seen: string[] = [];
    for (let i = 0; i < 6; i += 1) {
      await page.keyboard.press("Tab");
      const name = await page.evaluate(() => {
        const el = document.activeElement as HTMLElement;
        return (
          el?.getAttribute("aria-label") ??
          el?.textContent?.trim() ??
          el?.tagName
        );
      });
      seen.push(name ?? "");
      if (name === "Undo") break;
    }
    expect(seen.at(-1)).toBe("Undo");
    const ring = await page.evaluate(() => {
      const cs = getComputedStyle(document.activeElement!);
      const brand = getComputedStyle(document.documentElement)
        .getPropertyValue("--brand")
        .trim();
      const probe = document.createElement("i");
      probe.style.color = brand;
      document.body.append(probe);
      const brandRgb = getComputedStyle(probe).color;
      probe.remove();
      return {
        width: cs.outlineWidth,
        style: cs.outlineStyle,
        color: cs.outlineColor,
        brandRgb,
      };
    });
    expect(ring.width).toBe("2px");
    expect(ring.style).toBe("solid");
    expect(ring.color).toBe(ring.brandRgb);
    await page.keyboard.press("Tab");
    expect(
      await page.evaluate(() =>
        document.activeElement?.getAttribute("aria-label"),
      ),
    ).toBe("Dismiss");
    const lastStop = await page.evaluate(() => {
      const stops = Array.from(
        document.querySelectorAll<HTMLElement>(
          'a[href],button:not([disabled]),input,select,textarea,[tabindex]:not([tabindex="-1"])',
        ),
      ).filter((el) => !el.closest("[inert]"));
      const region = document.querySelector(
        '[data-slot="toast-region"]',
      )!.parentElement!;
      return region.contains(stops.at(-1)!);
    });
    expect(lastStop).toBe(true);

    await page.getByRole("button", { name: "Show success" }).focus();
    await page.keyboard.press("F6");
    expect(
      await page.evaluate(() =>
        document.activeElement?.matches('[data-slot="toast-region"]'),
      ),
    ).toBe(false);
    await page.keyboard.press("F8");
    expect(
      await page.evaluate(() =>
        document.activeElement?.matches('[data-slot="toast-region"]'),
      ),
    ).toBe(true);
  });

  test("P6 TST-06 [keyboard]: a toast appearing never takes focus", async ({
    page,
  }) => {
    await live(page);
    await page.getByRole("button", { name: "Show success" }).focus();
    await show(page, "undo");
    await expect(
      page.getByRole("button", { name: "Show success" }),
    ).toBeFocused();
  });

  test("V8 TST-06 [keyboard]: Escape on a focused toast dismisses it and returns focus to the page control", async ({
    page,
  }) => {
    await live(page);
    const trigger = page.getByRole("button", { name: "Show long message" });
    await trigger.focus();
    await show(page, "undo");
    await page.keyboard.press("Tab");
    await page.keyboard.press("Escape");
    await expect(page.locator(item)).toHaveCount(0);
    await expect(trigger).toBeFocused();
  });

  test("TST-02 [unit]: hovering the region keeps a 5 s toast, leaving lets it go", async ({
    page,
  }) => {
    test.setTimeout(30_000);
    await live(page);
    await show(page, "success");
    const box = (await page.locator(item).first().boundingBox())!;
    await page.mouse.move(box.x + 40, box.y + box.height / 2);
    await page.waitForTimeout(6000);
    await expect(page.locator(item)).toHaveCount(1);
    await page.mouse.move(700, 100);
    await expect(page.locator(item)).toHaveCount(0, { timeout: 8000 });
  });

  test("TST-07 [visual]: swiping left dismisses a toast on desktop", async ({
    page,
  }) => {
    await live(page);
    await show(page, "success");
    const box = (await page.locator(item).first().boundingBox())!;
    const y = box.y + box.height / 2;
    await page.mouse.move(box.x + 200, y);
    await page.mouse.down();
    await page.mouse.move(box.x + 150, y, { steps: 4 });
    await page.mouse.move(box.x + 40, y, { steps: 8 });
    await page.mouse.up();
    await expect(page.locator(item)).toHaveCount(0, { timeout: 2000 });
  });
});

test.describe("toast appearance", () => {
  test("P4 G-07, G-08 [visual]: forced colors keep a 1px system border and an outline focus; contrast more resolves the border to border-strong", async ({
    page,
  }) => {
    await live(page);
    await show(page, "undo");
    const token = await page.evaluate(() => {
      const li = document.querySelector('[data-slot="toast-item"]')!;
      return getComputedStyle(li).borderTopColor;
    });
    await page.emulateMedia({ forcedColors: "active" });
    const forced = await page.evaluate(() => {
      const cs = getComputedStyle(
        document.querySelector('[data-slot="toast-item"]')!,
      );
      return {
        w: cs.borderTopWidth,
        s: cs.borderTopStyle,
        c: cs.borderTopColor,
      };
    });
    expect(forced.w).toBe("1px");
    expect(forced.s).toBe("solid");
    expect(forced.c).not.toBe(token);
    await page.getByRole("button", { name: "Undo", exact: true }).focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    const outline = await page.evaluate(() => {
      const cs = getComputedStyle(document.activeElement!);
      return { w: cs.outlineWidth, s: cs.outlineStyle };
    });
    expect(outline.s).toBe("solid");
    expect(parseFloat(outline.w)).toBeGreaterThanOrEqual(2);
    await page.emulateMedia({ forcedColors: "none" });
    await page.evaluate(() =>
      document.documentElement.setAttribute("data-contrast", "more"),
    );
    // The region follows its scope through a MutationObserver.
    await expect(page.locator(regionSel)).toHaveAttribute(
      "data-contrast",
      "more",
    );
    const more = await page.evaluate(() => {
      const cs = getComputedStyle(
        document.querySelector('[data-slot="toast-item"]')!,
      );
      const probe = document.createElement("i");
      probe.style.color = getComputedStyle(
        document.documentElement,
      ).getPropertyValue("--border-strong");
      document.body.append(probe);
      const strong = getComputedStyle(probe).color;
      probe.remove();
      return {
        border: cs.borderTopColor,
        strong,
        focusW: getComputedStyle(document.documentElement)
          .getPropertyValue("--focus-w")
          .trim(),
      };
    });
    expect(more.border).toBe(more.strong);
    expect(more.focusW).toBe("3px");
  });

  test("P5 G-32 [visual]: reduced motion has no rise, opacity only, and the exit is instant", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await live(page);
    await show(page, "error");
    const motion = await page.evaluate(() => {
      const cs = getComputedStyle(
        document.querySelector('[data-slot="toast-item"]')!,
      );
      return { duration: cs.transitionDuration, translate: cs.translate };
    });
    expect(motion.duration.split(",").every((d) => parseFloat(d) === 0)).toBe(
      true,
    );
    expect(["none", "0px", "0px 0px"]).toContain(motion.translate);
    await page.getByRole("button", { name: "Dismiss" }).click();
    await expect(page.locator(item)).toHaveCount(0, { timeout: 60 });
  });

  test("P5 G-32 [visual]: with motion the exit is a 100 ms fade before the item leaves", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await live(page);
    await show(page, "error");
    const duration = await page.evaluate(() => {
      const li = document.querySelector('[data-slot="toast-item"]')!;
      li.setAttribute("data-state", "closed");
      const d = getComputedStyle(li).transitionDuration;
      li.setAttribute("data-state", "open");
      return d;
    });
    expect(duration.split(",")[0]).toBe("0.1s");
    const entering = await page.evaluate(
      () =>
        getComputedStyle(document.querySelector('[data-slot="toast-item"]')!)
          .transitionDuration,
    );
    expect(entering.split(",")[0]).toBe("0.14s");
  });

  test("P7 G-21, G-85 [viewport]: with a touch pointer the action and Dismiss are 44px and apart", async ({
    browser,
  }) => {
    const context = await browser.newContext({
      hasTouch: true,
      viewport: { width: 390, height: 844 },
    });
    const page = await context.newPage();
    await live(page, { w: 390, h: 844 });
    await show(page, "undo");
    const action = await rect(page, `${item} button:not([aria-label])`);
    const dismiss = await rect(page, `${item} button[aria-label="Dismiss"]`);
    expect(action.height).toBeGreaterThanOrEqual(44);
    expect(dismiss.height).toBeGreaterThanOrEqual(44);
    expect(dismiss.width).toBeGreaterThanOrEqual(44);
    expect(dismiss.left - action.right).toBeGreaterThanOrEqual(8);
    await context.close();
  });

  test("P7 G-21 [viewport]: with a fine pointer the targets are 24px", async ({
    page,
  }) => {
    await live(page);
    await show(page, "undo");
    const action = await rect(page, `${item} button:not([aria-label])`);
    const dismiss = await rect(page, `${item} button[aria-label="Dismiss"]`);
    expect(action.height).toBeGreaterThanOrEqual(24);
    expect(dismiss.width).toBe(24);
    expect(dismiss.height).toBe(24);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P8 TST-08 [axe]: axe finds nothing with every tone in ${theme}`, async ({
      page,
    }) => {
      await live(page, { theme });
      await show(page, "success", "undo", "error");
      const result = await new AxeBuilder({ page })
        .include(regionSel)
        .analyze();
      expect(
        result.violations.map(
          (v) =>
            `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`,
        ),
      ).toEqual([]);
    });

    test(`P9 part 7 [contrast]: the error glyph, the action and the message pass in ${theme}`, async ({
      page,
    }) => {
      await live(page, { theme });
      await show(page, "undo", "error");
      const pairs = await page.evaluate(`(() => {
        ${lum}
        const bg = getComputedStyle(document.querySelector('[data-slot="toast-item"]')).backgroundColor;
        const color = (el) => getComputedStyle(el).color;
        const glyph = document.querySelector('[data-tone="error"] [data-slot="toast-glyph"]');
        const action = document.querySelector('[data-tone="success"] button:not([aria-label])');
        const message = document.querySelector('[data-slot="toast-message"]');
        return { error: ratio(color(glyph), bg), action: ratio(color(action), bg), message: ratio(color(message), bg) };
      })()`);
      const want =
        theme === "light"
          ? { error: 6.5, action: 5.8, message: 17.9 }
          : { error: 6.7, action: 8.2, message: 14.1 };
      const got = pairs as { error: number; action: number; message: number };
      expect(got.error).toBeGreaterThanOrEqual(want.error);
      expect(got.action).toBeGreaterThanOrEqual(want.action);
      expect(got.message).toBeGreaterThanOrEqual(want.message);
    });
  }
});
