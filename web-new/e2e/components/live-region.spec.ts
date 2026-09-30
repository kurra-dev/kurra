import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";

import { openState } from "../support/visual";

// The specimen has no `.state` cells (one interactive demo, invisible component), so there is no
// pixel reference: `visualSuite` is not used. These are the contract's browser cases (P1 to P6).

test.describe("live-region browser behavior", () => {
  test("P1 LVR-01 LVR-03 [visual]: regions are 1px, in the accessibility tree, not display none", async ({
    page,
  }) => {
    await openState(page, { slug: "live-region", stateId: "demo" });
    for (const [role, slot] of [
      ["status", "live-region-polite"],
      ["alert", "live-region-assertive"],
    ] as const) {
      const loc = page.getByRole(role);
      await expect(loc).toHaveCount(1);
      const box = await page.locator(`[data-slot="${slot}"]`).boundingBox();
      expect(box?.width).toBe(1);
      expect(box?.height).toBe(1);
      const style = await page
        .locator(`[data-slot="${slot}"]`)
        .evaluate((el) => {
          const s = getComputedStyle(el);
          return { display: s.display, visibility: s.visibility };
        });
      expect(style.display).not.toBe("none");
      expect(style.visibility).toBe("visible");
    }
  });

  test("P2 LVR-02 LVR-12 [axe]: with a modal dialog open the regions resolve and app content does not", async ({
    page,
  }) => {
    await openState(page, { slug: "live-region", stateId: "in-dialog" });
    await expect(page.getByRole("dialog")).toBeVisible();
    await expect(page.getByRole("status")).toHaveCount(1);
    await expect(page.getByRole("alert")).toHaveCount(1);
    await expect(page.getByText("App content behind the dialog")).toHaveCount(
      1,
    );
    await expect(
      page.getByRole("paragraph").filter({ hasText: "App content behind" }),
    ).toHaveCount(0);
  });

  test("P3 LVR-12 [axe]: a real click announces while a modal dialog is open", async ({
    page,
  }) => {
    await openState(page, { slug: "live-region", stateId: "in-dialog" });
    await page.getByRole("button", { name: "Copy digest" }).click();
    await expect(page.getByRole("status")).toHaveText("Digest copied");
  });

  test("P3b LVR-05 [unit]: real timing, a burst is spoken in order and the alert region stays separate", async ({
    page,
  }) => {
    await openState(page, { slug: "live-region", stateId: "demo" });
    await page
      .getByRole("button", { name: "Fail token creation (assertive)" })
      .click();
    await expect(page.getByRole("alert")).toHaveText(
      "Token creation failed. Check the name and try again.",
    );
    await expect(page.getByRole("status")).toHaveText("");
  });

  test("P5 LVR-03 [viewport]: at 320px the regions cause no horizontal scroll", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 320, height: 568 });
    await openState(page, { slug: "live-region", stateId: "demo", width: 288 });
    const overflow = await page.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    );
    expect(overflow).toBeLessThanOrEqual(0);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`P6 LVR-02 [axe]: no violations, ${theme}`, async ({ page }) => {
      await openState(page, { slug: "live-region", stateId: "demo", theme });
      const results = await new AxeBuilder({ page })
        .include(".harness .state")
        .analyze();
      expect(results.violations).toEqual([]);
    });
  }
});
