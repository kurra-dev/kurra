import { test, expect } from "@playwright/test";

// Runs in the "authenticated" project only (see playwright.config.ts) —
// its storageState comes from devlogin.setup.ts, so this loads
// /dashboard/ already signed in, no OAuth click-through needed.
test("dashboard renders for a signed-in session", async ({ page }) => {
  await page.goto("/dashboard/");
  await expect(page.getByText("kurra")).toBeVisible();
  await expect(page.getByRole("button", { name: /continue with github/i })).toHaveCount(0);
});
