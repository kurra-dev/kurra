import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import {
  mockServicePrincipals,
  newSpWorld,
  noReadMe,
  SECRET,
  spAuditorMe,
} from "./fixtures/service-principals";
import { mockOldApp } from "./fixtures/shell";

const BASE = "/dashboard-new/access/service-principals";

test.use({ viewport: { width: 1440, height: 1000 } });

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

const list = (page: Page) =>
  page.getByRole("table", { name: "Service principals", exact: true });
const rowFor = (page: Page, name: string) =>
  list(page).getByRole("row").filter({ hasText: name });
const toast = (page: Page, text: string) =>
  page.locator('[data-slot="toast-message"]').filter({ hasText: text });
const openMenu = async (page: Page, name: string, item: string | RegExp) => {
  await rowFor(page, name)
    .getByRole("button", { name: `Actions for ${name}` })
    .click();
  return page.getByRole("menuitem", { name: item });
};

test.describe("page", () => {
  test("is reached from the Access menu and lists each principal with its role and status", async ({
    page,
  }) => {
    await mockServicePrincipals(page, newSpWorld());
    await mockOldApp(page);
    await page.goto("/dashboard-new/packages");
    await page
      .getByRole("navigation", { name: "Primary" })
      .getByRole("link", { name: /^Service principals/ })
      .click();
    await expect(page).toHaveURL(
      /\/dashboard-new\/access\/service-principals$/,
    );
    await expect(
      page.getByRole("heading", { level: 1, name: "Service principals" }),
    ).toBeVisible();
    await expect(page).toHaveTitle("Service principals | kurra");
    await expect(list(page).getByRole("row")).toHaveCount(3);
    await expect(rowFor(page, "release")).toContainText("Publisher");
    await expect(rowFor(page, "release")).toContainText("Active");
    await expect(rowFor(page, "nightly")).toContainText("Turned off");
    await expect(
      list(page).getByRole("columnheader", { name: "Tokens" }),
    ).toBeVisible();
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations (${mode})`, async ({ page }) => {
      await theme(page, mode);
      await mockServicePrincipals(page, newSpWorld());
      await page.goto(BASE);
      await expect(rowFor(page, "release")).toBeVisible();
      await expectNoAxeViolations(page);
    });
  }

  test("a principal's page has no axe violations", async ({ page }) => {
    await mockServicePrincipals(page, newSpWorld());
    await page.goto(`${BASE}?principal=sp1`);
    await expect(
      page.getByRole("table", { name: "Tokens of release" }).getByText("ci"),
    ).toBeVisible();
    await expectNoAxeViolations(page);
  });
});

test.describe("gates", () => {
  test("without service_principals:read: no menu item, the no-access state, and no service principal calls", async ({
    page,
  }) => {
    const paths: string[] = [];
    page.on("request", (r) => paths.push(new URL(r.url()).pathname));
    await mockServicePrincipals(page, newSpWorld(), { me: noReadMe });
    await page.goto(BASE);
    await expect(
      page.getByRole("heading", {
        name: "You need access to view service principals",
      }),
    ).toBeVisible();
    await expect(
      page
        .getByRole("navigation", { name: "Primary" })
        .getByRole("link", { name: /^Service principals/ }),
    ).toHaveCount(0);
    expect(paths.filter((p) => p.includes("service-principals"))).toEqual([]);
  });

  test("an auditor reads the list; changing anything is unavailable with the reason", async ({
    page,
  }) => {
    await mockServicePrincipals(page, newSpWorld(), { me: spAuditorMe });
    await page.goto(BASE);
    await expect(rowFor(page, "release")).toBeVisible();
    await expect(
      page.getByRole("button", { name: /^Create service principal/ }),
    ).toHaveAttribute("aria-disabled", "true");
    const edit = await openMenu(page, "release", "Edit");
    await expect(edit).toHaveAttribute("aria-disabled", "true");
  });
});

test.describe("manage", () => {
  test("creates a principal with an allowed role and opens its page", async ({
    page,
  }) => {
    const world = newSpWorld();
    await mockServicePrincipals(page, world);
    await page.goto(BASE);
    await expect(rowFor(page, "release")).toBeVisible();
    await page
      .getByRole("button", { name: "Create service principal" })
      .click();
    const dialog = page.getByRole("dialog", {
      name: "Create service principal",
    });
    const roles = dialog.getByRole("radiogroup", { name: "Role" });
    // Publisher, reader and the registry-only custom role; never admin or a role with a tenant permission.
    await expect(roles.getByRole("radio")).toHaveCount(3);
    await expect(roles.getByRole("radio", { name: "mixed" })).toHaveCount(0);
    await dialog.getByRole("textbox", { name: /^Name/ }).fill("deploy");
    await roles.getByRole("radio", { name: "npm-only" }).click();
    await dialog
      .getByRole("button", { name: "Create service principal" })
      .click();
    await expect(toast(page, "Service principal deploy created")).toBeVisible();
    expect(world.posts).toEqual([{ name: "deploy", role: "npm-only" }]);
    await expect(
      page.getByRole("heading", { level: 1, name: "deploy" }),
    ).toBeVisible();
    await expect(page).toHaveURL(/principal=sp3/);
  });

  test("a taken name is an inline error on the name field", async ({
    page,
  }) => {
    await mockServicePrincipals(page, newSpWorld());
    await page.goto(`${BASE}?create=true`);
    const dialog = page.getByRole("dialog", {
      name: "Create service principal",
    });
    await dialog.getByRole("textbox", { name: /^Name/ }).fill("Release");
    await dialog.getByRole("radio", { name: "Reader" }).click();
    await dialog
      .getByRole("button", { name: "Create service principal" })
      .click();
    await expect(
      dialog.getByText(/Another service principal in this tenant/).first(),
    ).toBeVisible();
  });

  test("turns a principal off and on", async ({ page }) => {
    const world = newSpWorld();
    await mockServicePrincipals(page, world);
    await page.goto(BASE);
    await (await openMenu(page, "release", "Turn off")).click();
    const confirm = page.getByRole("alertdialog");
    await expect(confirm).toContainText(
      "Every token of release stops working until you turn it on again.",
    );
    await confirm.getByRole("button", { name: "Turn off" }).click();
    await expect(
      toast(page, "Service principal release turned off"),
    ).toBeVisible();
    await expect(rowFor(page, "release")).toContainText("Turned off");
    await (await openMenu(page, "release", "Turn on")).click();
    await page
      .getByRole("dialog", { name: "Turn on release?" })
      .getByRole("button", { name: "Turn on" })
      .click();
    await expect(
      toast(page, "Service principal release turned on"),
    ).toBeVisible();
    expect(world.patches).toEqual([
      { id: "sp1", body: { disabled: true } },
      { id: "sp1", body: { disabled: false } },
    ]);
  });

  test("deletes a principal after typing its name", async ({ page }) => {
    const world = newSpWorld();
    await mockServicePrincipals(page, world);
    await page.goto(BASE);
    await (await openMenu(page, "release", "Delete service principal")).click();
    const confirm = page.getByRole("alertdialog");
    await expect(confirm).toContainText(
      "Deleting release permanently revokes all of its tokens.",
    );
    await confirm.getByRole("textbox").fill("release");
    await confirm
      .getByRole("button", { name: "Delete service principal" })
      .click();
    await expect(
      toast(page, "Service principal release deleted"),
    ).toBeVisible();
    expect(world.deletes).toEqual(["sp1"]);
    await expect(rowFor(page, "release")).toHaveCount(0);
  });
});

test.describe("tokens", () => {
  test("creates a token within the role and shows the secret once", async ({
    page,
  }) => {
    const world = newSpWorld();
    await mockServicePrincipals(page, world);
    await page.goto(`${BASE}?principal=sp1`);
    await page.getByRole("button", { name: "Create token" }).first().click();
    await expect(
      page.getByRole("heading", { level: 1, name: "Create token for release" }),
    ).toBeVisible();
    await expect(
      page.getByRole("checkbox", { name: "npm:pull" }),
    ).toBeVisible();
    // In the role but not held, and held but not a registry permission: not offered.
    await expect(
      page.getByRole("checkbox", { name: "oci:publish" }),
    ).toHaveCount(0);
    await expect(
      page.getByRole("checkbox", { name: "tokens:write" }),
    ).toHaveCount(0);
    await page.getByRole("textbox", { name: /^Name/ }).fill("release pipeline");
    await page.getByRole("button", { name: "Create token" }).click();
    const dialog = page.getByRole("dialog");
    await expect(
      dialog.getByRole("group", { name: "Token created" }),
    ).toBeVisible();
    expect(world.mints).toEqual([
      {
        name: "release pipeline",
        permissions: ["npm:pull", "oci:pull"],
        registry_scope: "all",
        expires_in_days: 90,
      },
    ]);
    await expect(dialog).not.toContainText(SECRET);
    await dialog.getByRole("checkbox").check();
    await dialog.getByRole("button", { name: "Done" }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(
      page
        .getByRole("table", { name: "Tokens of release" })
        .getByText("release pipeline"),
    ).toBeVisible();
    // The facts read the server's token_count, refreshed after the mint.
    await expect(page.getByText("2 tokens", { exact: true })).toBeVisible();
    await expect(page.locator("body")).not.toContainText(SECRET);
  });

  test("a turned off principal can't get a token, and says why", async ({
    page,
  }) => {
    await mockServicePrincipals(page, newSpWorld());
    await page.goto(`${BASE}?principal=sp2`);
    await expect(
      page.getByText(
        "This service principal is turned off. None of its tokens work until it’s turned on again.",
      ),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: /^Create token/ }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  test("revokes a token after a confirmation", async ({ page }) => {
    const world = newSpWorld();
    await mockServicePrincipals(page, world);
    await page.goto(`${BASE}?principal=sp1`);
    const tokens = page.getByRole("table", { name: "Tokens of release" });
    await expect(page.getByText("1 token", { exact: true })).toBeVisible();
    await tokens.getByRole("button", { name: "Revoke token ci" }).click();
    await page
      .getByRole("alertdialog")
      .getByRole("button", { name: "Revoke token" })
      .click();
    await expect(toast(page, "Token ci revoked")).toBeVisible();
    expect(world.revokes).toEqual(["k1"]);
    await expect(page.getByText("0 tokens", { exact: true })).toBeVisible();
  });
});
