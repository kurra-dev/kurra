import { expect, test, type Page } from "@playwright/test";

import {
  expectNoAxeViolations,
  openState,
  visualSuite,
} from "../support/visual";

visualSuite("secret-input");

const SLUG = "secret-input";

const setHost = (page: Page, px: number) =>
  page.evaluate((w) => {
    document.querySelector<HTMLElement>("[data-host]")!.style.width = `${w}px`;
  }, px);

async function openCoarse(page: Page, stateId: string, width = 390) {
  const params = new URLSearchParams({
    c: SLUG,
    s: stateId,
    theme: "light",
    w: String(width),
    density: "comfortable",
    pointer: "coarse",
  });
  await page.goto(`/?${params.toString()}`);
  await page.waitForFunction(() => window.__KURRA_READY__ === true);
}

const tokenRgb = (page: Page, token: string) =>
  page.evaluate((t) => {
    const probe = document.createElement("i");
    probe.style.color = `var(${t})`;
    document.body.append(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    return c;
  }, token);
const luminance = (rgb: string) => {
  const [r, g, b] = (rgb.match(/[\d.]+/g) ?? []).slice(0, 3).map((v) => {
    const c = Number(v) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  }) as [number, number, number];
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
const contrast = (a: string, b: string) => {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [
    number,
    number,
  ];
  return (hi + 0.05) / (lo + 0.05);
};

const copy = (page: Page) => page.getByRole("button", { name: "Copy token" });
const valueBox = (page: Page) =>
  page.locator('[data-slot="secret-input-value"]');

test.describe("secret-input browser behavior", () => {
  test("P1 SEC section 11 [viewport]: Copy sits below the box, full width under 480px of vp content, natural width from 480", async ({
    page,
  }) => {
    // Stage width includes 32px of padding: 511 gives 479 of vp content, 512 gives 480, 513 gives 481.
    for (const [stage, full] of [
      [511, true],
      [512, false],
      [513, false],
      [840, false],
    ] as const) {
      await openState(page, { slug: SLUG, stateId: "once-host", width: stage });
      const b = (await valueBox(page).boundingBox())!;
      const c = (await copy(page).boundingBox())!;
      expect(c.y, `${stage}`).toBeGreaterThan(b.y + b.height);
      if (full) expect(c.width, `${stage}`).toBeCloseTo(b.width, 0);
      else expect(c.width, `${stage}`).toBeLessThan(b.width);
    }
  });

  test("P1 SEC section 11 [viewport]: matrix 320x568 and 390x844, no horizontal page scroll", async ({
    page,
  }) => {
    for (const [vw, vh] of [
      [320, 568],
      [390, 844],
    ] as const) {
      await page.setViewportSize({ width: vw, height: vh });
      for (const stateId of ["created-once", "entry-masked", "stored"]) {
        await openState(page, { slug: SLUG, stateId, width: vw - 2 });
        const overflow = await page.evaluate(
          () =>
            document.documentElement.scrollWidth -
            document.documentElement.clientWidth,
        );
        expect(overflow, `${vw} ${stateId}`).toBeLessThanOrEqual(0);
      }
      await openState(page, {
        slug: SLUG,
        stateId: "once-host",
        width: vw - 2,
      });
      const b = (await valueBox(page).boundingBox())!;
      const c = (await copy(page).boundingBox())!;
      expect(c.width).toBeCloseTo(b.width, 0);
    }
  });

  test("P2 SEC-09 [visual]: a 60 and a 70 character token wraps at 240px and 360px without an ellipsis, a scrollbar or a height change on re-render", async ({
    page,
  }) => {
    for (const stateId of ["once-60", "once-70"] as const) {
      for (const px of [240, 360]) {
        await openState(page, { slug: SLUG, stateId, width: 480 });
        await setHost(page, px);
        const info = await valueBox(page).evaluate((el) => {
          const cs = getComputedStyle(el);
          return {
            text: el.textContent,
            scrollW: el.scrollWidth,
            clientW: el.clientWidth,
            overflowX: cs.overflowX,
            textOverflow: cs.textOverflow,
            wrap: cs.overflowWrap,
            h: el.getBoundingClientRect().height,
          };
        });
        expect(info.text!.length).toBe(stateId === "once-60" ? 60 : 70);
        expect(info.text).not.toContain("…");
        expect(info.scrollW).toBeLessThanOrEqual(info.clientW);
        expect(info.textOverflow).toBe("clip");
        expect(info.wrap).toBe("anywhere");
        expect(info.overflowX).toBe("visible");
        // At most 3 lines of 20px plus 24px padding and 2px border.
        expect(info.h, `${stateId} ${px}`).toBeLessThanOrEqual(3 * 20 + 24 + 2);
        await setHost(page, px);
        expect(
          (await valueBox(page).boundingBox())!.height,
          `${stateId} ${px} stable`,
        ).toBe(info.h);
      }
    }
  });

  test("P3 G-88 [visual]: under a compact ancestor the entry keeps the comfortable height and the created-once box the same look", async ({
    page,
  }) => {
    const heights = async (density: string) => {
      await openState(page, {
        slug: SLUG,
        stateId: "entry-masked",
        density,
      });
      return page
        .locator('[data-slot="text-input"]')
        .evaluate((el) => el.getBoundingClientRect().height);
    };
    const comfortable = await heights("comfortable");
    const compact = await heights("compact");
    expect(compact).toBe(comfortable);
    // 32px control plus the 1px edges: the toggle slot is 32px inside the border (specimen), so the box is 34px.
    expect(comfortable).toBe(34);
    await openState(page, {
      slug: SLUG,
      stateId: "created-once",
      density: "compact",
    });
    const root = page.locator('[data-slot="secret-input"]');
    await expect(root).toHaveAttribute("data-density", "comfortable");
  });

  test("P3 G-83 [visual]: the entry box is the same height empty, filled, revealed and with Clear", async ({
    page,
  }) => {
    await openState(page, { slug: SLUG, stateId: "live" });
    const box = page.locator('[data-slot="text-input"]');
    const h0 = (await box.boundingBox())!.height;
    const input = page.getByLabel("Access token for npmjs");
    await input.fill("npm_0123456789abcdef");
    expect((await box.boundingBox())!.height).toBe(h0);
    await page.getByRole("button", { name: "Show credential" }).click();
    await expect(page.getByText("Visible")).toBeVisible();
    expect((await box.boundingBox())!.height).toBe(h0);
    await page.getByRole("button", { name: "Clear credential" }).click();
    expect((await box.boundingBox())!.height).toBe(h0);
  });

  test("P4 G-07 G-08 [visual]: forced colors keeps the toggle glyph, the Visible text and the Caps Lock hint text", async ({
    page,
  }) => {
    await page.emulateMedia({ forcedColors: "active" });
    await openState(page, { slug: SLUG, stateId: "entry-revealed" });
    const toggle = page.getByRole("button", { name: "Hide credential" });
    await expect(toggle).toBeVisible();
    const stroke = await toggle
      .locator("svg")
      .first()
      .evaluate((el) => getComputedStyle(el).stroke);
    expect(stroke).not.toBe("none");
    expect(stroke).not.toBe("transparent");
    await expect(page.getByText("Visible")).toBeVisible();
    await openState(page, { slug: SLUG, stateId: "focus-visible-toggle" });
    await page.locator("body").click({ position: { x: 1, y: 1 } });
    await page.keyboard.press("Tab");
    await page
      .getByLabel("Access token for npmjs")
      .evaluate((el) =>
        el.dispatchEvent(
          new KeyboardEvent("keydown", {
            key: "a",
            modifierCapsLock: true,
            bubbles: true,
          }),
        ),
      );
    await expect(page.getByText("Caps Lock is on")).toBeVisible();
    await expect(
      page.locator('[data-slot="secret-input-hint"] svg'),
    ).toBeVisible();
    await openState(page, { slug: SLUG, stateId: "stored" });
    await expect(page.getByText("Set", { exact: true })).toBeVisible();
    await page.emulateMedia({ forcedColors: "none", contrast: "more" });
    await openState(page, { slug: SLUG, stateId: "entry-revealed" });
    await expect(page.getByText("Visible")).toBeVisible();
  });

  test("P5 G-32 [visual]: the glyph swap has no animation and reduced motion removes the edge transition", async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openState(page, { slug: SLUG, stateId: "entry-revealed" });
    const info = await page.evaluate(() => {
      const svg = document.querySelector(
        '[data-slot="secret-input-reveal"] svg',
      )!;
      const box = document.querySelector('[data-slot="text-input"]')!;
      return {
        svg: getComputedStyle(svg).transitionDuration,
        svgAnim: getComputedStyle(svg).animationName,
        box: getComputedStyle(box).transitionDuration,
      };
    });
    expect(info.svg).toBe("0s");
    expect(info.svgAnim).toBe("none");
    expect(info.box).toMatch(/^0(\.0+)?m?s$/);
  });

  test("P6 G-21 [viewport]: on a coarse pointer the toggle, Clear and Copy are at least 44px and 8px apart", async ({
    browser,
  }) => {
    const ctx = await browser.newContext({
      hasTouch: true,
      viewport: { width: 390, height: 800 },
    });
    const page = await ctx.newPage();
    await openCoarse(page, "live");
    await page.getByLabel("Access token for npmjs").fill("npm_0123456789ab");
    const t = (await page
      .getByRole("button", { name: "Show credential" })
      .boundingBox())!;
    const c = (await page
      .getByRole("button", { name: "Clear credential" })
      .boundingBox())!;
    for (const b of [t, c]) {
      expect(b.width).toBeGreaterThanOrEqual(44);
      expect(b.height).toBeGreaterThanOrEqual(44);
    }
    expect(c.x - (t.x + t.width)).toBeGreaterThanOrEqual(8);

    await openCoarse(page, "once-host");
    const cp = (await copy(page).boundingBox())!;
    const vb = (await valueBox(page).boundingBox())!;
    expect(cp.height).toBeGreaterThanOrEqual(44);
    expect(cp.width).toBeGreaterThanOrEqual(44);
    expect(cp.y - (vb.y + vb.height)).toBeGreaterThanOrEqual(8);
    await ctx.close();
  });

  test("P7 SEC-01 [axe]: zero axe violations in light and dark for every variant and state", async ({
    page,
  }) => {
    for (const theme of ["light", "dark"] as const) {
      for (const stateId of [
        "entry-masked",
        "entry-revealed",
        "error",
        "created-once",
        "stored",
        "replacing",
        "disabled",
      ]) {
        await openState(page, { slug: SLUG, stateId, theme });
        await expectNoAxeViolations(page);
      }
    }
  });

  test("P8 G-14 [contrast]: the pairs of section 5.3 meet their ratios in both themes", async ({
    page,
  }) => {
    const pairs = [
      ["--fg-default", "--bg-surface", 17.92, 15.17],
      ["--border-strong", "--bg-surface", 3.18, 3.74],
      ["--fg-muted", "--bg-surface", 6.97, 7.1],
      ["--verdict-allow", "--bg-surface", 6.14, 9.75],
      ["--verdict-quarantine", "--bg-surface", 6.39, 10.36],
    ] as const;
    for (const [i, theme] of (["light", "dark"] as const).entries()) {
      await openState(page, { slug: SLUG, stateId: "stored", theme });
      for (const pair of pairs) {
        const [fg, bg, ...ratios] = pair;
        const ratio = contrast(
          await tokenRgb(page, fg),
          await tokenRgb(page, bg),
        );
        const want = ratios[i]!;
        expect(ratio, `${fg} on ${bg} ${theme}`).toBeGreaterThanOrEqual(
          want - 0.05,
        );
        expect(ratio).toBeGreaterThanOrEqual(
          fg === "--border-strong" ? 3 : 4.5,
        );
      }
    }
  });
});
