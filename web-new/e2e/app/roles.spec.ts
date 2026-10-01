import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { mockOldApp } from "./fixtures/shell";
import { entitlementsCore } from "./fixtures/shell";
import { mockRoles, newWorld, readOnlyMe } from "./fixtures/roles";

const BASE = "/dashboard-new/access/rbac/roles";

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

const detail = (page: Page) => page.locator('[data-slot="role-detail"]');

test.describe("page", () => {
  test("is reached from the Access menu and shows system and custom roles", async ({
    page,
  }) => {
    await mockRoles(page, newWorld());
    await mockOldApp(page);
    await page.goto("/dashboard-new/packages");
    await page
      .getByRole("navigation")
      .getByRole("link", { name: /^Roles/ })
      .click();
    await expect(page).toHaveURL(/\/dashboard-new\/access\/rbac\/roles$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Roles" }),
    ).toBeVisible();
    await expect(page).toHaveTitle("Roles | kurra");
    const list = page.getByRole("listbox", { name: "Roles" });
    await expect(list.getByRole("option")).toHaveCount(7);
    await expect(
      list.getByRole("option", { name: /Deploy bot/ }),
    ).toContainText("Custom");
    await expect(list.getByRole("option", { name: /^member/ })).toContainText(
      "2 members",
    );
    // The first role is open: its permissions are grouped by resource, and it is read-only.
    await expect(
      detail(page).getByRole("heading", { name: /^admin/ }),
    ).toBeVisible();
    await expect(
      detail(page).getByRole("heading", { level: 3, name: /^Upstreams/ }),
    ).toBeVisible();
    await expect(
      detail(page).getByRole("button", { name: "Edit" }),
    ).toHaveCount(0);
    await expect(
      detail(page).getByRole("button", { name: "Duplicate" }),
    ).toBeVisible();
  });

  test("selection and search live in the URL", async ({ page }) => {
    await mockRoles(page, newWorld());
    await page.goto(BASE);
    await page.getByRole("option", { name: /Deploy bot/ }).click();
    await expect(page).toHaveURL(/role=c-bot/);
    await expect(
      detail(page).getByText("CI pushes and pulls images"),
    ).toBeVisible();
    await expect(
      detail(page).locator('[data-slot="timestamp"]').first(),
    ).toBeVisible();
    await page
      .getByRole("searchbox", { name: "Search roles and permissions" })
      .fill("governance:write");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/q=governance%3Awrite/);
    await expect(page.getByRole("option")).toHaveCount(2);
    await page.reload();
    await expect(page.getByRole("option")).toHaveCount(2);
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations in ${mode}`, async ({ page }) => {
      await theme(page, mode);
      await mockRoles(page, newWorld());
      await page.goto(`${BASE}?role=c-bot`);
      await expect(detail(page).getByText("oci_images:read")).toBeVisible();
      await expectNoAxeViolations(page);
      await page.getByRole("button", { name: "Duplicate" }).click();
      await expect(
        page.getByRole("heading", { level: 1, name: "Create custom role" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });
  }
});

test.describe("create, edit, delete", () => {
  test("creates a role from a system role's permissions, with a group select-all", async ({
    page,
  }) => {
    const world = newWorld();
    await mockRoles(page, world);
    await page.goto(`${BASE}?role=r-member`);
    await page.getByRole("button", { name: "Duplicate" }).click();
    await expect(page.getByText(/Compared with member/)).toBeVisible();
    await page.getByLabel(/^Name/).fill("Member plus");
    await page
      .getByRole("checkbox", { name: "Select every Tokens permission shown" })
      .click();
    await expect(page.getByText(/2 added/)).toBeVisible();
    await expect(page.getByText("Unsaved changes")).toBeVisible();
    await page.getByRole("button", { name: "Create role" }).click();
    await expect(
      page.getByText("Created role Member plus", { exact: true }),
    ).toBeVisible();
    expect(world.posts).toEqual([
      {
        name: "Member plus",
        permissions: [
          "artifacts:read",
          "oci_images:read",
          "tokens:read",
          "tokens:write",
          "upstreams:read",
        ],
      },
    ]);
    await expect(page).toHaveURL(/role=c-new/);
    await expect(
      detail(page).getByRole("heading", { name: /^Member plus/ }),
    ).toBeVisible();
  });

  test("a name already in use is refused before anything is sent", async ({
    page,
  }) => {
    const world = newWorld();
    await mockRoles(page, world);
    await page.goto(`${BASE}?form=new`);
    await page.getByLabel(/^Name/).fill("Admin");
    await page.getByRole("button", { name: "Create role" }).click();
    await expect(
      page.getByText(/A role with this name already exists/).first(),
    ).toBeVisible();
    expect(world.posts).toHaveLength(0);
  });

  test("edits a custom role; the guard asks before leaving unsaved changes", async ({
    page,
  }) => {
    const world = newWorld();
    await mockRoles(page, world);
    await page.goto(`${BASE}?role=c-bot`);
    await page.getByRole("button", { name: "Edit" }).click();
    await expect(
      page.getByRole("button", { name: "Save changes" }),
    ).toHaveAttribute("aria-disabled", "true");
    await page.getByRole("checkbox", { name: /upstreams:read/ }).click();
    await page.getByRole("button", { name: "Cancel" }).click();
    await expect(
      page.getByRole("alertdialog").or(page.getByRole("dialog")),
    ).toContainText("Discard changes?");
    await page.getByRole("button", { name: "Keep editing" }).click();
    await page.getByRole("button", { name: "Save changes" }).click();
    await expect(
      page.getByText("Saved role Deploy bot", { exact: true }),
    ).toBeVisible();
    expect(world.puts).toHaveLength(1);
    expect(world.puts[0]).toMatchObject({
      id: "c-bot",
      body: {
        name: "Deploy bot",
        permissions: ["artifacts:read", "oci_images:read", "upstreams:read"],
      },
    });
  });

  test("deletes a custom role after a confirmation; Cancel sends nothing", async ({
    page,
  }) => {
    const world = newWorld();
    await mockRoles(page, world);
    await page.goto(`${BASE}?role=c-spare`);
    await page.getByRole("button", { name: "More actions" }).click();
    await page.getByRole("menuitem", { name: "Delete role" }).click();
    const dialog = page.getByRole("alertdialog");
    await expect(dialog).toContainText("Delete Spare?");
    await expectNoAxeViolations(page);
    await dialog.getByRole("button", { name: "Cancel" }).click();
    expect(world.deletes).toHaveLength(0);
    await page.getByRole("button", { name: "More actions" }).click();
    await page.getByRole("menuitem", { name: "Delete role" }).click();
    await page
      .getByRole("alertdialog")
      .getByRole("button", { name: "Delete role" })
      .click();
    await expect(
      page.getByText("Deleted role Spare", { exact: true }),
    ).toBeVisible();
    expect(world.deletes).toEqual(["c-spare"]);
    await expect(page.getByRole("option", { name: /Spare/ })).toHaveCount(0);
  });
});

test.describe("states", () => {
  test("a read-only viewer sees the roles with create, duplicate and edit unavailable", async ({
    page,
  }) => {
    await mockRoles(page, newWorld(), { me: readOnlyMe });
    await page.goto(`${BASE}?role=c-bot`);
    await expect(detail(page).getByText("oci_images:read")).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Create role" }),
    ).toHaveAttribute("aria-disabled", "true");
    await expect(page.getByRole("button", { name: "Edit" })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
  });

  for (const mode of ["light", "dark"] as const) {
    test(`locked without the custom roles entitlement (${mode})`, async ({
      page,
    }) => {
      await theme(page, mode);
      await mockRoles(page, newWorld(), { entitlements: entitlementsCore });
      await page.goto(BASE);
      await expect(page.getByText("Roles aren't in your plan")).toBeVisible();
      await expect(page.getByRole("option")).toHaveCount(0);
      await expectNoAxeViolations(page);
    });
  }

  test("an error offers a retry", async ({ page }) => {
    await mockRoles(page, newWorld());
    let fail = true;
    await page.route(
      (url) => url.pathname === "/api/v1/tenants/t1/roles",
      (route) =>
        fail
          ? route.fulfill({
              status: 500,
              json: { error: { code: "internal_error", message: "boom" } },
            })
          : route.fallback(),
    );
    await page.goto(BASE);
    await expect(page.getByText(/Couldn't load roles/)).toBeVisible({
      timeout: 20_000,
    });
    fail = false;
    await page.getByRole("button", { name: "Try again" }).click();
    await expect(page.getByRole("option")).toHaveCount(7);
  });
});
