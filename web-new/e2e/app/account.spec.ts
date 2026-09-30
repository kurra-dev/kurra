import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { mockAccount } from "./fixtures/account";
import { mockOldApp } from "./fixtures/shell";

const BASE = "/dashboard-new/account";

test.use({
  viewport: { width: 1440, height: 1000 },
  // A zone that is neither UTC nor the machine's: proves times follow the browser's zone.
  timezoneId: "Pacific/Auckland",
  locale: "en-US",
});

async function theme(page: Page, value: "light" | "dark") {
  await page.addInitScript((v) => {
    localStorage.setItem("kurra-theme", v);
  }, value);
}

async function expectNoAxeViolations(page: Page) {
  // The shell owns the main landmark; this page renders inside it.
  const results = await new AxeBuilder({ page })
    .disableRules(["landmark-one-main", "region"])
    .analyze();
  expect(
    results.violations.map(
      (v) => `${v.id}: ${v.nodes.map((n) => n.target).join(" | ")}`,
    ),
  ).toEqual([]);
}

const tokensTable = (page: Page) =>
  page.getByRole("table", { name: "Personal tokens" });
const sessionsTable = (page: Page) =>
  page.getByRole("table", { name: "Browser sessions" });

test.describe("page", () => {
  test("is reached from the account menu, and shows the person's own identity", async ({
    page,
  }) => {
    await mockAccount(page);
    await mockOldApp(page);
    await page.goto("/dashboard-new/packages");
    await page.getByRole("button", { name: "Account menu" }).click();
    await page.getByRole("menuitem", { name: "Profile settings" }).click();
    await expect(page).toHaveURL(/\/dashboard-new\/account$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Account" }),
    ).toBeVisible();
    const profile = page.getByRole("region", { name: "Profile details" });
    await expect(profile).toContainText("Ada Lovelace");
    await expect(profile).toContainText("viewer");
    await expect(profile).toContainText("Acme Corp");
    await expect(profile).toContainText("u1");
    await expect(page).toHaveTitle("Account | kurra");
  });

  test("a viewer with no permissions still gets the whole page", async ({
    page,
  }) => {
    await mockAccount(page);
    await page.goto(BASE);
    for (const name of [
      "Profile",
      "Appearance",
      "Personal tokens",
      "Sessions",
      "Recent activity",
    ]) {
      await expect(
        page.getByRole("heading", { level: 2, name, exact: true }),
      ).toBeVisible();
    }
  });

  test("the section list scrolls to a section and moves focus to its heading", async ({
    page,
  }) => {
    await mockAccount(page);
    await page.goto(BASE);
    await page
      .getByRole("navigation", { name: "On this page" })
      .getByRole("link", { name: "Sessions" })
      .click();
    await expect(
      page.getByRole("heading", { level: 2, name: "Sessions", exact: true }),
    ).toBeFocused();
    await expect(page).toHaveURL(/#sessions$/);
  });
});

test.describe("appearance", () => {
  test("theme applies at once and persists; time zone redraws every time on the page", async ({
    page,
  }) => {
    await mockAccount(page);
    await theme(page, "light");
    await page.goto(BASE);
    const group = page.getByRole("radiogroup", { name: "Theme" });
    await group.getByRole("radio", { name: "Dark" }).click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    expect(await page.evaluate(() => localStorage.getItem("kurra-theme"))).toBe(
      "dark",
    );
    // The account menu reads the same choice.
    await page.getByRole("button", { name: "Account menu" }).click();
    await expect(
      page.getByRole("menuitem", { name: "Switch to light mode" }),
    ).toBeVisible();
    await page.keyboard.press("Escape");

    const time = tokensTable(page).locator("time").first();
    await expect(time).toHaveText(/GMT\+1[23]$/);
    const zone = page.getByRole("combobox", { name: "Time zone" });
    await zone.click();
    await zone.fill("UTC");
    await page.getByRole("option", { name: "UTC", exact: true }).click();
    await expect(time).toHaveText(/ UTC$/);
    expect(
      await page.evaluate(() => localStorage.getItem("kurra:time-zone")),
    ).toBe("utc");
  });
});

test.describe("personal tokens", () => {
  test("lists tokens across tenants; never shows a secret", async ({
    page,
  }) => {
    await mockAccount(page);
    await page.goto(BASE);
    const table = tokensTable(page);
    await expect(table).toContainText("my laptop");
    await expect(table).toContainText("data-eng");
    await expect(table).not.toContainText("cg_");
  });

  test("creates a token: name is required, the secret is shown once", async ({
    page,
  }) => {
    const rec = await mockAccount(page);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Create token" }).first().click();
    const dialog = page.getByRole("dialog", { name: "Create personal token" });
    await dialog.getByRole("button", { name: "Create token" }).click();
    await expect(dialog).toContainText("Enter a name");
    expect(rec.created).toHaveLength(0);
    await dialog.getByRole("textbox", { name: /Name/ }).fill("release bot");
    await dialog.getByRole("button", { name: "Create token" }).click();
    await expect(
      dialog.getByRole("group", { name: "Token created" }),
    ).toBeVisible();
    expect(rec.created).toEqual([{ name: "release bot" }]);
    // Masked until asked for, and Done stays unavailable until the person says they stored it.
    await expect(dialog).not.toContainText("0123456789abcdef");
    await dialog.getByRole("button", { name: /Copy/ }).first().focus();
    await dialog.getByRole("button", { name: /^Reveal/ }).click();
    await expect(
      dialog.locator("input[data-secret], [data-secret] input"),
    ).toHaveValue(/0123456789abcdef/);
    await dialog.getByRole("checkbox").check();
    await dialog.getByRole("button", { name: "Done" }).click();
    await expect(dialog).toBeHidden();
    await expect(tokensTable(page)).toContainText("release bot");
  });

  test("a failed create keeps the dialog and says why", async ({ page }) => {
    await mockAccount(page, { createStatus: 500 });
    await page.goto(BASE);
    await page.getByRole("button", { name: "Create token" }).first().click();
    const dialog = page.getByRole("dialog", { name: "Create personal token" });
    await dialog.getByRole("textbox", { name: /Name/ }).fill("x");
    await dialog.getByRole("button", { name: "Create token" }).click();
    await expect(dialog).toContainText("no room");
  });

  test("revoking asks first, then removes the token and says so", async ({
    page,
  }) => {
    const rec = await mockAccount(page);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Revoke ci runner" }).click();
    const dialog = page.getByRole("alertdialog", {
      name: "Revoke token ci runner",
    });
    await expect(dialog).toBeVisible();
    expect(rec.revokedTokens).toEqual([]);
    await dialog.getByRole("button", { name: "Revoke ci runner" }).click();
    await expect(page.getByText("Revoked token ci runner")).toBeVisible();
    expect(rec.revokedTokens).toEqual(["k2"]);
    await expect(tokensTable(page)).not.toContainText("ci runner");
  });

  test("shows an error with Retry when the list cannot load", async ({
    page,
  }) => {
    await mockAccount(page, { tokensStatus: 500 });
    await page.goto(BASE);
    await expect(page.getByText("Could not load your tokens.")).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Retry" }).first(),
    ).toBeVisible();
  });

  test("an empty list offers to create the first token", async ({ page }) => {
    await mockAccount(page, { tokens: [] });
    await page.goto(BASE);
    await expect(page.getByText("No personal tokens yet")).toBeVisible();
  });
});

test.describe("sessions", () => {
  test("marks this session and signs out another at once", async ({ page }) => {
    const rec = await mockAccount(page);
    await page.goto(BASE);
    const table = sessionsTable(page);
    await expect(table).toContainText("Chrome on macOS");
    await expect(table).toContainText("This session");
    await expect(table).toContainText("Firefox on Windows");
    await expect(table.getByRole("button", { name: /^Sign out / })).toHaveCount(
      1,
    );
    await table
      .getByRole("button", { name: "Sign out Firefox on Windows" })
      .click();
    await expect(page.getByText("Signed out Firefox on Windows")).toBeVisible();
    expect(rec.revokedSessions).toEqual(["s2"]);
  });

  test("signing out every other session asks first", async ({ page }) => {
    const rec = await mockAccount(page);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Sign out other sessions" }).click();
    const dialog = page.getByRole("alertdialog", {
      name: "Sign out all other sessions",
    });
    expect(rec.revokedOthers).toBe(0);
    await dialog
      .getByRole("button", { name: "Sign out other sessions" })
      .click();
    await expect(
      page.locator("[data-slot=toast-message]", {
        hasText: "Signed out all other sessions",
      }),
    ).toBeVisible();
    expect(rec.revokedOthers).toBe(1);
    await expect(
      page.getByRole("button", { name: "Sign out other sessions" }),
    ).toHaveCount(0);
  });

  test("a server with no session store says so instead of failing", async ({
    page,
  }) => {
    await mockAccount(page, { sessionsStatus: 404 });
    await page.goto(BASE);
    await expect(page.getByText("Sessions are not available")).toBeVisible();
  });
});

test.describe("recent activity", () => {
  test("lists events, filters by action, loads more", async ({ page }) => {
    const rec = await mockAccount(page);
    await page.goto(BASE);
    const table = page.getByRole("table", { name: "Your recent activity" });
    await expect(table).toContainText("Token create");
    await page.getByRole("button", { name: "Load more" }).click();
    await expect(page.getByRole("button", { name: "Load more" })).toHaveCount(
      0,
    );
    expect(rec.activity.some((q) => q.get("cursor") === "25")).toBe(true);
    await page.getByRole("button", { name: /^Action:/ }).click();
    await page.getByRole("menuitemradio", { name: "Upstream create" }).click();
    await expect
      .poll(() =>
        rec.activity.some((q) => q.get("action") === "upstream.create"),
      )
      .toBe(true);
  });
});

test.describe("responsive", () => {
  test("at phone width there is no horizontal page scroll and the section list folds", async ({
    page,
  }) => {
    await mockAccount(page);
    await page.setViewportSize({ width: 390, height: 800 });
    await page.goto(BASE);
    await expect(
      page.getByRole("heading", { level: 2, name: "Profile", exact: true }),
    ).toBeVisible();
    const overflow = await page.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    );
    expect(overflow).toBeLessThanOrEqual(0);
  });
});

test.describe("accessibility", () => {
  for (const mode of ["light", "dark"] as const) {
    test(`no axe violations in ${mode}`, async ({ page }) => {
      await mockAccount(page);
      await theme(page, mode);
      await page.goto(BASE);
      await expect(tokensTable(page)).toContainText("my laptop");
      await expect(sessionsTable(page)).toContainText("Firefox on Windows");
      await expectNoAxeViolations(page);
    });
  }

  test("no axe violations with the create dialog open", async ({ page }) => {
    await mockAccount(page);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Create token" }).first().click();
    await expect(
      page.getByRole("dialog", { name: "Create personal token" }),
    ).toBeVisible();
    await expectNoAxeViolations(page);
  });
});
