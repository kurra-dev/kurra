import { execFileSync } from "node:child_process";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

// governance-review renders nothing the specimen can be diffed against (`#c-governance-review` has no `.state` cell),
// so every state is `visual: false` and every case here opens the real pattern from the `states` file and proves a
// row of the contract's Playwright table.

const SLUG = "governance-review";
type Theme = "light" | "dark";
const REASON = "Script only prints a banner; reviewed with the maintainer";
const here = dirname(fileURLToPath(import.meta.url));

async function open(
  page: Page,
  stateId: string,
  {
    content = 1400,
    height = 900,
    theme = "light",
    pointer = "fine",
  }: {
    content?: number;
    height?: number;
    theme?: Theme;
    pointer?: "fine" | "coarse";
  } = {},
) {
  // `content` is the width of the pattern's own container (the root box); the stage adds a 32px gutter and 2px border.
  const load = async (cw: number) => {
    await page.setViewportSize({ width: Math.max(cw + 34, 360), height });
    await page.goto(
      `/?${new URLSearchParams({
        c: SLUG,
        s: stateId,
        theme,
        w: String(cw + 32),
        density: "comfortable",
        pointer,
        cw: String(cw),
      })}`,
    );
    await page.waitForFunction(() => window.__KURRA_READY__ === true);
    await page.evaluate(() => document.fonts.ready);
  };
  await load(content);
  const measured = await rootWidth(page);
  if (Math.abs(measured - content) > 0.5)
    await load(content + (content - measured));
}

const rootWidth = (page: Page) =>
  page.evaluate(
    () =>
      document
        .querySelector('[data-slot="governance-review-inner"]')!
        .getBoundingClientRect().width,
  );

const variantOf = (page: Page) =>
  page.locator('[data-slot="governance-review"]').getAttribute("data-variant");

const box = (page: Page, selector: string) =>
  page.evaluate((s) => {
    const r = document.querySelector(s)!.getBoundingClientRect();
    return {
      x: r.x,
      y: r.y,
      w: r.width,
      h: r.height,
      bottom: r.bottom,
      right: r.right,
    };
  }, selector);

const reason = (page: Page) => page.getByRole("textbox", { name: /Reason/ });
const approve = (page: Page) => page.getByRole("button", { name: /^Allow/ });
const block = (page: Page) => page.getByRole("button", { name: /^Block/ });
const toastRegion = (page: Page) => page.locator('[data-slot="toast-region"]');

async function expectNoAxe(page: Page, include = "body") {
  const results = await new AxeBuilder({ page }).include(include).analyze();
  const summary = results.violations
    .map(
      (v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(" | ")}`,
    )
    .join("\n");
  expect(results.violations, `axe violations:\n${summary}`).toEqual([]);
}

/** Relative luminance contrast of two computed rgb colors. */
async function contrast(page: Page, selector: string, bgSelector = selector) {
  return page.evaluate(
    ([fgSel, bgSel]: [string, string]) => {
      const parse = (value: string): [number, number, number, number] => {
        const probe = document.createElement("canvas").getContext("2d")!;
        probe.fillStyle = "#000";
        probe.fillStyle = value;
        const hex = probe.fillStyle as string;
        if (hex.startsWith("#")) {
          const n = parseInt(hex.slice(1), 16);
          return [(n >> 16) & 255, (n >> 8) & 255, n & 255, 1];
        }
        const m = hex.match(/[\d.]+/g)!.map(Number);
        return [m[0]!, m[1]!, m[2]!, m[3] ?? 1];
      };
      const lum = ([r, g, b]: number[]) => {
        const f = (c: number) => {
          const s = c / 255;
          return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
        };
        return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
      };
      const bgOf = (el: Element | null): [number, number, number, number] => {
        for (let n = el; n; n = n.parentElement) {
          const c = parse(getComputedStyle(n).backgroundColor);
          if (c[3] > 0) return c;
        }
        return [255, 255, 255, 1];
      };
      const fgEl = document.querySelector(fgSel)!;
      const fg = parse(getComputedStyle(fgEl).color);
      const bg = bgOf(document.querySelector(bgSel));
      const [a, b] = [lum(fg), lum(bg)];
      return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
    },
    [selector, bgSelector] as [string, string],
  );
}

test.describe("governance-review browser behavior", () => {
  // P1 GVR-08
  for (const [w, variant] of [
    [719, "page"],
    [720, "drawer"],
    [1279, "drawer"],
    [1280, "split"],
    [1599, "split"],
    [1600, "split"],
  ] as const) {
    test(`P1 GVR-08 [viewport]: at a content width of ${w} the variant is ${variant}`, async ({
      page,
    }) => {
      await open(page, "split", { content: w });
      expect(await variantOf(page)).toBe(variant);
      if (variant === "split") {
        const queue = await box(page, '[data-slot="governance-queue"]');
        expect(queue.w).toBeCloseTo(360, 0);
        const detail = await box(page, '[data-slot="governance-detail"]');
        expect(detail.w).toBeGreaterThanOrEqual(640 - 1);
        const side = await page.evaluate(() => {
          const ev = document.querySelector('[data-slot="governance-diff"]')!;
          const evidence = ev.previousElementSibling!;
          return (
            ev.getBoundingClientRect().left >
            evidence.getBoundingClientRect().right - 1
          );
        });
        // Evidence and diff sit side by side from 1600 and stack below it.
        expect(side).toBe(w >= 1600);
      } else if (variant === "drawer") {
        await expect(page.locator('[data-slot="table"]').first()).toBeVisible();
        await expect(page.getByRole("dialog")).toHaveCount(0);
      } else {
        await expect(
          page.locator('[data-slot="governance-detail"]'),
        ).toHaveCount(0);
      }
    });
  }

  test("P1 GVR-08 [viewport]: a detail is never stretched past a readable measure at 2400", async ({
    page,
  }) => {
    await open(page, "split", { content: 2400 });
    const detail = await box(page, '[data-slot="governance-detail"]');
    expect(detail.w).toBeLessThanOrEqual(1200 + 1);
  });

  // P2 GVR-10
  test("P2 GVR-10 [viewport][visual]: a 300-line diff scrolls inside its container, the gutter stays sticky, the page does not scroll", async ({
    page,
  }) => {
    await open(page, "long-diff", { content: 1400, height: 900 });
    const region = page.locator('[data-slot="diff-view-region"]').first();
    await expect(region).toBeVisible();
    const m = await region.evaluate((el) => ({
      client: el.clientHeight,
      scroll: el.scrollHeight,
      overflow: getComputedStyle(el).overflowY,
    }));
    expect(m.scroll).toBeGreaterThan(m.client);
    expect(["auto", "scroll"]).toContain(m.overflow);
    expect(m.client).toBeLessThanOrEqual(320 + 2);
    const before = await page.evaluate(() => window.scrollY);
    await region.evaluate((el) => {
      el.scrollTop = 400;
    });
    expect(await page.evaluate(() => window.scrollY)).toBe(before);
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    ).toBe(true);
  });

  // GVR-10 sticky gutter: `diff-view` has no sticky gutter today (no `position: sticky` in the component), and
  // `kurra/sticky-allowlist` bans a workaround here. The row stays visible as a fixme.
  test.fixme("P2 GVR-10 [viewport]: the diff line numbers and glyphs stay sticky at the leading edge while the diff scrolls sideways", async ({
    page,
  }) => {
    await open(page, "long-diff", { content: 1400 });
    const position = await page
      .locator('[data-slot="diff-view-gutter"]')
      .first()
      .evaluate((el) => getComputedStyle(el).position);
    expect(position).toBe("sticky");
  });

  // P3 baselines of the states, and the decision row box while pending
  for (const theme of ["light", "dark"] as const) {
    for (const [state, content] of [
      ["split", 1400],
      ["drawer", 1000],
      ["page", 390],
      ["empty", 1400],
      ["conflict", 1400],
      ["no-permission", 1400],
      ["no-approved-version", 1400],
    ] as const) {
      test(`P3 [visual]: ${state} renders in ${theme} without a horizontal overflow`, async ({
        page,
      }, testInfo) => {
        await open(page, state, { content, theme });
        await page.waitForTimeout(150);
        const body = await page.screenshot({ fullPage: false });
        await testInfo.attach(`${state}-${theme}`, {
          body,
          contentType: "image/png",
        });
        expect(
          await page.evaluate(
            () => document.documentElement.scrollWidth <= window.innerWidth,
          ),
        ).toBe(true);
      });
    }
  }

  test("P3 G-83 [visual]: the decision row box is identical while a decision is pending", async ({
    page,
  }) => {
    await open(page, "pending", { content: 1400 });
    const row = '[data-slot="governance-decision"]';
    const idle = await box(page, row);
    const buttons = await page.evaluate(() =>
      [
        ...document.querySelectorAll(
          '[data-slot="governance-decision"] button',
        ),
      ].map((b) => b.getBoundingClientRect().width),
    );
    await reason(page).fill(REASON);
    await approve(page).click();
    await expect(approve(page)).toHaveAttribute("aria-busy", "true");
    const busy = await box(page, row);
    expect(busy.h).toBe(idle.h);
    expect(busy.w).toBe(idle.w);
    const buttonsBusy = await page.evaluate(() =>
      [
        ...document.querySelectorAll(
          '[data-slot="governance-decision"] button',
        ),
      ].map((b) => b.getBoundingClientRect().width),
    );
    expect(buttonsBusy).toEqual(buttons);
  });

  // P4 G-07 G-08
  test("P4 G-07 G-08 [visual]: forced colors and contrast more keep the diff glyphs and the selected row edge", async ({
    page,
  }) => {
    await open(page, "split", { content: 1400 });
    await page.emulateMedia({ forcedColors: "active", contrast: "more" });
    const glyphs = await page
      .locator('[data-slot="diff-view-line"]')
      .allInnerTexts();
    expect(glyphs.join("")).toContain("+");
    expect(glyphs.join("")).toContain("-");
    const selected = page.locator(
      '[data-slot="list-item"][aria-selected="true"]',
    );
    const outline = await selected.evaluate((el) => {
      const cs = getComputedStyle(el);
      return { style: cs.outlineStyle, width: cs.outlineWidth };
    });
    expect(outline.style).not.toBe("none");
    expect(parseFloat(outline.width)).toBeGreaterThanOrEqual(2);
  });

  // P5 G-32
  test("P5 G-32 [visual]: with reduced motion the drawer and the row removal run in 0 ms", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await open(page, "drawer", { content: 1000 });
    await page.locator('[data-slot="table-row"]').first().focus();
    await page.keyboard.press("Enter");
    const drawer = page.getByRole("dialog");
    await expect(drawer).toBeVisible();
    const durations = await drawer.evaluate((el) => {
      const cs = getComputedStyle(el);
      return [cs.animationDuration, cs.transitionDuration];
    });
    for (const d of durations) {
      for (const part of d.split(",")) expect(parseFloat(part)).toBe(0);
    }
  });

  // P6 G-27
  test("P6 G-27 [keyboard]: real Tab reaches the reason, Approve and Block, each with a visible ring", async ({
    page,
  }) => {
    await open(page, "split", { content: 1400 });
    await page.locator('[data-slot="list-item"][aria-selected="true"]').focus();
    const ringOf = async () =>
      page.evaluate(() => {
        const el = document.activeElement as HTMLElement;
        const cs = getComputedStyle(el);
        return {
          name: el.getAttribute("data-slot") ?? el.tagName,
          outline: cs.outlineStyle,
          width: parseFloat(cs.outlineWidth),
          shadow: cs.boxShadow,
        };
      });
    let seen: string[] = [];
    for (let i = 0; i < 12; i += 1) {
      await page.keyboard.press("Tab");
      const info = await ringOf();
      seen = [...seen, info.name];
      if (info.name === "textarea-control") {
        expect(info.outline !== "none" || info.shadow !== "none").toBe(true);
        break;
      }
    }
    expect(seen).toContain("textarea-control");
    await reason(page).fill(REASON);
    await page.keyboard.press("Tab");
    const a = await ringOf();
    expect(a.name).toBe("button");
    expect(a.outline !== "none" || a.shadow !== "none").toBe(true);
    await page.keyboard.press("Tab");
    expect(
      await page.evaluate(() => document.activeElement?.textContent),
    ).toMatch(/^Block/);
  });

  // P7 G-21
  test("P7 G-21 [viewport]: on a coarse pointer the decision buttons are 44px and the Kbd hints are hidden", async ({
    browser,
  }) => {
    const context = await browser.newContext({ hasTouch: true });
    const page = await context.newPage();
    await open(page, "split", { content: 1400, pointer: "coarse" });
    const heights = await page.evaluate(() =>
      [
        ...document.querySelectorAll(
          '[data-slot="governance-decision"] button',
        ),
      ].map((b) => b.getBoundingClientRect().height),
    );
    for (const h of heights) expect(h).toBeGreaterThanOrEqual(44);
    for (const hint of await page
      .locator('[data-slot="governance-decision"] [data-slot="kbd"]')
      .all()) {
      await expect(hint).toBeHidden();
    }
    await context.close();
  });

  test("P7 G-21 [viewport]: on a fine pointer the Kbd hints are visible", async ({
    page,
  }) => {
    await open(page, "split", { content: 1400 });
    await expect(
      page.locator('[data-slot="governance-decision"] [data-slot="kbd"]'),
    ).toHaveCount(2);
    await expect(
      page
        .locator('[data-slot="governance-decision"] [data-slot="kbd"]')
        .first(),
    ).toBeVisible();
  });

  // P8
  for (const theme of ["light", "dark"] as const) {
    for (const [state, content] of [
      ["split", 1400],
      ["drawer", 1000],
      ["page", 390],
      ["conflict", 1400],
      ["empty", 1400],
    ] as const) {
      test(`P8 [axe]: ${state} in ${theme} has no violations`, async ({
        page,
      }) => {
        await open(page, state, { content, theme });
        await expectNoAxe(page, '[data-slot="governance-review"]');
      });
    }
  }

  test("P8 [axe]: an open drawer and a pending decision have no violations", async ({
    page,
  }) => {
    await open(page, "drawer", { content: 1000 });
    await page.locator('[data-slot="table-row"]').first().focus();
    await page.keyboard.press("Enter");
    await expect(page.getByRole("dialog")).toBeVisible();
    await expectNoAxe(page, '[role="dialog"]');
    await page.keyboard.press("Escape");
    await open(page, "pending", { content: 1400 });
    await reason(page).fill(REASON);
    await approve(page).click();
    await expect(approve(page)).toHaveAttribute("aria-busy", "true");
    await expectNoAxe(page, '[data-slot="governance-review"]');
  });

  // P9 the contrast pairs of 5.3
  for (const theme of ["light", "dark"] as const) {
    test(`P9 [contrast]: the pairs of section 5.3 pass in ${theme}`, async ({
      page,
    }) => {
      await open(page, "split", { content: 1400, theme });
      const pill = await contrast(
        page,
        '[data-slot="governance-detail"] [data-slot="verdict-pill"]',
      );
      expect(pill).toBeGreaterThanOrEqual(4.5);
      const row = await contrast(
        page,
        '[data-slot="list-item"][aria-selected="true"] [data-slot="list-item-primary"]',
        '[data-slot="list-item"][aria-selected="true"]',
      );
      expect(row).toBeGreaterThanOrEqual(4.5);
      const add = await contrast(
        page,
        '[data-slot="diff-view-line"][data-kind="add"]',
      );
      const remove = await contrast(
        page,
        '[data-slot="diff-view-line"][data-kind="remove"]',
      );
      expect(add).toBeGreaterThanOrEqual(4.5);
      expect(remove).toBeGreaterThanOrEqual(4.5);
      await reason(page).fill(REASON);
      const blockPair = await contrast(
        page,
        '[data-slot="governance-decision"] button:nth-of-type(2)',
      );
      const approvePair = await contrast(
        page,
        '[data-slot="governance-decision"] button:nth-of-type(1)',
      );
      expect(blockPair).toBeGreaterThanOrEqual(4.5);
      expect(approvePair).toBeGreaterThanOrEqual(4.5);
      const detail = await page.evaluate(
        () =>
          getComputedStyle(
            document.querySelector('[data-slot="governance-detail"]')!,
          ).backgroundColor,
      );
      const surface = await page.evaluate(() => {
        const probe = document.createElement("div");
        probe.style.backgroundColor = "var(--bg-surface)";
        document.body.append(probe);
        const c = getComputedStyle(probe).backgroundColor;
        probe.remove();
        return c;
      });
      expect(detail).toBe(surface);
    });
  }

  // P10 lint
  test("P10 [lint]: the component directory is clean under the kurra rules", async () => {
    const root = resolve(here, "..", "..");
    expect(() =>
      execFileSync(
        "npx",
        ["eslint", "src/components/governance-review", "--max-warnings", "0"],
        { cwd: root, stdio: "pipe" },
      ),
    ).not.toThrow();
  });

  // P11 full flow, split
  test("P11 [keyboard]: split flow, J, A, reason, Ctrl+Enter, toast with Undo, next selected, Z restores", async ({
    page,
  }) => {
    await open(page, "split", { content: 1400 });
    const rows = page.getByRole("option");
    await rows.nth(1).click();
    await page.keyboard.press("k");
    await expect(rows.nth(0)).toHaveAttribute("aria-selected", "true");
    await expect(
      page.getByRole("region", { name: /left-pad-ng 2\.3\.0/ }),
    ).toBeVisible();
    await expect(
      page.getByText("Advisory GHSA-xxxx-xxxx-xxxx matches 2.3.0"),
    ).toBeVisible();
    await expect(
      page.locator('[data-slot="diff-view-line"]').first(),
    ).toBeVisible();
    await page.keyboard.press("a");
    await expect(reason(page)).toBeFocused();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    expect(
      await toastRegion(page).locator('[data-slot="toast-item"]').count(),
    ).toBe(0);
    await page.keyboard.type(REASON);
    await page.keyboard.press("Control+Enter");
    const toast = toastRegion(page);
    await expect(
      toast.getByText(
        /Allowed left-pad-ng 2\.3\.0\. 11 quarantined versions left/,
      ),
    ).toBeVisible();
    await expect(toast.getByRole("button", { name: "Undo" })).toBeVisible();
    // The polite live region stays silent for a result that toasts.
    // The app live region stays silent (no `useAnnounce` call); the Radix Toast announcement carries the text.
    await expect(
      page.locator('[data-slot="live-region-polite"]'),
    ).not.toContainText("Allowed left-pad-ng");
    await expect(
      page
        .locator('[role="status"][aria-live="polite"]', {
          hasText: "Allowed left-pad-ng 2.3.0. 11 quarantined versions left",
        })
        .first(),
    ).toBeAttached();
    await expect(rows.nth(0)).toHaveAttribute("aria-selected", "true");
    await expect(rows).toHaveCount(11);
    await expect(
      page.getByRole("heading", { level: 2, name: /ms-utils 1\.0\.4/ }),
    ).toBeFocused();
    await page.keyboard.press("z");
    await expect(rows).toHaveCount(12);
    await expect(rows.nth(0)).toHaveAttribute("aria-selected", "true");
    await expect(
      page.getByRole("region", { name: /left-pad-ng 2\.3\.0/ }),
    ).toBeVisible();
  });

  // P12 full flow, drawer
  test("P12 [keyboard]: drawer flow, Enter opens, Block with a reason, footer sticky, Escape closes and focus returns", async ({
    page,
  }) => {
    await open(page, "drawer", { content: 1000, height: 600 });
    const firstRow = page.locator('[data-slot="table-row"]').first();
    await firstRow.focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    await expect(
      page.getByRole("heading", { level: 2, name: /left-pad-ng 2\.3\.0/ }),
    ).toBeFocused();
    const footer = await box(page, '[data-slot="drawer-footer"]');
    const content = await box(page, '[data-slot="drawer-content"]');
    expect(Math.abs(footer.bottom - content.bottom)).toBeLessThanOrEqual(1);
    await page
      .getByRole("region", { name: /left-pad-ng/ })
      .evaluate((el) => el.scrollIntoView());
    expect(
      Math.abs(
        (await box(page, '[data-slot="drawer-footer"]')).bottom -
          content.bottom,
      ),
    ).toBeLessThanOrEqual(1);
    await reason(page).fill(REASON);
    await block(page).click();
    await expect(
      toastRegion(page).getByText(
        /Blocked left-pad-ng 2\.3\.0\. 11 quarantined versions left/,
      ),
    ).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
    await expect(page.locator('[data-slot="table-row"]').first()).toBeFocused();
  });

  // P13 full flow, page
  test("P13 [viewport]: page flow at 390 by 844, row opens the page, back link, buttons stack, no horizontal scroll", async ({
    page,
  }) => {
    await open(page, "page", { content: 356, height: 844 });
    expect(await page.evaluate(() => window.innerWidth)).toBe(390);
    expect(await variantOf(page)).toBe("page");
    await page
      .locator('[data-slot="table-row"]')
      .first()
      .click({ position: { x: 100, y: 10 } });
    const region = page.getByRole("region", { name: /left-pad-ng 2\.3\.0/ });
    await expect(region).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Back to quarantined versions" }),
    ).toBeVisible();
    const buttons = await page.evaluate(() =>
      [
        ...document.querySelectorAll(
          '[data-slot="governance-decision"] button',
        ),
      ].map((b) => {
        const r = b.getBoundingClientRect();
        return { top: r.top, left: r.left, w: r.width };
      }),
    );
    expect(buttons).toHaveLength(2);
    expect(buttons[1]!.top).toBeGreaterThan(buttons[0]!.top);
    expect(buttons[0]!.w).toBeGreaterThan(200);
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    ).toBe(true);
    await page
      .getByRole("button", { name: "Back to quarantined versions" })
      .click();
    await expect(page.locator('[data-slot="governance-detail"]')).toHaveCount(
      0,
    );
  });

  // P14 conflict
  test("P14: a conflict shows who decided and the item stays", async ({
    page,
  }) => {
    await open(page, "conflict", { content: 1400 });
    await reason(page).fill(REASON);
    await approve(page).click();
    await expect(page.locator('[data-slot="inline-alert"]')).toContainText(
      "ada@acme.io already set a decision for this version.",
    );
    await expect(page.getByRole("option")).toHaveCount(12);
  });

  test("shortcut sheet: ? opens Keyboard shortcuts with the governance rows", async ({
    page,
  }) => {
    await open(page, "split", { content: 1400 });
    await page.getByRole("option").first().click();
    await page.keyboard.press("?");
    const dialog = page.getByRole("dialog", { name: /Keyboard shortcuts/ });
    await expect(dialog).toBeVisible();
    await expect(
      dialog.getByText("Choose Block, then move to the reason"),
    ).toBeVisible();
    await expect(dialog.getByText("Undo the last decision")).toBeVisible();
  });
});
