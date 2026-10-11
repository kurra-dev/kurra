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
  // The console's old address redirects to the current one, and the return address is mapped with it.
  await page.goto("/dashboard-new/packages?q=x");
  await page.waitForURL(/\/dashboard\/sign-in\?next=/);
  const next = new URL(page.url()).searchParams.get("next");
  expect(next).toBe("/dashboard/packages?q=x");
  await devLogin(ctx.request);
  await page.goto(page.url());
  await settle(page);
  await page
    .waitForURL(/\/dashboard\/packages\?q=x/, { timeout: 10_000 })
    .catch(() => {});
  console.log("after sign-in landed on", page.url());
  expect(page.url()).toContain("/dashboard/packages?q=x");
  await ctx.close();
});

test.describe("signed in", () => {
  test.beforeEach(async ({ context }) => {
    await devLogin(context.request);
  });

  test("root redirects to packages", async ({ page }) => {
    await page.goto("/dashboard/");
    await page.waitForURL(/\/dashboard\/packages/);
  });

  test("hard reload on a deep link, and asset paths", async ({ page }) => {
    const assets: { url: string; status: number; type: string }[] = [];
    page.on("response", (r) => {
      if (r.url().includes("/dashboard/assets/"))
        assets.push({
          url: r.url(),
          status: r.status(),
          type: r.headers()["content-type"] ?? "",
        });
    });
    await page.goto("/dashboard/packages?ecosystem=npm&name=lodash&q=lod");
    await settle(page);
    await page.reload();
    await settle(page);
    await expect(page.getByText("lodash").first()).toBeVisible();
    expect(page.url()).toContain("name=lodash");
    expect(assets.length).toBeGreaterThan(0);
    for (const a of assets) expect(a.status, a.url).toBe(200);
    expect(assets.some((a) => /javascript/.test(a.type))).toBe(true);
    expect(assets.some((a) => /css/.test(a.type))).toBe(true);
    // internal/api/spa.go answers a missing file under assets/ with a real 404.
    const miss = await page.request.get("/dashboard/assets/nope.js");
    expect(miss.status()).toBe(404);
  });

  test("selecting a result then Back/Forward", async ({ page }) => {
    await page.goto("/dashboard/packages?q=lodash");
    await settle(page);
    await page
      .getByRole("option", { name: /lodash/ })
      .first()
      .click()
      .catch(async () => {
        await page.getByText("lodash", { exact: true }).first().click();
      });
    await page.waitForURL(/name=lodash/);
    await page.goBack();
    await expect(page).toHaveURL(/packages\?q=lodash$/);
    await page.goForward();
    await expect(page).toHaveURL(/name=lodash/);
  });

  test("every nav link is a page of this app, and entries with no page are not links", async ({
    page,
  }) => {
    await page.goto("/dashboard/packages");
    await settle(page);
    const entries = await page
      .getByRole("navigation", { name: "Primary" })
      .getByRole("link")
      .evaluateAll((els) =>
        els.map((e) => ({
          href: e.getAttribute("href"),
          disabled: e.getAttribute("aria-disabled") === "true",
        })),
      );
    for (const { href, disabled } of entries) {
      if (disabled) {
        expect(href).toBeNull();
        continue;
      }
      expect(href, "a link").toMatch(/^\/dashboard\//);
      const res = await page.request.get(href as string);
      expect(res.status(), String(href)).toBe(200);
    }
  });

  test("sign out", async ({ page }) => {
    await page.goto("/dashboard/packages");
    await settle(page);
    await page.getByRole("button", { name: "Account menu" }).click();
    await page.getByRole("menuitem", { name: /sign out|log out/i }).click();
    await settle(page);
    console.log("after sign-out:", page.url());
    const me = await page.request.get("/api/v1/me");
    expect(me.status()).toBe(401);
    await page.goto("/dashboard/packages");
    await page.waitForURL(/\/dashboard\/sign-in/);
  });
});

test.describe("axe on real data", () => {
  test.beforeEach(async ({ context }) => {
    await devLogin(context.request);
  });
  for (const scheme of ["light", "dark"] as const) {
    for (const [id, url] of [
      ["search", "/dashboard/packages?q=a"],
      ["detail-npm", "/dashboard/packages?ecosystem=npm&name=lodash"],
      [
        "detail-docker",
        "/dashboard/packages?ecosystem=docker&name=library%2Falpine",
      ],
      [
        "detail-helm",
        "/dashboard/packages?ecosystem=helm&name=therealgambo%2Fk8s-charts%2Floki",
      ],
    ] as const) {
      test(`${id} ${scheme}`, async ({ page }) => {
        await page.emulateMedia({ colorScheme: scheme });
        await page.goto(url);
        await settle(page);
        const r = await new AxeBuilder({ page }).analyze();
        const v = r.violations.map(
          (x) => `${x.id} (${x.nodes.length}): ${x.nodes[0]?.target.join(" ")}`,
        );
        console.log(id, scheme, JSON.stringify(v));
        expect(v).toEqual([]);
      });
    }
  }
});
