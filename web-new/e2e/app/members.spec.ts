import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import {
  mockMembers,
  newWorld,
  noAccessMe,
  readOnlyMe,
} from "./fixtures/members";
import { mockOldApp } from "./fixtures/shell";

const BASE = "/dashboard-new/access/users";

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

// The inspector is a non-modal complementary region at this width.
const drawerFor = (page: Page, email: string) =>
  page.getByRole("complementary", { name: new RegExp(email) });
const toast = (page: Page, text: string) =>
  page.locator('[data-slot="toast-message"]').filter({ hasText: text });
const ledger = (page: Page) =>
  page.getByRole("table", { name: "Members", exact: true });
const rowFor = (page: Page, email: string) =>
  ledger(page)
    .getByRole("row")
    .filter({ has: page.getByRole("link", { name: email, exact: true }) });

test.describe("page", () => {
  test("is reached from the Access menu and lists every member with role and activity", async ({
    page,
  }) => {
    await mockMembers(page, newWorld());
    await mockOldApp(page);
    await page.goto("/dashboard-new/packages");
    await page
      .getByRole("navigation")
      .getByRole("link", { name: /^Members/ })
      .click();
    await expect(page).toHaveURL(/\/dashboard-new\/access\/users$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Members" }),
    ).toBeVisible();
    await expect(page).toHaveTitle("Members | kurra");
    await expect(ledger(page).getByRole("row")).toHaveCount(6);
    const ada = rowFor(page, "ada@acme.test");
    await expect(ada).toContainText("You");
    await expect(ada).toContainText("admin");
    await expect(rowFor(page, "cy@acme.test")).toContainText("Never");
    await expect(
      rowFor(page, "bob@acme.test").locator('[data-slot="timestamp"]').first(),
    ).toBeVisible();
    await expect(
      page.getByRole("table", { name: "Pending invites" }),
    ).toContainText("octocat");
  });

  test("search and the role filter live in the URL and survive a reload", async ({
    page,
  }) => {
    await mockMembers(page, newWorld());
    await page.goto(BASE);
    // The first load of a cold dev server can take longer than the default.
    await expect(ledger(page).getByRole("row")).toHaveCount(6, {
      timeout: 20_000,
    });
    await page.getByRole("searchbox", { name: "Search members" }).fill("bob");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/q=bob/);
    await expect(ledger(page).getByRole("row")).toHaveCount(2);
    await page.reload();
    await expect(ledger(page).getByRole("row")).toHaveCount(2);
    await expect(
      page.getByRole("searchbox", { name: "Search members" }),
    ).toHaveValue("bob");

    await page.goto(`${BASE}?role=admin&activity=recent`);
    await expect(ledger(page).getByRole("row")).toHaveCount(3);
  });

  test("shows the first-run state when there are none", async ({ page }) => {
    await mockMembers(page, newWorld({ users: [], invites: [] }));
    await page.goto(BASE);
    await expect(page.getByText("No members yet")).toBeVisible();
  });

  test("a person without users:read sees the no-permission state", async ({
    page,
  }) => {
    await mockMembers(page, newWorld(), { me: noAccessMe });
    await page.goto(BASE);
    await expect(page.getByText("You can't view members")).toBeVisible();
    await expect(ledger(page)).toHaveCount(0);
  });

  test("a read-only viewer sees the list with every write unavailable", async ({
    page,
  }) => {
    await mockMembers(page, newWorld(), { me: readOnlyMe });
    await page.goto(BASE);
    await expect(ledger(page).getByRole("row")).toHaveCount(6);
    await expect(
      page.getByRole("button", { name: "Add member" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations in ${mode}`, async ({ page }) => {
      await theme(page, mode);
      await mockMembers(page, newWorld());
      await page.goto(BASE);
      await expect(ledger(page).getByRole("row")).toHaveCount(6);
      await expectNoAxeViolations(page);
      await page.goto(`${BASE}?member=u2`);
      await expect(drawerFor(page, "bob@acme.test")).toBeVisible();
      await expect(page.getByText("ci-deploy (member)")).toBeVisible();
      await expectNoAxeViolations(page);
      await page.goto(`${BASE}?new=email`);
      await expect(
        page.getByRole("dialog", { name: "Add a member" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });
  }
});

test.describe("inspector", () => {
  test("opens from a row, shows the role link and attributed tokens, and closes with the X", async ({
    page,
  }) => {
    await mockMembers(page, newWorld());
    await page.goto(BASE);
    await rowFor(page, "bob@acme.test")
      .getByRole("link", { name: "bob@acme.test", exact: true })
      .click();
    await expect(page).toHaveURL(/member=u2/);
    const drawer = drawerFor(page, "bob@acme.test");
    await expect(drawer).toBeVisible();
    await expect(
      drawer.getByRole("link", { name: "See what this role can do" }),
    ).toHaveAttribute("href", "/dashboard-new/access/rbac/roles?role=r-member");
    await expect(drawer.getByText("ci-deploy (member)")).toBeVisible();
    await expect(drawer.getByRole("button", { name: "Close" })).toHaveCount(1);
    await drawer.getByRole("button", { name: "Close" }).click();
    await expect(drawer).toHaveCount(0);
    await expect(page).not.toHaveURL(/member=/);
  });

  test("closes on a press outside", async ({ page }) => {
    await mockMembers(page, newWorld());
    await page.goto(`${BASE}?member=u3`);
    const drawer = drawerFor(page, "cy@acme.test");
    await expect(drawer).toBeVisible({ timeout: 15_000 });
    await drawer.getByRole("heading", { name: /cy@acme.test/ }).click();
    await expect(drawer).toBeVisible();
    await page.getByRole("heading", { level: 1, name: "Members" }).click();
    await expect(drawer).toHaveCount(0);
  });
});

test.describe("add, change role, remove", () => {
  test("invites a GitHub login and lists the pending invite", async ({
    page,
  }) => {
    const world = newWorld();
    await mockMembers(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Add member" }).first().click();
    await expect(page).toHaveURL(/new=github/);
    const dialog = page.getByRole("dialog", { name: "Add a member" });
    await dialog.getByLabel(/^GitHub login/).fill("hubot");
    await dialog.getByRole("button", { name: "Send invite" }).click();
    await expect(toast(page, "Invited hubot")).toBeVisible();
    await expect(
      page.getByRole("table", { name: "Pending invites" }),
    ).toContainText("hubot");
    expect(world.writes).toEqual([
      'POST /api/v1/tenants/t1/invites {"github_login":"hubot","role":"read_only"}',
    ]);
  });

  test("puts a duplicate invite on its field", async ({ page }) => {
    await mockMembers(
      page,
      newWorld({
        inviteError: {
          status: 409,
          code: "conflict",
          message: "this tenant already has a pending invite",
        },
      }),
    );
    await page.goto(`${BASE}?new=github`);
    const dialog = page.getByRole("dialog", { name: "Add a member" });
    await dialog.getByLabel(/^GitHub login/).fill("hubot");
    await dialog.getByRole("button", { name: "Send invite" }).click();
    await expect(
      dialog.getByText(/already has a pending invite/).first(),
    ).toBeVisible();
    await expect(dialog).toBeVisible();
  });

  test("changes a role from the inspector", async ({ page }) => {
    const world = newWorld();
    await mockMembers(page, world);
    await page.goto(`${BASE}?member=u2`);
    await drawerFor(page, "bob@acme.test")
      .getByRole("button", { name: "Change role" })
      .click();
    await expect(page).toHaveURL(/edit=u2/);
    const dialog = page.getByRole("dialog", {
      name: "Change role for bob@acme.test",
    });
    await dialog.getByRole("combobox", { name: /^Role/ }).click();
    await page.getByRole("option", { name: "auditor" }).click();
    await dialog.getByRole("button", { name: "Change role" }).click();
    await expect(toast(page, "bob@acme.test is now auditor")).toBeVisible();
    expect(world.writes).toEqual([
      'PUT /api/v1/tenants/t1/users/u2/role {"role":"auditor"}',
    ]);
  });

  test("removes a member after the email is typed, signing them out first", async ({
    page,
  }) => {
    const world = newWorld();
    await mockMembers(page, world);
    await page.goto(BASE);
    await page
      .getByRole("button", { name: "Actions for cy@acme.test" })
      .click();
    await page.getByRole("menuitem", { name: "Remove member" }).click();
    const dialog = page.getByRole("alertdialog");
    await expect(
      dialog.getByRole("button", { name: "Remove member" }),
    ).toHaveAttribute("aria-disabled", "true");
    await dialog.getByRole("textbox").fill("cy@acme.test");
    await dialog.getByRole("button", { name: "Remove member" }).click();
    await expect(toast(page, "Removed cy@acme.test")).toBeVisible();
    await expect(rowFor(page, "cy@acme.test")).toHaveCount(0);
    expect(world.writes).toEqual([
      "DELETE /api/v1/tenants/t1/users/u3/sessions",
      "DELETE /api/v1/tenants/t1/users/u3",
    ]);
  });

  test("does not offer removing your own account", async ({ page }) => {
    await mockMembers(page, newWorld());
    await page.goto(BASE);
    await page
      .getByRole("button", { name: "Actions for ada@acme.test" })
      .click();
    await expect(
      page.getByRole("menuitem", { name: "Remove member" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  test("signs a member out everywhere", async ({ page }) => {
    const world = newWorld();
    await mockMembers(page, world);
    await page.goto(BASE);
    await page
      .getByRole("button", { name: "Actions for dee@acme.test" })
      .click();
    await page.getByRole("menuitem", { name: "Sign out everywhere" }).click();
    await page
      .getByRole("alertdialog")
      .getByRole("button", { name: "Sign out" })
      .click();
    await expect(
      toast(page, "Signed dee@acme.test out everywhere"),
    ).toBeVisible();
    expect(world.writes).toEqual([
      "DELETE /api/v1/tenants/t1/users/u4/sessions",
    ]);
  });
});
