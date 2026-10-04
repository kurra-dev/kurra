import { expect, test } from "@playwright/test";

import AxeBuilder from "@axe-core/playwright";

import { devLogin, settle } from "./support";

// Behaviour checks of the new app against a real server: sign-in hand-off, sign-out, links, history, reload, assets.

test("unauthenticated visit goes to /dashboard/ sign-in with next and returns after sign-in", async ({
  browser,
  baseURL,
}) => {
  const ctx = await browser.newContext({ baseURL, ignoreHTTPSErrors: true });
  const page = await ctx.newPage();
  await page.goto("/dashboard-new/packages?q=x");
  await page.waitForURL(/\/dashboard\/\?next=/);
  const next = new URL(page.url()).searchParams.get("next");
  expect(next).toBe("/dashboard-new/packages?q=x");
  await devLogin(ctx.request);
  await page.goto(page.url());
  await settle(page);
  await page
    .waitForURL(/\/dashboard-new\/packages\?q=x/, { timeout: 10_000 })
    .catch(() => {});
  console.log("after sign-in landed on", page.url());
  expect(page.url()).toContain("/dashboard-new/packages?q=x");
  await ctx.close();
});

test.describe("signed in", () => {
  test.beforeEach(async ({ context }) => {
    await devLogin(context.request);
  });

  test("root redirects to packages", async ({ page }) => {
    await page.goto("/dashboard-new/");
    await page.waitForURL(/\/dashboard-new\/packages/);
  });

  test("hard reload on a deep link, and asset paths", async ({ page }) => {
    const assets: { url: string; status: number; type: string }[] = [];
    page.on("response", (r) => {
      if (r.url().includes("/dashboard-new/assets/"))
        assets.push({
          url: r.url(),
          status: r.status(),
          type: r.headers()["content-type"] ?? "",
        });
    });
    await page.goto("/dashboard-new/packages?ecosystem=npm&name=lodash&q=lod");
    await settle(page);
    await page.reload();
    await settle(page);
    await expect(page.getByText("lodash").first()).toBeVisible();
    expect(page.url()).toContain("name=lodash");
    expect(assets.length).toBeGreaterThan(0);
    for (const a of assets) expect(a.status, a.url).toBe(200);
    expect(assets.some((a) => /javascript/.test(a.type))).toBe(true);
    expect(assets.some((a) => /css/.test(a.type))).toBe(true);
    // Known, shared with /dashboard/: internal/api/spa.go falls back to index.html (200) for a missing asset.
    const miss = await page.request.get("/dashboard-new/assets/nope.js");
    console.log("missing asset ->", miss.status(), miss.headers()["content-type"]);
  });

  test("selecting a result then Back/Forward", async ({ page }) => {
    await page.goto("/dashboard-new/packages?q=lodash");
    await settle(page);
    await page.getByRole("option", { name: /lodash/ }).first().click().catch(
      async () => {
        await page.getByText("lodash", { exact: true }).first().click();
      },
    );
    await page.waitForURL(/name=lodash/);
    await page.goBack();
    await expect(page).toHaveURL(/packages\?q=lodash$/);
    await page.goForward();
    await expect(page).toHaveURL(/name=lodash/);
  });

  test("nav links to old-app pages resolve under /dashboard/", async ({
    page,
  }) => {
    await page.goto("/dashboard-new/packages");
    await settle(page);
    const hrefs = await page
      .getByRole("navigation", { name: "Primary" })
      .getByRole("link")
      .evaluateAll((els) => els.map((e) => e.getAttribute("href")));
    for (const h of hrefs) {
      if (!h || !h.startsWith("/dashboard/")) continue;
      const res = await page.request.get(h);
      expect(res.status(), h).toBe(200);
    }
    // Credentials is not ported yet: it opens the old page (Mirrors and Hosted are in the new app).
    await page.getByRole("link", { name: /^Credentials/ }).click();
    await page.waitForURL(/\/dashboard\/registry\/credentials/);
    await settle(page);
    await expect(page.locator("body")).toContainText(/credential/i);
  });

  test("sign out", async ({ page }) => {
    await page.goto("/dashboard-new/packages");
    await settle(page);
    await page.getByRole("button", { name: "Account menu" }).click();
    await page.getByRole("menuitem", { name: /sign out|log out/i }).click();
    await settle(page);
    console.log("after sign-out:", page.url());
    const me = await page.request.get("/api/v1/me");
    expect(me.status()).toBe(401);
    await page.goto("/dashboard-new/packages");
    await page.waitForURL(/\/dashboard\/(\?next=|$)/);
  });
});

test.describe("axe on real data", () => {
  test.beforeEach(async ({ context }) => {
    await devLogin(context.request);
  });
  for (const scheme of ["light", "dark"] as const) {
    for (const [id, url] of [
      ["search", "/dashboard-new/packages?q=a"],
      ["detail-npm", "/dashboard-new/packages?ecosystem=npm&name=lodash"],
      ["detail-docker", "/dashboard-new/packages?ecosystem=docker&name=library%2Falpine"],
      ["detail-helm", "/dashboard-new/packages?ecosystem=helm&name=therealgambo%2Fk8s-charts%2Floki"],
    ] as const) {
      test(`${id} ${scheme}`, async ({ page }) => {
        await page.emulateMedia({ colorScheme: scheme });
        await page.goto(url);
        await settle(page);
        const r = await new AxeBuilder({ page }).analyze();
        const v = r.violations.map((x) => `${x.id} (${x.nodes.length}): ${x.nodes[0]?.target.join(" ")}`);
        console.log(id, scheme, JSON.stringify(v));
        expect(v).toEqual([]);
      });
    }
  }
});
