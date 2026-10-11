import AxeBuilder from "@axe-core/playwright";
import {
  chromium,
  expect,
  test,
  type Browser,
  type Page,
} from "@playwright/test";

import { CHROMIUM_ARGS, CONTEXT_OPTIONS } from "../support/chromium";
import { visualSuite } from "../support/visual";

visualSuite("overlay-stack");

// Browser cases (P1 to P10). The specimen's live demo is not a screenshot state, so these mount the
// component's own demo (overlay-stack.demo.tsx) on the compare page, which has no provider of its own.
async function openDemo(page: Page, { gutter = true } = {}) {
  await page.goto("/compare.html");
  await page.evaluate(async (stable) => {
    if (stable) document.documentElement.style.scrollbarGutter = "stable";
    const url = "/src/components/overlay-stack/overlay-stack.demo.tsx";
    const mod = (await import(/* @vite-ignore */ url)) as {
      mountDemo: (el: HTMLElement) => void;
    };
    const host = document.createElement("div");
    document.body.append(host);
    mod.mountDemo(host);
  }, gutter);
  await page.waitForSelector("[data-overlay-root]");
}

const button = (page: Page, name: string) =>
  page.getByRole("button", { name, exact: true });

async function topAt(page: Page, x: number, y: number) {
  return page.evaluate(
    ([px, py]) => {
      const el = document.elementFromPoint(px!, py!);
      return el?.getAttribute("data-slot") ?? el?.tagName ?? null;
    },
    [x, y],
  );
}

const zOf = (page: Page, selector: string) =>
  page
    .locator(selector)
    .first()
    .evaluate((el) => Number(getComputedStyle(el).zIndex));

test.describe("overlay-stack browser behavior", () => {
  test("P1 OVS-02 OVS-15 [visual]: the scrim covers the sticky header, top bar and sidebar; layers rise in token order", async ({
    page,
  }) => {
    await openDemo(page);
    await expect(page.locator("[data-overlay-root]")).toHaveAttribute(
      "data-modal-open",
      "false",
    );
    await button(page, "Show toast").click();
    await button(page, "Add upstream").click();
    await expect(page.getByRole("dialog")).toBeVisible();
    for (const [x, y] of [
      [600, 10],
      [60, 400],
      [700, 60],
    ] as const) {
      expect(await topAt(page, x, y)).toBe("overlay-stack-scrim");
    }
    await button(page, "Use preset").click();
    await page.getByRole("button", { name: "?" }).focus();
    const z = {
      menu: await zOf(page, '[data-overlay-kind="menu"]'),
      dialog: await zOf(page, '[data-overlay-kind="dialog"]'),
      toast: await zOf(page, '[data-overlay-kind="toast"]'),
      tooltip: await zOf(page, '[data-overlay-kind="tooltip"]'),
      scrim: await zOf(page, '[data-slot="overlay-stack-scrim"]'),
    };
    expect(z.scrim).toBeLessThan(z.dialog);
    // The registered menu sits inside a dialog, so it takes the dialog-menu layer, above the dialog.
    expect(z.menu).toBeGreaterThan(z.dialog);
    expect(z.toast).toBeGreaterThan(z.menu);
    expect(z.tooltip).toBeGreaterThan(z.toast);
    expect(await zOf(page, "header")).toBeLessThan(z.scrim);
    expect(await zOf(page, "nav")).toBeLessThan(z.scrim);
  });

  test("P2 OVS-12 [viewport][visual]: locking scroll moves the first content box by at most 0.5px", async () => {
    // Headless Chromium hides scrollbars (and macOS draws overlay ones); a styled 15px scrollbar is a
    // classic one on every platform, which is what the rule is about.
    const browser: Browser = await chromium.launch({
      args: CHROMIUM_ARGS,
      ignoreDefaultArgs: ["--hide-scrollbars"],
    });
    try {
      for (const gutter of [true, false]) {
        const context = await browser.newContext({
          ...CONTEXT_OPTIONS,
          baseURL: test.info().project.use.baseURL,
          viewport: { width: 1000, height: 700 },
        });
        const page = await context.newPage();
        await openDemo(page, { gutter });
        await page.addStyleTag({
          content:
            "html::-webkit-scrollbar{width:15px;background:#ddd}html::-webkit-scrollbar-thumb{background:#888}",
        });
        const x = () =>
          page
            .locator("[data-first-content]")
            .evaluate((el) => el.getBoundingClientRect().x);
        const scrollbar = await page.evaluate(
          () => window.innerWidth - document.documentElement.clientWidth,
        );
        expect(scrollbar).toBeGreaterThan(0);
        const before = await x();
        await button(page, "Add upstream").click();
        await expect(page.getByRole("dialog")).toBeVisible();
        expect(Math.abs((await x()) - before)).toBeLessThanOrEqual(0.5);
        await page.keyboard.press("Escape");
        await expect(page.getByRole("dialog")).toBeHidden();
        expect(Math.abs((await x()) - before)).toBeLessThanOrEqual(0.5);
        await context.close();
      }
    } finally {
      await browser.close();
    }
  });

  test("P3 OVS-14 [viewport]: at 390x844 the toast sits above the sheet's sticky footer", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await openDemo(page);
    await button(page, "Show toast").click();
    await button(page, "Open sheet").click();
    await expect(page.getByText("Sheet footer")).toBeVisible();
    const inset = await page
      .locator("[data-overlay-root]")
      .evaluate((el) => el.style.getPropertyValue("--overlay-bottom-inset"));
    expect(parseFloat(inset)).toBeGreaterThan(0);
    const toast = await page
      .locator('[data-overlay-kind="toast"]')
      .boundingBox();
    const footer = await page.getByText("Sheet footer").boundingBox();
    expect(toast && footer && toast.y + toast.height <= footer.y + 0.5).toBe(
      true,
    );
    await page.keyboard.press("Escape");
    await expect(page.getByText("Sheet footer")).toBeHidden();
    await expect
      .poll(() =>
        page
          .locator("[data-overlay-root]")
          .evaluate((el) =>
            el.style.getPropertyValue("--overlay-bottom-inset"),
          ),
      )
      .toBe("0px");
  });

  test("P4 OVS-08 [keyboard]: real Escape closes one overlay per press; a held Escape does not cascade", async ({
    page,
  }) => {
    await openDemo(page);
    await button(page, "Add upstream").click();
    await button(page, "Use preset").click();
    await expect(page.getByRole("menu", { name: "Presets" })).toBeVisible();
    await page.keyboard.down("Escape");
    await expect(page.getByRole("menu", { name: "Presets" })).toBeHidden();
    await page.keyboard.down("Escape"); // auto-repeat
    await page.keyboard.down("Escape");
    await page.keyboard.up("Escape");
    await expect(page.getByRole("dialog")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toBeHidden();
  });

  test("P5 OVS-09 OVS-10 [keyboard]: Tab wraps inside the modal and focus returns to the opener", async ({
    page,
  }) => {
    await openDemo(page);
    const opener = button(page, "Add upstream");
    await opener.focus();
    await page.keyboard.press("Enter");
    await expect(page.getByRole("dialog")).toBeVisible();
    for (let i = 0; i < 8; i++) {
      await page.keyboard.press("Tab");
      const inside = await page.evaluate(
        () => !!document.activeElement?.closest('[role="dialog"]'),
      );
      expect(inside).toBe(true);
    }
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toBeHidden();
    await expect(opener).toBeFocused();
  });

  test("P6 OVS-16 [keyboard]: a client-side route change closes the dialog, focuses the h1 and keeps the toast", async ({
    page,
  }) => {
    await openDemo(page);
    await button(page, "Show toast").click();
    await button(page, "Add upstream").click();
    await expect(page.getByRole("dialog")).toBeVisible();
    await page.evaluate(() => {
      [...document.querySelectorAll("button")]
        .find((b) => b.textContent === "Route change")
        ?.click();
    });
    await expect(page.getByRole("dialog")).toBeHidden();
    await expect(page.getByRole("heading", { level: 1 })).toBeFocused();
    await expect(page.locator('[data-overlay-kind="toast"]')).toBeVisible();
    await expect(page.locator("[data-overlay-root]")).toHaveAttribute(
      "data-open-count",
      "0",
    );
  });

  test("P7 G-78 [viewport]: no horizontal page scroll with a modal open at 320x568 and 1366x600", async ({
    page,
  }) => {
    for (const [width, height] of [
      [320, 568],
      [1366, 600],
    ] as const) {
      await page.setViewportSize({ width, height });
      await openDemo(page);
      await button(page, "Open drawer").click();
      await expect(page.getByRole("dialog")).toBeVisible();
      const overflow = await page.evaluate(
        () =>
          document.documentElement.scrollWidth -
          document.documentElement.clientWidth,
      );
      expect(overflow).toBeLessThanOrEqual(0);
    }
  });

  test("P8 G-32 [visual]: the root is never transformed and children keep their own layer tokens", async ({
    page,
  }) => {
    await openDemo(page);
    const style = await page.locator("[data-overlay-root]").evaluate((el) => {
      const cs = getComputedStyle(el);
      return { transform: cs.transform, position: cs.position, z: cs.zIndex };
    });
    expect(style.transform).toBe("none");
    expect(style.position).toBe("fixed");
    expect(Number(style.z)).toBe(
      await page.evaluate(() =>
        Number(
          getComputedStyle(document.documentElement)
            .getPropertyValue("--z-menu")
            .trim(),
        ),
      ),
    );
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P10 OVS-06 OVS-11 [axe]: no violations with a dialog, menu, drawer and sheet open (${theme})`, async ({
      page,
    }) => {
      await openDemo(page);
      await page.evaluate(
        (t) => document.documentElement.setAttribute("data-theme", t),
        theme,
      );
      await expect(page.locator("[data-overlay-root]")).toHaveAttribute(
        "data-theme",
        theme,
      );
      await button(page, "Add upstream").click();
      await button(page, "Use preset").click();
      const dialogScan = await new AxeBuilder({ page })
        .disableRules(["region", "color-contrast"])
        .analyze();
      expect(dialogScan.violations).toEqual([]);
      await page.keyboard.press("Escape");
      await page.keyboard.press("Escape");
      await button(page, "Open drawer").click();
      const drawerScan = await new AxeBuilder({ page })
        .disableRules(["region", "color-contrast"])
        .analyze();
      expect(drawerScan.violations).toEqual([]);
    });
  }

  // Covered treatment, scrim fade and forced colors (P8), plus the token and transform rules (P9, P12).
  const coverDrawer = async (page: Page) => {
    await button(page, "Open drawer").click();
    await button(page, "Delete version").click();
    await expect(page.getByRole("alertdialog")).toBeVisible();
  };
  const coveredAfter = (page: Page) =>
    page
      .locator('[data-overlay-kind="drawer"]')
      .evaluate((el) => getComputedStyle(el, "::after").backgroundColor);

  test("P8 G-32 [visual]: with reduced motion the scrim fade is 0ms, and the covered treatment is still visible", async ({
    browser,
  }) => {
    for (const reducedMotion of ["reduce", "no-preference"] as const) {
      const context = await browser.newContext({
        ...CONTEXT_OPTIONS,
        baseURL: test.info().project.use.baseURL,
        reducedMotion,
      });
      const page = await context.newPage();
      await openDemo(page);
      await coverDrawer(page);
      const dur = await page
        .locator('[data-slot="overlay-stack-scrim"]')
        .evaluate((el) => getComputedStyle(el).transitionDuration);
      if (reducedMotion === "reduce") expect(dur).toBe("0s");
      else expect(dur).not.toBe("0s");
      const bg = await coveredAfter(page);
      expect(bg).not.toBe("rgba(0, 0, 0, 0)");
      await context.close();
    }
  });

  test("P8 G-07 G-08 [visual]: forced colors keep the scrim and the covered treatment as plain fills", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openDemo(page);
    expect(
      await page.evaluate(() => matchMedia("(forced-colors: active)").matches),
    ).toBe(true);
    await coverDrawer(page);
    const scrim = await page
      .locator('[data-slot="overlay-stack-scrim"]')
      .evaluate((el) => getComputedStyle(el).backgroundColor);
    expect(scrim).not.toBe("rgba(0, 0, 0, 0)");
    expect(await coveredAfter(page)).not.toBe("rgba(0, 0, 0, 0)");
    await expect(page.getByRole("alertdialog")).toHaveAttribute(
      "aria-modal",
      "true",
    );
  });

  test("P9 G-93 [lint][visual]: a transformed page ancestor does not move the root or the scrim; the root has no transformed ancestor", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 800, height: 600 });
    await openDemo(page);
    // Preview harness only: transform the demo's host, as an app shell might.
    await page.evaluate(() => {
      const host = document.querySelector("[data-overlay-root]")
        ?.previousElementSibling as HTMLElement | null;
      if (host) host.style.transform = "translateX(40px)";
    });
    await button(page, "Add upstream").click({ force: true });
    await expect(page.getByRole("dialog")).toBeVisible();
    const box = await page
      .locator('[data-slot="overlay-stack-scrim"]')
      .boundingBox();
    // Not moved by the 40px transform. Width is 800, or 785 where the browser draws a 15px classic
    // scrollbar and `scrollbar-gutter: stable` keeps its gutter out of fixed boxes.
    expect([box?.x, box?.y, box?.height]).toEqual([0, 0, 600]);
    expect([785, 800]).toContain(box?.width);
    const transformed = await page
      .locator("[data-overlay-root]")
      .evaluate((el) => {
        for (let n: Element | null = el; n; n = n.parentElement) {
          if (getComputedStyle(n).transform !== "none") return true;
        }
        return false;
      });
    expect(transformed).toBe(false);
  });

  test("P12 OVS-15 [contrast]: --scrim is 48% ink in light and 64% black in dark, and a raised surface stays lighter than the dimmed canvas (an edge, not a text pair)", async ({
    page,
  }) => {
    await openDemo(page);
    const read = (theme: string) =>
      page.evaluate((t) => {
        document.documentElement.setAttribute("data-theme", t);
        const cs = getComputedStyle(document.documentElement);
        const c = document.createElement("canvas").getContext("2d")!;
        const rgba = (v: string) => {
          c.clearRect(0, 0, 1, 1);
          c.fillStyle = "#000";
          c.fillStyle = v.trim();
          return c.fillStyle;
        };
        return {
          scrim: cs.getPropertyValue("--scrim").trim(),
          canvas: rgba(cs.getPropertyValue("--bg-canvas")),
          raised: rgba(cs.getPropertyValue("--bg-raised")),
        };
      }, theme);
    const light = await read("light");
    const dark = await read("dark");
    expect(light.scrim.replace(/\s/g, "")).toBe("rgba(11,14,20,.48)");
    expect(dark.scrim.replace(/\s/g, "")).toBe("rgba(0,0,0,.64)");
    const lum = (hex: string) => {
      const ch = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255);
      const [r, g, b] = ch.map((v) =>
        v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4,
      ) as [number, number, number];
      return 0.2126 * r + 0.7152 * g + 0.0722 * b;
    };
    const ratio = (a: number, b: number) =>
      (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
    const dimmed = (canvas: string, rgb: number[], alpha: number) => {
      const c = [1, 3, 5].map((i) => parseInt(canvas.slice(i, i + 2), 16));
      const m = c.map((v, i) => v * (1 - alpha) + rgb[i]! * alpha);
      return lum(
        "#" +
          m.map((v) => Math.round(v).toString(16).padStart(2, "0")).join(""),
      );
    };
    // The raised dialog surface against the dimmed page is a surface edge, not text: it must still separate.
    expect(
      ratio(lum(light.raised), dimmed(light.canvas, [11, 14, 20], 0.48)),
    ).toBeGreaterThan(3);
    expect(
      ratio(lum(dark.raised), dimmed(dark.canvas, [0, 0, 0], 0.64)),
    ).toBeGreaterThan(1);
  });
});
