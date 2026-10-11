import { expect, test } from "@playwright/test";

// The token layer as compiled (the Tailwind token map sections 1, 3, 8, 15), asserted in a real browser.
// The first two are the checks the frontend stack notes decision 5 requires: the self-referencing `@theme inline`
// entries must lose to the unlayered tokens.css.

test.describe("token layer", () => {
  test.beforeEach(async ({ page }) => {
    await page.goto("/?c=icon&s=families&theme=light&w=840");
    await page.waitForFunction(() => window.__KURRA_READY__ === true);
  });

  test("--radius-control is 6px and --radius-panel 8px on the root (unlayered tokens win)", async ({
    page,
  }) => {
    const v = await page.evaluate(() => {
      const cs = getComputedStyle(document.documentElement);
      return [
        cs.getPropertyValue("--radius-control").trim(),
        cs.getPropertyValue("--radius-panel").trim(),
      ];
    });
    expect(v).toEqual(["6px", "8px"]);
  });

  test("rounded-panel resolves to 8px, not 0", async ({ page }) => {
    const radius = await page
      .locator(".rounded-panel")
      .first()
      .evaluate((el) => getComputedStyle(el).borderTopLeftRadius);
    expect(radius).toBe("8px");
  });

  test("type-style utilities set the whole font; the harness renders the pinned Geist files", async ({
    page,
  }) => {
    const info = await page
      .locator(".text-small")
      .first()
      .evaluate((el) => {
        const cs = getComputedStyle(el);
        return {
          size: cs.fontSize,
          line: cs.lineHeight,
          weight: cs.fontWeight,
        };
      });
    expect(info).toEqual({ size: "12px", line: "16px", weight: "400" });
    const geist = await page.evaluate(() =>
      document.fonts.check("400 14px Geist"),
    );
    expect(geist).toBe(true);
  });

  test("density and theme come from the cascade", async ({ page }) => {
    const heights = await page.evaluate(() => {
      const probe = document.createElement("div");
      probe.className = "h-control";
      document.body.append(probe);
      const before = getComputedStyle(probe).height;
      document.body.setAttribute("data-density", "compact");
      const compact = getComputedStyle(probe).height;
      probe.remove();
      return [before, compact];
    });
    // h-control is only in the CSS if some component uses it; fall back to the token itself.
    if (heights[0] === "auto") {
      const t = await page.evaluate(() => {
        const cs = () =>
          getComputedStyle(document.body)
            .getPropertyValue("--control-h")
            .trim();
        const a = cs();
        document.body.setAttribute("data-density", "compact");
        return [a, cs()];
      });
      expect(t).toEqual(["32px", "28px"]);
    } else {
      expect(heights).toEqual(["32px", "28px"]);
    }
  });
});
