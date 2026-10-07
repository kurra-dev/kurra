import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import {
  anchoredPopup,
  openAnchoredAndExpect,
} from "./fixtures/anchored-popup";
import {
  mockMembers,
  newWorld,
  noAccessMe,
  readOnlyMe,
  seatEntitlements,
} from "./fixtures/members";

const BASE = "/dashboard/access/users";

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
    await page.goto("/dashboard/packages");
    await page
      .getByRole("navigation")
      .getByRole("link", { name: /^Members/ })
      .click();
    await expect(page).toHaveURL(/\/dashboard\/access\/users$/);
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
      await expect(page.getByText("ci-deploy (publisher)")).toBeVisible();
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
    ).toHaveAttribute("href", "/dashboard/access/rbac/roles?role=r-publisher");
    await expect(drawer.getByText("ci-deploy (publisher)")).toBeVisible();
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
      'POST /api/v1/tenants/t1/invites {"github_login":"hubot","role":"reader"}',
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

// A newer server filters, sorts and pages the list, takes the role on create, lists sessions and revokes on removal.
test.describe("popups inside the dialog", () => {
  test("the Role select stays anchored and Escape closes only the popup", async ({
    page,
  }) => {
    await mockMembers(page, newWorld());
    await page.goto(`${BASE}?member=u2`);
    await drawerFor(page, "bob@acme.test")
      .getByRole("button", { name: "Change role" })
      .click();
    const dialog = page.getByRole("dialog", {
      name: "Change role for bob@acme.test",
    });
    await openAnchoredAndExpect(
      page,
      dialog.getByRole("combobox", { name: /^Role/ }),
      dialog,
    );
    await page.keyboard.press("Escape");
    await expect(anchoredPopup(page)).toHaveCount(0);
    await expect(dialog).toBeVisible();
  });
});

test.describe("newer server", () => {
  test("filters and searches on the server and shows the new columns", async ({
    page,
  }) => {
    const world = newWorld({ enhanced: true });
    await mockMembers(page, world, { entitlements: seatEntitlements(0, 5) });
    await page.goto(`${BASE}?role=admin&activity=recent`);
    await expect(ledger(page).getByRole("row")).toHaveCount(3, {
      timeout: 20_000,
    });
    const last = world.listQueries.at(-1) ?? "";
    expect(last).toContain("role=admin");
    expect(last).toContain("activity=active_30d");
    const ada = rowFor(page, "ada@acme.test");
    await expect(ada).toContainText("Ada Lovelace");
    await expect(ada).toContainText("Active");
    await expect(ada).toContainText("GitHub");

    await page.getByRole("searchbox", { name: "Search members" }).fill("eli");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/q=eli/);
    await expect(ledger(page).getByRole("row")).toHaveCount(2);
    expect(world.listQueries.at(-1)).toContain("q=eli");
  });

  test("pages with Showing N of M and Load more", async ({ page }) => {
    const users = Array.from({ length: 120 }, (_, i) => ({
      id: `m${i}`,
      organization_id: "o1",
      email: `p${String(i).padStart(3, "0")}@acme.test`,
      role: "publisher",
      created_at: "2026-03-01T10:00:00Z",
      status: "pending" as const,
      token_count: 0,
    }));
    await mockMembers(page, newWorld({ enhanced: true, users }));
    await page.goto(BASE);
    await expect(page.getByText("Showing 100 of 120 members")).toBeVisible({
      timeout: 20_000,
    });
    await page.getByRole("button", { name: "Load more" }).click();
    await expect(rowFor(page, "p119@acme.test").first()).toBeVisible();
    await expect(page.getByRole("button", { name: "Load more" })).toHaveCount(
      0,
    );
  });

  test("shows N of M members and makes Add unavailable at the limit", async ({
    page,
  }) => {
    await mockMembers(page, newWorld({ enhanced: true }), {
      entitlements: seatEntitlements(5, 5),
    });
    await page.goto(BASE);
    await expect(page.getByText("5 of 5 members")).toBeVisible({
      timeout: 20_000,
    });
    await expect(
      page.getByRole("button", { name: "Add member" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  test("adds by email with the role in one call", async ({ page }) => {
    const world = newWorld({ enhanced: true });
    await mockMembers(page, world, { entitlements: seatEntitlements(10, 5) });
    await page.goto(`${BASE}?new=email`);
    const dialog = page.getByRole("dialog", { name: "Add a member" });
    await dialog.getByLabel(/^Email/).fill("hubot@acme.test");
    await dialog.getByRole("button", { name: "Add member" }).click();
    await expect(toast(page, "Added hubot@acme.test")).toBeVisible();
    expect(world.writes).toEqual([
      'POST /api/v1/tenants/t1/users {"email":"hubot@acme.test","role":"reader"}',
    ]);
  });

  test("puts a duplicate email on its field", async ({ page }) => {
    await mockMembers(
      page,
      newWorld({
        enhanced: true,
        createError: {
          status: 409,
          code: "conflict",
          message: "this email is already a member of the tenant",
          details: [
            { field: "email", message: "is already a member of this tenant" },
          ],
        },
      }),
    );
    await page.goto(`${BASE}?new=email`);
    const dialog = page.getByRole("dialog", { name: "Add a member" });
    await dialog.getByLabel(/^Email/).fill("hubot@acme.test");
    await dialog.getByRole("button", { name: "Add member" }).click();
    await expect(
      dialog.getByText("Already a member of this tenant").first(),
    ).toBeVisible();
    await expect(dialog).toBeVisible();
  });

  test("lists a member's sessions and ends one", async ({ page }) => {
    const world = newWorld({ enhanced: true });
    await mockMembers(page, world);
    await page.goto(`${BASE}?member=u1`);
    const drawer = drawerFor(page, "ada@acme.test");
    await expect(drawer.getByText("Chrome on macOS")).toBeVisible({
      timeout: 20_000,
    });
    await drawer
      .getByRole("button", { name: /End session: Chrome on macOS/ })
      .click();
    await expect(toast(page, "Ended the session")).toBeVisible();
    await expect(drawer.getByText("No active sessions")).toBeVisible();
    expect(world.writes).toEqual([
      "DELETE /api/v1/tenants/t1/users/u1/sessions/s1",
    ]);
  });

  test("removes a member in one call, without the sign-out step", async ({
    page,
  }) => {
    const world = newWorld({ enhanced: true });
    await mockMembers(page, world);
    await page.goto(BASE);
    await page
      .getByRole("button", { name: "Actions for cy@acme.test" })
      .click({ timeout: 20_000 });
    await page.getByRole("menuitem", { name: "Remove member" }).click();
    const dialog = page.getByRole("alertdialog");
    await expect(dialog.getByRole("checkbox")).toHaveCount(0);
    await dialog.getByRole("textbox").fill("cy@acme.test");
    await dialog.getByRole("button", { name: "Remove member" }).click();
    await expect(toast(page, "Removed cy@acme.test")).toBeVisible();
    expect(world.writes).toEqual(["DELETE /api/v1/tenants/t1/users/u3"]);
  });

  test("shows the last-admin refusal in the role dialog", async ({ page }) => {
    await mockMembers(
      page,
      newWorld({
        enhanced: true,
        roleError: {
          status: 409,
          code: "conflict",
          message: "cannot demote the last admin",
        },
      }),
    );
    await page.goto(`${BASE}?edit=u5`);
    const dialog = page.getByRole("dialog", {
      name: "Change role for eli@acme.test",
    });
    await dialog.getByRole("combobox", { name: /^Role/ }).click();
    await page.getByRole("option", { name: "auditor" }).click();
    await dialog.getByRole("button", { name: "Change role" }).click();
    await expect(dialog.getByText(/only admin/).first()).toBeVisible();
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations in ${mode}`, async ({ page }) => {
      await theme(page, mode);
      await mockMembers(page, newWorld({ enhanced: true }), {
        entitlements: seatEntitlements(10, 7),
      });
      await page.goto(BASE);
      await expect(ledger(page).getByRole("row")).toHaveCount(6, {
        timeout: 20_000,
      });
      await expect(page.getByText("7 of 10 members")).toBeVisible();
      await expectNoAxeViolations(page);
      await page.goto(`${BASE}?member=u1`);
      await expect(drawerFor(page, "ada@acme.test")).toBeVisible();
      await expect(page.getByText("Chrome on macOS")).toBeVisible();
      await expectNoAxeViolations(page);
      await page.goto(`${BASE}?new=email`);
      await expect(
        page.getByRole("dialog", { name: "Add a member" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });
  }
});
