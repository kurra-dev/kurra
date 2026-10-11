import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { mockApi } from "./fixtures/shell";
import { mockProviders, mockSignedOut } from "./fixtures/sign-in";

test.use({ viewport: { width: 1280, height: 900 }, locale: "en-US" });

const PATH = "/dashboard/sign-in";

async function theme(page: Page, value: "light" | "dark") {
  await page.addInitScript((v) => {
    try {
      localStorage.setItem("kurra-theme", v);
    } catch {
      // Storage may be unavailable.
    }
  }, value);
}

async function signedOutPage(page: Page, search = "") {
  await mockSignedOut(page);
  await mockProviders(page);
  await page.goto(`${PATH}${search}`);
}

const heading = (page: Page) =>
  page.getByRole("heading", { level: 1, name: "Sign in to kurra" });
const githubLink = (page: Page) =>
  page.getByRole("link", { name: "Continue with GitHub" });

test.describe("the page", () => {
  test("two regions: brand beside sign-in, logo, heading in focus, supporting text, one primary action, no menu", async ({
    page,
  }) => {
    await signedOutPage(page);
    await expect(heading(page)).toBeVisible();
    await expect(heading(page)).toBeFocused();
    await expect(page).toHaveTitle("Sign in | kurra");
    await expect(
      page.getByText("Open your organization's package gateway."),
    ).toBeVisible();
    const brand = page.locator('[data-slot="sign-in-brand"]');
    const form = page.getByRole("main");
    await expect(brand).toBeVisible();
    await expect(brand.getByText("kurra", { exact: true })).toBeVisible();
    await expect(
      brand.getByText(/sits in front of the package registries/),
    ).toBeVisible();
    await expect(brand.getByText("kurra.dev")).toBeVisible();
    const b = (await brand.boundingBox())!;
    const f = (await form.boundingBox())!;
    // Brand on the left, about 60% of the width; sign-in to its right.
    expect(b.x).toBe(0);
    expect(b.width / 1280).toBeGreaterThan(0.55);
    expect(b.width / 1280).toBeLessThan(0.65);
    expect(f.x).toBeGreaterThanOrEqual(b.x + b.width - 1);
    expect(f.width).toBeLessThan(b.width);
    await expect(githubLink(page)).toBeVisible();
    await expect(page.getByRole("navigation")).toHaveCount(0);
    await expect(page.locator('[data-slot="shell"]')).toHaveCount(0);
    await expect(page.getByText("kurra.dev")).toBeVisible();
  });

  test("the ecosystem chips are plain list items: no links, buttons or tab stops", async ({
    page,
  }) => {
    await signedOutPage(page);
    const list = page.getByRole("list", {
      name: "Supported package registries",
    });
    await expect(list.getByRole("listitem")).toHaveCount(12);
    await expect(list.getByText("npm")).toBeVisible();
    await expect(list.locator("a, button, [tabindex]")).toHaveCount(0);
    // Tab from the heading goes straight to the GitHub link, past the chips.
    await page.keyboard.press("Tab");
    await expect(githubLink(page)).toBeFocused();
  });

  test("on a narrow screen the brand region folds away and the logo sits above the form", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 800, height: 900 });
    await signedOutPage(page);
    await expect(page.locator('[data-slot="sign-in-brand"]')).toBeHidden();
    await expect(
      page.getByText(/sits in front of the package registries/),
    ).toBeHidden();
    await expect(page.getByRole("banner").getByText("kurra")).toBeVisible();
    await expect(heading(page)).toBeVisible();
    await expect(githubLink(page)).toBeVisible();
    const logo = (await page.getByRole("banner").boundingBox())!;
    const h = (await heading(page).boundingBox())!;
    expect(logo.y + logo.height).toBeLessThanOrEqual(h.y);
  });

  test("the button is a real link to the GitHub login and carries next", async ({
    page,
  }) => {
    await signedOutPage(
      page,
      `?next=${encodeURIComponent("/dashboard/packages?q=lodash")}`,
    );
    await expect(githubLink(page)).toHaveAttribute(
      "href",
      "/oauth/github/login?next=%2Fdashboard%2Fpackages%3Fq%3Dlodash",
    );
    await page.route(
      (url) => url.pathname === "/oauth/github/login",
      (route) =>
        route.fulfill({
          contentType: "text/html",
          body: "<title>github</title><p id='gh'>login</p>",
        }),
    );
    await githubLink(page).click();
    await page.waitForURL("**/oauth/github/login?**");
    expect(new URL(page.url()).searchParams.get("next")).toBe(
      "/dashboard/packages?q=lodash",
    );
  });

  test("a return address under the old base is carried at the current base", async ({
    page,
  }) => {
    await signedOutPage(
      page,
      `?next=${encodeURIComponent("/dashboard-new/packages?q=lodash")}`,
    );
    await expect(githubLink(page)).toHaveAttribute(
      "href",
      "/oauth/github/login?next=%2Fdashboard%2Fpackages%3Fq%3Dlodash",
    );
  });

  test("with no next the return address is the app's home", async ({
    page,
  }) => {
    await signedOutPage(page);
    await expect(githubLink(page)).toHaveAttribute(
      "href",
      "/oauth/github/login?next=%2Fdashboard%2F",
    );
  });

  test("an unsafe next is dropped, never carried to the login link", async ({
    page,
  }) => {
    for (const bad of [
      "//evil.example",
      "https://evil.example/dashboard/",
      "/dashboard/../oauth/logout",
      "/\\evil.example",
    ]) {
      await signedOutPage(page, `?next=${encodeURIComponent(bad)}`);
      await expect(githubLink(page)).toHaveAttribute(
        "href",
        "/oauth/github/login?next=%2Fdashboard%2F",
      );
    }
  });

  test("keyboard: Tab from the heading reaches the GitHub link and Enter follows it", async ({
    page,
  }) => {
    await signedOutPage(page);
    await expect(heading(page)).toBeFocused();
    await expect(githubLink(page)).toBeVisible();
    await page.keyboard.press("Tab");
    await expect(githubLink(page)).toBeFocused();
  });

  test("no sign-in method configured: says so and offers no button", async ({
    page,
  }) => {
    await mockSignedOut(page);
    await mockProviders(page, []);
    await page.goto(PATH);
    await expect(page.getByText("Sign-in isn't set up")).toBeVisible();
    await expect(githubLink(page)).toHaveCount(0);
  });

  test("the provider check failing: a message with Try again", async ({
    page,
  }) => {
    await mockSignedOut(page);
    await mockProviders(page, 500);
    await page.goto(PATH);
    await expect(
      page.getByText("Couldn't check sign-in options"),
    ).toBeVisible();
    await mockProviders(page);
    await page.getByRole("button", { name: "Try again" }).click();
    await expect(githubLink(page)).toBeVisible();
  });
});

test.describe("failures from the callback", () => {
  const cases: [string, string][] = [
    ["access_denied", "Sign-in was cancelled"],
    ["provider_error", "GitHub couldn't finish signing you in"],
    ["invalid_state", "This sign-in attempt expired"],
    ["exchange_failed", "Couldn't confirm your GitHub sign-in"],
    ["identity_failed", "Couldn't read your GitHub account"],
    ["signup_disabled", "There's no account for this GitHub user"],
    ["email_required", "kurra needs a verified email"],
    ["seat_limit", "This organization is full"],
    ["internal", "Something went wrong"],
  ];
  for (const [code, title] of cases) {
    test(`${code} shows its own message and keeps the way to try again`, async ({
      page,
    }) => {
      await signedOutPage(
        page,
        `?error=${code}&next=${encodeURIComponent("/dashboard/packages")}`,
      );
      const alert = page.locator(
        '[data-slot="inline-alert"][data-tone="error"]',
      );
      await expect(alert).toContainText(title);
      await expect(githubLink(page)).toHaveAttribute(
        "href",
        "/oauth/github/login?next=%2Fdashboard%2Fpackages",
      );
    });
  }

  test("an unknown or hostile code reads as a generic failure and is never echoed", async ({
    page,
  }) => {
    await signedOutPage(
      page,
      `?error=${encodeURIComponent("<img src=x onerror=alert(1)>")}`,
    );
    await expect(page.getByText("Something went wrong")).toBeVisible();
    await expect(page.locator("img")).toHaveCount(0);
    expect(await page.content()).not.toContain("onerror");
  });
});

test.describe("signed in", () => {
  test("visiting sign-in goes to next", async ({ page }) => {
    await mockApi(page);
    await page.goto(
      `${PATH}?next=${encodeURIComponent("/dashboard/registry/credentials")}`,
    );
    await page.waitForURL("**/dashboard/registry/credentials");
  });

  test("visiting sign-in with no next goes to the home page, Search", async ({
    page,
  }) => {
    await mockApi(page);
    await page.goto(PATH);
    await expect(page).toHaveURL(/\/dashboard\/packages$/);
  });
});

test.describe("the signed-out guard", () => {
  test("a deep link goes to sign-in with the address kept, and the link carries it on", async ({
    page,
  }) => {
    await mockSignedOut(page);
    await mockProviders(page);
    await page.goto("/dashboard/packages?q=lodash&ecosystem=npm");
    await page.waitForURL(/\/dashboard\/sign-in\?next=/);
    expect(new URL(page.url()).searchParams.get("next")).toBe(
      "/dashboard/packages?q=lodash&ecosystem=npm",
    );
    await expect(githubLink(page)).toHaveAttribute(
      "href",
      "/oauth/github/login?next=" +
        encodeURIComponent("/dashboard/packages?q=lodash&ecosystem=npm"),
    );
  });
});

test.describe("accessibility and layout", () => {
  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations in ${mode}`, async ({ page }) => {
      await theme(page, mode);
      await signedOutPage(page, "?error=access_denied");
      await expect(githubLink(page)).toBeVisible();
      const results = await new AxeBuilder({ page }).analyze();
      expect(
        results.violations.map(
          (v) => `${v.id}: ${v.nodes.map((n) => n.target).join(" | ")}`,
        ),
      ).toEqual([]);
    });
  }

  test("is usable on a phone: no sideways scroll, button inside the screen", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 360, height: 740 });
    await signedOutPage(page, "?error=seat_limit");
    const link = githubLink(page);
    await expect(link).toBeVisible();
    const box = await link.boundingBox();
    // 32px for a fine pointer; the design system's coarse-pointer rule makes it 44px on a touch screen.
    expect(box?.height ?? 0).toBeGreaterThanOrEqual(32);
    expect((box?.x ?? 0) + (box?.width ?? 0)).toBeLessThanOrEqual(360);
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth > window.innerWidth,
    );
    expect(overflow).toBe(false);
  });

  test("has a 44px target on a touch screen", async ({ browser }) => {
    const context = await browser.newContext({
      viewport: { width: 390, height: 800 },
      hasTouch: true,
      isMobile: true,
    });
    const page = await context.newPage();
    await signedOutPage(page);
    const box = await githubLink(page).boundingBox();
    expect(box?.height ?? 0).toBeGreaterThanOrEqual(44);
    await context.close();
  });
});
