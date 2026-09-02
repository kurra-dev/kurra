import { test, expect } from "@playwright/test";

// Deliberately the only e2e spec today: it needs nothing but the SPA
// itself served (no live session, no OAuth app) — see
// playwright.config.ts's doc. Authenticated-screen coverage (dashboard,
// upstreams, ...) needs a real signed-in session, which needs a test
// GitHub OAuth App's client id/secret wired into CI — this codebase
// doesn't ship a login backdoor to fake that, on purpose, given the
// product's own security positioning. Add that coverage once the test
// app exists.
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
