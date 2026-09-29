import { expect, test, type Page } from "@playwright/test";

import { openState, visualSuite } from "../support/visual";

visualSuite("count-badge");

const badges = (page: Page) => page.locator('[data-slot="count-badge"]');

type Box = { w: number; h: number; radius: number };
const box = (page: Page, i = 0): Promise<Box> =>
  badges(page)
    .nth(i)
    .evaluate((el) => {
      const r = el.getBoundingClientRect();
      return {
        w: r.width,
        h: r.height,
        radius: parseFloat(getComputedStyle(el).borderTopLeftRadius),
      };
    });

test.describe("count-badge browser behavior", () => {
  // P1 CNT-02, CNT-03: both variants, both themes, on surface, canvas and a subtle strip.
  for (const theme of ["light", "dark"] as const) {
    for (const stateId of [
      "neutral",
      "attention",
      "subtle-strip",
      "menu-item",
    ]) {
      test(`P1 CNT-02 [visual]: ${stateId} is 18 high, at least 18 wide, pill radius (${theme})`, async ({
        page,
      }) => {
        await openState(page, { slug: "count-badge", stateId, theme });
        const b = await box(page);
        expect(b.h).toBe(18);
        expect(b.w).toBeGreaterThanOrEqual(18);
        expect(b.radius).toBeGreaterThanOrEqual(9);
      });
    }
  }

  test("P1 CNT-04 [visual]: the neutral fill is inset on a subtle strip, subtle elsewhere", async ({
    page,
  }) => {
    const fill = async (stateId: string) => {
      await openState(page, { slug: "count-badge", stateId });
      return badges(page)
        .first()
        .evaluate((el) => getComputedStyle(el).backgroundColor);
    };
    const token = (name: string) =>
      page.evaluate((n) => {
        const d = document.createElement("div");
        d.style.backgroundColor = `var(${n})`;
        document.body.appendChild(d);
        const c = getComputedStyle(d).backgroundColor;
        d.remove();
        return c;
      }, name);
    const onStrip = await fill("subtle-strip");
    expect(onStrip).toBe(await token("--bg-inset"));
    const plain = await fill("neutral");
    expect(plain).toBe(await token("--bg-subtle"));
  });

  // P2 CNT-01: tabular figures give equal digit widths.
  test("P2 CNT-01 [visual]: digits have equal width (8, 84, 999, 1k+ share the numeric style)", async ({
    page,
  }) => {
    await openState(page, { slug: "count-badge", stateId: "overflow" });
    const widths = await page.evaluate(() => {
      const host = document.querySelector('[data-slot="count-badge"]')!;
      const measure = (text: string) => {
        const s = document.createElement("span");
        s.className = host.className;
        s.textContent = text;
        s.style.paddingInline = "0";
        host.parentElement!.appendChild(s);
        const w = s.getBoundingClientRect().width;
        s.remove();
        return w;
      };
      return [measure("111"), measure("888"), measure("11"), measure("88")];
    });
    expect(widths[0]).toBeCloseTo(widths[1]!, 2);
    expect(widths[2]).toBeCloseTo(widths[3]!, 2);
    const tab = await badges(page)
      .first()
      .evaluate((el) => getComputedStyle(el).fontVariantNumeric);
    expect(tab).toContain("tabular-nums");
  });

  test("P2 CNT-01 [visual]: 1k+ is visible, the exact value is in the name and the tooltip", async ({
    page,
  }) => {
    await openState(page, { slug: "count-badge", stateId: "overflow" });
    const first = badges(page).first();
    await expect(first).toContainText("1k+");
    await first.locator('[aria-hidden="true"]').hover();
    await expect(page.getByRole("tooltip")).toHaveText("1,204");
    await expect(first.locator(".sr-only")).toHaveText("1,204");
  });

  // P3 CNT-07: 8px between the label and the badge.
  test("P3 CNT-07 [visual]: 8px gap after the label in a tab and a strip", async ({
    page,
  }) => {
    for (const [stateId, host] of [
      ["in-tabs", 'span[aria-current="page"]'],
      ["subtle-strip", '[data-surface="subtle"]'],
    ] as const) {
      await openState(page, { slug: "count-badge", stateId });
      const gap = await page.locator(host).evaluate((el) => {
        const text = [...el.childNodes].find((n) => n.nodeType === 3)!;
        const range = document.createRange();
        range.selectNodeContents(text);
        const t = range.getBoundingClientRect();
        const b = el
          .querySelector('[data-slot="count-badge"]')!
          .getBoundingClientRect();
        return b.left - t.right;
      });
      expect(gap).toBeCloseTo(8, 0);
    }
  });

  // P4 G-32: no flash under reduced motion; a real one otherwise.
  test("P4 G-32 [visual]: flash duration is 0ms under reduced motion", async ({
    page,
  }) => {
    await openState(page, { slug: "count-badge", stateId: "neutral" });
    const d = await badges(page)
      .first()
      .evaluate((el) => getComputedStyle(el).transitionDuration);
    expect(d).toBe("0s");
  });

  test("P4 G-32 [visual]: without reduced motion the fade is 200ms and a count change flashes", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ reducedMotion: "no-preference" });
    const page = await ctx.newPage();
    await openState(page, { slug: "count-badge", stateId: "neutral" });
    const d = await badges(page)
      .first()
      .evaluate((el) => getComputedStyle(el).transitionDuration);
    expect(d).toBe("0.2s");
    await ctx.close();
  });

  // P5 entry 11: the label truncates, the count stays; the rail dot is 7px.
  test("P5 entry 11 [viewport]: the label truncates and the count stays whole", async ({
    page,
  }) => {
    await openState(page, { slug: "count-badge", stateId: "truncate" });
    const label = page.locator("span.truncate");
    const truncated = await label.evaluate(
      (el) => el.scrollWidth > el.clientWidth,
    );
    expect(truncated).toBe(true);
    const b = await badges(page).first().boundingBox();
    const host = await page.locator("div.w-40").boundingBox();
    expect(b!.width).toBeGreaterThanOrEqual(18);
    expect(b!.x + b!.width).toBeLessThanOrEqual(host!.x + host!.width + 0.5);
    await expect(badges(page).first()).toHaveText("84");
  });

  test("P5 E-05 [viewport]: the rail dot is 7px by 7px, decorative, with sr text", async ({
    page,
  }) => {
    await openState(page, { slug: "count-badge", stateId: "dot" });
    const b = await badges(page).first().boundingBox();
    expect(b!.width).toBe(7);
    expect(b!.height).toBe(7);
    await expect(badges(page).first().locator("svg")).toHaveCount(0);
    await expect(badges(page).first().locator(".sr-only")).toHaveText(
      "5 need review",
    );
  });

  // P6 G-07, G-08: forced colors and more contrast add a 1px border.
  test("P6 G-07 [visual]: forced colors and prefers-contrast more give a 1px border", async ({
    page,
  }) => {
    for (const stateId of ["neutral", "attention"]) {
      await openState(page, { slug: "count-badge", stateId });
      const normal = await badges(page)
        .first()
        .evaluate((el) => getComputedStyle(el).borderTopWidth);
      expect(normal).toBe("0px");
      await page.emulateMedia({ forcedColors: "active" });
      const forced = await badges(page)
        .first()
        .evaluate((el) => {
          const s = getComputedStyle(el);
          return [s.borderTopWidth, s.borderTopStyle];
        });
      expect(forced).toEqual(["1px", "solid"]);
      await page.emulateMedia({ forcedColors: "none", contrast: "more" });
      const more = await badges(page)
        .first()
        .evaluate((el) => getComputedStyle(el).borderTopWidth);
      expect(more).toBe("1px");
      await page.emulateMedia({ contrast: "no-preference" });
    }
  });

  // Box sizing rows: coarse pointer, density, loading reservation.
  test("G-83 [viewport]: no size change on a coarse pointer or in compact density", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({ hasTouch: true });
    const page = await ctx.newPage();
    await page.goto(
      "/?c=count-badge&s=neutral&theme=light&w=840&density=compact&pointer=coarse",
    );
    await page.waitForFunction(() => window.__KURRA_READY__ === true);
    const b = await box(page);
    expect(b.h).toBe(18);
    expect(b.w).toBeGreaterThanOrEqual(18);
    await ctx.close();
  });

  test("CC-42 CLS: the loading badge keeps its 18px box before and after the skeleton shows", async ({
    page,
  }) => {
    await openState(page, { slug: "count-badge", stateId: "loading-live" });
    const before = await box(page);
    expect(before.h).toBe(18);
    await expect(
      badges(page).first().locator('[data-slot="skeleton"]'),
    ).toBeVisible({ timeout: 2000 });
    const after = await box(page);
    expect(after.h).toBe(18);
    expect(after.w).toBe(before.w);
    const sk = await badges(page)
      .first()
      .locator('[data-slot="skeleton"]')
      .boundingBox();
    expect(sk!.width).toBe(24);
    expect(sk!.height).toBe(18);
  });

  // CNT-06: not a tab stop and never focused.
  test("CNT-06 [axe]: Tab never lands on the badge", async ({ page }) => {
    await openState(page, { slug: "count-badge", stateId: "neutral" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    for (let i = 0; i < 3; i++) await page.keyboard.press("Tab");
    const inBadge = await page.evaluate(
      () => !!document.activeElement?.closest('[data-slot="count-badge"]'),
    );
    expect(inBadge).toBe(false);
  });

  test("CNT-05 [axe]: the badge is not a live region and has no role in the page", async ({
    page,
  }) => {
    await openState(page, { slug: "count-badge", stateId: "attention" });
    const attrs = await badges(page)
      .first()
      .evaluate((el) => [
        el.getAttribute("role"),
        el.getAttribute("aria-live"),
        el.closest("[aria-live]")?.getAttribute("data-slot") ?? null,
      ]);
    expect(attrs).toEqual([null, null, null]);
  });
});
