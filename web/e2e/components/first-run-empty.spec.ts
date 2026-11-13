import { expect, test, type Locator, type Page } from "@playwright/test";

import { expectNoAxeViolations, visualSuite } from "../support/visual";

visualSuite("first-run-empty");

const SLUG = "first-run-empty";
type Theme = "light" | "dark";

// Stage width is the border box; the `vp` content box is 32px narrower (CC-58).
async function open(
  page: Page,
  stateId: string,
  o: { content?: number; theme?: Theme } = {},
) {
  const content = o.content ?? 800;
  const width = content + 32;
  await page.setViewportSize({ width: width + 64, height: 900 });
  await page.goto(
    `/?${new URLSearchParams({ c: SLUG, s: stateId, theme: o.theme ?? "light", w: String(width), cw: String(content) })}`,
  );
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
  await page.evaluate(() => document.fonts.ready);
}

const box = async (loc: Locator, nth = 0) => {
  const b = await loc.nth(nth).boundingBox();
  if (!b) throw new Error("no box");
  return b;
};
const root = (p: Page) => p.locator('[data-slot="first-run-empty"]');
const stepsOf = (p: Page) => p.locator('[data-slot="first-run-step"]');
const noHScroll = (p: Page) =>
  p.evaluate(
    () =>
      document.documentElement.scrollWidth <=
      document.documentElement.clientWidth,
  );

test.describe("first-run-empty geometry", () => {
  // P1 spec 11
  for (const content of [479, 480, 959, 960]) {
    test(`P1 spec 11 [viewport]: content ${content}`, async ({ page }) => {
      await open(page, "full-checklist", { content });
      const step = stepsOf(page).first();
      const body = await box(step.locator("h3").first());
      const action = await box(
        step.locator('[data-slot="first-run-action"] button'),
      );
      const row = await box(step);
      if (content < 480) {
        expect(action.y).toBeGreaterThanOrEqual(body.y + body.height);
        expect(action.width).toBeGreaterThan(row.width - 40);
      } else {
        expect(action.x).toBeGreaterThan(body.x + 100);
        expect(
          Math.abs(action.y + action.height / 2 - (row.y + row.height / 2)),
        ).toBeLessThan(30);
        expect(action.width).toBeLessThan(200);
      }
      const r = await box(root(page));
      expect(r.width).toBeCloseTo(Math.min(content, 760), 0);
      expect(await noHScroll(page)).toBe(true);
    });
  }

  test("P1 spec 11 [viewport]: the panel is 760px and left aligned on a wide stage", async ({
    page,
  }) => {
    await open(page, "full-checklist", { content: 1200 });
    const r = await box(root(page));
    const stage = await box(page.locator(".harness .state"));
    expect(r.width).toBeCloseTo(760, 0);
    expect(r.x - stage.x).toBeLessThan(2);
  });

  // P2 G-78
  for (const [w, h, name] of [
    [320, 568, "320x568"],
    [390, 844, "390x844"],
    [844, 390, "844x390"],
    [768, 1024, "768x1024"],
    [1280, 800, "1280x800"],
    [640, 400, "200% zoom of 1280x800"],
  ] as const) {
    test(`P2 G-78 [viewport]: ${name} has no horizontal page scroll and the code scrolls inside`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: w, height: h });
      await page.goto(
        `/?${new URLSearchParams({ c: SLUG, s: "long-command", theme: "light", w: String(w - 32), cw: String(w - 64) })}`,
      );
      await page.waitForFunction(() => window.__KURRA_READY__ === true);
      expect(await noHScroll(page)).toBe(true);
      const body = page.locator('[data-slot="code-block-body"]');
      const dims = await body.evaluate((el) => ({
        scroll: el.scrollWidth,
        client: el.clientWidth,
        overflow: getComputedStyle(el).overflowX,
      }));
      expect(dims.overflow).toBe("auto");
      if (w <= 844) expect(dims.scroll).toBeGreaterThan(dims.client);
    });
  }

  // P3 spec 11 row height stable across states, G-63 skeleton at final size
  test("P3 G-83 [visual]: a step row is the same height in every state that shows it", async ({
    page,
  }) => {
    const heights: number[] = [];
    for (const id of [
      "full-checklist",
      "partial-no-permission",
      "token-created",
    ]) {
      await open(page, id);
      heights.push((await box(stepsOf(page).first())).height);
    }
    expect(new Set(heights).size).toBe(1);
    expect(heights[0]).toBeGreaterThanOrEqual(72);
  });

  test("P3 G-63 G-64 [visual]: the three skeleton rows are as tall as the rows they stand for", async ({
    page,
  }) => {
    await open(page, "loading");
    const rows = page.locator(
      '[data-slot="first-run-empty"] [aria-hidden="true"] > div',
    );
    expect(await rows.count()).toBe(3);
    const loadingRow = (await box(rows)).height;
    await open(page, "full-checklist");
    expect((await box(stepsOf(page).first())).height).toBeCloseTo(
      loadingRow,
      0,
    );
  });

  test("P3 CLS [visual]: the panel does not shift when tabs change", async ({
    page,
  }) => {
    await open(page, "full-checklist");
    const before = await box(root(page));
    await page.getByRole("tab", { name: "PyPI" }).click();
    await page.getByRole("tab", { name: "Go", exact: true }).click();
    const after = await box(root(page));
    expect(Math.abs(after.height - before.height)).toBeLessThan(40);
    expect(after.y).toBe(before.y);
  });
});

test.describe("first-run-empty accessibility modes", () => {
  // P4 G-07, G-08: shapes and words carry the state
  test("P4 G-12 [visual]: forced colors keep the badge shapes and the words", async ({
    browser,
  }) => {
    const context = await browser.newContext({ forcedColors: "active" });
    const page = await context.newPage();
    await open(page, "partial-no-permission");
    const badges = page.locator('[data-slot="first-run-badge"]');
    const s = await badges.evaluateAll((els) =>
      els.map((el) => {
        const c = getComputedStyle(el);
        return {
          style: c.borderTopStyle,
          width: c.borderTopWidth,
          check: !!el.querySelector("svg"),
          color: c.borderTopColor,
        };
      }),
    );
    expect(s[0]).toMatchObject({ check: true, style: "solid" });
    expect(s[1]).toMatchObject({ check: false, style: "solid" });
    expect(parseFloat(s[1]!.width)).toBeGreaterThanOrEqual(2);
    expect(parseFloat(s[1]!.width)).toBeGreaterThan(parseFloat(s[0]!.width));
    expect(s[2]).toMatchObject({ check: false, style: "dashed" });
    expect(s[0]!.color).not.toBe("rgba(0, 0, 0, 0)");
    await expect(stepsOf(page).first()).toContainText("Done");
    await expect(stepsOf(page).nth(2)).toContainText(
      "Create a service principal first.",
    );
    await context.close();
  });

  test("P4 G-07 [visual]: prefers-contrast more thickens the current badge ring to 3px", async ({
    browser,
  }) => {
    const context = await browser.newContext({ contrast: "more" });
    const page = await context.newPage();
    await open(page, "full-checklist");
    const w = await page
      .locator('[data-slot="first-run-badge"]')
      .first()
      .evaluate((el) => getComputedStyle(el).borderTopWidth);
    expect(w).toBe("3px");
    await context.close();
  });

  // P5 G-32, G-33
  for (const reduced of [true, false]) {
    for (const id of [
      "full-checklist",
      "error",
      "loading",
      "partial-no-permission",
    ]) {
      test(`P5 G-32 G-33 FRE-08 [visual]: ${id} runs no animation on load (reduced motion ${reduced})`, async ({
        browser,
      }) => {
        const context = await browser.newContext({
          reducedMotion: reduced ? "reduce" : "no-preference",
        });
        const page = await context.newPage();
        await open(page, id);
        // The idle spinner slot of a Button is `invisible`; only visible motion counts.
        expect(
          await page.evaluate(
            () =>
              document.getAnimations().filter((a) => {
                const t = (a.effect as KeyframeEffect | null)?.target;
                return !(t instanceof Element && t.closest(".invisible"));
              }).length,
          ),
        ).toBe(0);
        await context.close();
      });
    }
  }

  // P6 G-27
  test("P6 G-27 [keyboard]: Tab order and the focus ring", async ({ page }) => {
    await open(page, "full-checklist");
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    const seen: string[] = [];
    for (let i = 0; i < 5; i++) {
      await page.keyboard.press("Tab");
      const info = await page.evaluate(() => {
        const el = document.activeElement as HTMLElement;
        const c = getComputedStyle(el);
        return {
          name: el.getAttribute("aria-label") ?? (el.textContent ?? "").trim(),
          outline: c.outlineStyle,
          width: parseFloat(c.outlineWidth),
          shadow: c.boxShadow,
        };
      });
      seen.push(info.name);
      expect(info.outline !== "none" || info.shadow !== "none").toBe(true);
    }
    expect(seen.slice(0, 4)).toEqual([
      "Create mirror",
      "Create service principal",
      "npm",
      "More",
    ]);
    expect(seen[4]).toMatch(/Copy/);
  });

  // P7 G-21
  test("P7 G-21 [viewport]: coarse pointer targets are at least 44px and actions fill the row under 480", async ({
    browser,
  }) => {
    const context = await browser.newContext({ hasTouch: true });
    const page = await context.newPage();
    await open(page, "full-checklist", { content: 440 });
    const targets = page.locator(
      '[data-slot="first-run-action"] button, [role="tab"], button:has-text("More"), [data-slot="code-block"] button',
    );
    const n = await targets.count();
    expect(n).toBeGreaterThan(4);
    for (let i = 0; i < n; i++) {
      expect((await box(targets, i)).height).toBeGreaterThanOrEqual(43.5);
    }
    const row = await box(stepsOf(page).first());
    const action = await box(
      stepsOf(page).first().locator('[data-slot="first-run-action"] button'),
    );
    expect(action.width).toBeGreaterThan(row.width - 40);
    await context.close();
  });

  // P8 G-83 axe in every state, both themes (the two specimen states run in the visual suite)
  for (const theme of ["light", "dark"] as const) {
    for (const id of [
      "token-created",
      "denied-add-upstream",
      "compact",
      "loading",
      "error",
      "long-command",
    ]) {
      test(`P8 [axe]: ${id} has no violations (${theme})`, async ({ page }) => {
        await open(page, id, { theme });
        if (id === "compact")
          await expect(page.locator('[data-slot="banner"]')).toBeVisible();
        await expectNoAxeViolations(page);
      });
    }
  }

  // P9 contrast pairs of 5.3
  for (const theme of ["light", "dark"] as const) {
    test(`P9 [contrast]: the five pairs of 5.3 pass (${theme})`, async ({
      page,
    }) => {
      await open(page, "token-created", { theme });
      const pairs = await page.evaluate(() => {
        const rgba = (css: string) => {
          const c = document.createElement("canvas");
          c.width = c.height = 1;
          const g = c.getContext("2d")!;
          g.clearRect(0, 0, 1, 1);
          g.fillStyle = css;
          g.fillRect(0, 0, 1, 1);
          const d = g.getImageData(0, 0, 1, 1).data;
          return [d[0]!, d[1]!, d[2]!, d[3]! / 255] as const;
        };
        const lum = ([r, g, b]: readonly number[]) => {
          const f = (v: number) => {
            const s = v / 255;
            return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
          };
          return 0.2126 * f(r!) + 0.7152 * f(g!) + 0.0722 * f(b!);
        };
        const ratio = (a: string, b: string) => {
          const la = lum(rgba(a));
          const lb = lum(rgba(b));
          return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
        };
        const bgOf = (el: Element): string => {
          let n: Element | null = el;
          while (n) {
            const bg = getComputedStyle(n).backgroundColor;
            if (rgba(bg)[3] === 1) return bg;
            n = n.parentElement;
          }
          return "rgb(255,255,255)";
        };
        const q = (s: string) => document.querySelector(s)!;
        const steps = document.querySelectorAll('[data-slot="first-run-step"]');
        const badge = (i: number) =>
          steps[i]!.querySelector('[data-slot="first-run-badge"]')!;
        const doneBadge = badge(0);
        const currentBadge = document.createElement("i"); // no current badge at (1,1,0) step 3 is current
        void currentBadge;
        const cur = badge(2);
        const title = steps[2]!.querySelector("h3")!;
        const code = q('[data-slot="code-block-body"]');
        const inset = bgOf(code);
        const tokens = [...code.querySelectorAll("span")]
          .filter((s) => s.textContent && s.children.length === 0)
          .map((s) => getComputedStyle(s).color);
        return {
          done: ratio(getComputedStyle(doneBadge).color, bgOf(doneBadge)),
          doneText: ratio(
            getComputedStyle(steps[0]!.querySelector("span:not([data-slot])")!)
              .color,
            bgOf(steps[0]!),
          ),
          current: ratio(getComputedStyle(cur).color, bgOf(cur)),
          currentRing: ratio(getComputedStyle(cur).borderTopColor, bgOf(cur)),
          titleCurrent: ratio(getComputedStyle(title).color, bgOf(title)),
          code: Math.min(...tokens.map((c) => ratio(c, inset))),
        };
      });
      expect(pairs.done).toBeGreaterThanOrEqual(15);
      expect(pairs.doneText).toBeGreaterThanOrEqual(4.5);
      expect(pairs.current).toBeGreaterThanOrEqual(5.8);
      expect(pairs.currentRing).toBeGreaterThanOrEqual(3);
      expect(pairs.titleCurrent).toBeGreaterThanOrEqual(15);
      expect(pairs.code).toBeGreaterThanOrEqual(4.5);
    });
    test(`P9 [contrast]: locked text is fg-subtle on the surface at 5.79 or more (${theme})`, async ({
      page,
    }) => {
      await open(page, "full-checklist", { theme });
      const r = await page.evaluate(() => {
        const el = document
          .querySelectorAll('[data-slot="first-run-step"]')[1]!
          .querySelector("h3")!;
        const c = document.createElement("canvas");
        c.width = c.height = 1;
        const g = c.getContext("2d")!;
        const px = (css: string) => {
          g.clearRect(0, 0, 1, 1);
          g.fillStyle = css;
          g.fillRect(0, 0, 1, 1);
          return [...g.getImageData(0, 0, 1, 1).data];
        };
        const l = ([r, gr, b]: number[]) => {
          const f = (v: number) => {
            const s = v / 255;
            return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
          };
          return 0.2126 * f(r!) + 0.7152 * f(gr!) + 0.0722 * f(b!);
        };
        const fg = l(px(getComputedStyle(el).color));
        const bg = l(
          px(
            getComputedStyle(document.querySelector('[data-slot="panel"]')!)
              .backgroundColor,
          ),
        );
        return (Math.max(fg, bg) + 0.05) / (Math.min(fg, bg) + 0.05);
      });
      expect(r).toBeGreaterThanOrEqual(5.79);
    });
  }
});

test.describe("first-run-empty flow", () => {
  // P11
  test("P11 full flow [keyboard]: a new tenant goes from 0 of 3 to a cached first package", async ({
    browser,
  }) => {
    const context = await browser.newContext();
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    const page = await context.newPage();
    await open(page, "flow");
    // The polite live region repeats the progress text; read the visible one.
    const progress = page.locator('[data-slot="first-run-progress"]');
    await expect(progress).toHaveText("0 of 3 steps done");
    const primary = page.locator('button[data-variant="primary"]');
    await expect(primary).toHaveCount(1);
    await expect(primary).toHaveText("Create mirror");
    const create = page.getByRole("button", {
      name: "Create service principal",
    });
    await create.focus();
    await expect(create).toBeFocused();
    await expect(create).toHaveAttribute("aria-disabled", "true");
    await create.click({ force: true });
    await expect(progress).toHaveText("0 of 3 steps done");
    await expect(page.getByText("Create a mirror first.")).toBeVisible();

    await primary.click();
    await expect(progress).toHaveText("1 of 3 steps done");
    await expect(primary).toHaveText("Create service principal");
    await expect(page.getByRole("tab")).toHaveCount(2);
    await expect(page.getByRole("tab", { name: "npm" })).toBeVisible();
    await expect(page.getByRole("tab", { name: "PyPI" })).toBeVisible();

    await primary.click();
    await expect(progress).toHaveText("2 of 3 steps done");
    await expect(
      page.getByRole("heading", { name: "Connect your client" }),
    ).toBeFocused();
    await expect(primary).toHaveCount(0);

    await page.getByRole("button", { name: /Copy/ }).click();
    const clip = await page.evaluate(() => navigator.clipboard.readText());
    expect(clip).toContain("$KURRA_TOKEN");
    expect(clip).not.toMatch(/kur_[A-Za-z0-9]{8}/);

    await page.getByRole("button", { name: "Run an install" }).click();
    await expect(page.locator('[data-slot="banner"]')).toContainText(
      "Your first package was cached",
    );
    await expect(page.locator('[data-slot="first-run-steps"]')).toHaveCount(0);

    await page.getByRole("button", { name: "Reload" }).click();
    await expect(root(page)).toHaveCount(0);
    await context.close();
  });

  // P12 FRE-09
  test("P12 FRE-09 [visual]: without permission the actions are blocked with a reason and the checklist stays visible", async ({
    page,
  }) => {
    await open(page, "denied-add-upstream");
    const add = page.getByRole("button", { name: "Create mirror" });
    await expect(add).toHaveAttribute("aria-disabled", "true");
    await page.keyboard.press("Tab");
    await expect(add).toBeFocused();
    await expect(page.getByRole("tooltip")).toContainText(
      "Needs the upstreams:write permission.",
    );
    await expect(
      page.getByText("Ask an admin to grant the permission."),
    ).toBeVisible();
    await expect(stepsOf(page)).toHaveCount(3);
  });

  test("P11 [viewport]: the More menu offers the rest of the supported ecosystems", async ({
    page,
  }) => {
    await open(page, "full-checklist");
    await page.getByRole("button", { name: "More" }).click();
    for (const name of [
      "Maven",
      "NuGet",
      "Helm",
      "apt",
      "Composer",
      "RPM",
      "RubyGems",
    ])
      await expect(page.getByRole("menuitem", { name })).toBeVisible();
  });
});
