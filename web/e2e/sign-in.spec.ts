import { test, expect } from "@playwright/test";

// This spec needs nothing but the SPA itself served (no live session, no
// OAuth app) — it always runs, in every project (see
// playwright.config.ts's testIgnore on the "chromium" project).
// Authenticated-screen coverage (dashboard, upstreams, ...) lives under
// e2e/devlogin/ instead, gated behind KURRA_E2E_DEVLOGIN — see
// playwright.config.ts's doc and internal/devlogin's package doc for why
// that's a separate, explicitly opt-in build/runtime path rather than
// something this default spec exercises.
test.describe("sign-in", () => {
  test("renders the real GitHub OAuth entry point", async ({ page }) => {
    await page.goto("/dashboard/");
    await expect(page.getByText("kurra")).toBeVisible();
    await expect(
      page.getByRole("button", { name: /continue with github/i }),
    ).toBeVisible();
  });

  test("clicking Continue with GitHub navigates to the real login route", async ({
    page,
  }) => {
    await page.goto("/dashboard/");
    const [request] = await Promise.all([
      page.waitForRequest((r) => r.url().includes("/oauth/github/login")),
      page.getByRole("button", { name: /continue with github/i }).click(),
    ]);
    expect(request.url()).toContain("/oauth/github/login");
  });
});
