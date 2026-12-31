import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { entitlementsCore } from "./fixtures/shell";
import { mockRoles, newWorld, readOnlyMe } from "./fixtures/roles";

const BASE = "/dashboard/access/rbac/roles";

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
    await page.goto("/dashboard/packages");
    await page
      .getByRole("navigation")
      .getByRole("link", { name: /^Roles/ })
      .click();
    await expect(page).toHaveURL(/\/dashboard\/access\/rbac\/roles$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Roles" }),
    ).toBeVisible();
    await expect(page).toHaveTitle("Roles | Kurra");
    // System and custom roles are two lists of their own, one container each.
    const list = page.locator('[data-slot="role-list"]');
    await expect(
      list.getByRole("listbox", { name: "System roles" }),
    ).toBeVisible();
    await expect(
      list.getByRole("listbox", { name: "Custom roles" }),
    ).toBeVisible();
    await expect(list.getByRole("option")).toHaveCount(7);
    await expect(
      list.getByRole("option", { name: /Deploy bot/ }),
    ).toContainText("Custom");
    // System roles show by their display names.
    await expect(
      list.getByRole("option", { name: /^Publisher/ }),
    ).toContainText("2 members");
    // The first role is open: its permissions are grouped by resource, and it is read-only.
    await expect(
      detail(page).getByRole("heading", { name: /^Admin/ }),
    ).toBeVisible();
    await expect(
      detail(page).getByRole("heading", { level: 3, name: /^Registries/ }),
    ).toBeVisible();
    await expect(
      detail(page).getByRole("button", { name: "Edit role" }),
    ).toHaveCount(0);
    await expect(
      detail(page).getByRole("button", { name: "Duplicate role" }),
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
    await page.goto(`${BASE}?role=r-publisher`);
    await page.getByRole("button", { name: "Duplicate" }).click();
    await expect(
      page.getByText(/No differences from Publisher\./),
    ).toBeVisible();
    await page.getByLabel(/^Name/).fill("Publisher plus");
    await page
      .getByRole("button", {
        name: "Select all shown permissions in Identity and access",
      })
      .click();
    await expect(
      page.getByText(/1 added compared with Publisher\./),
    ).toBeVisible();
    await expect(page.getByText("Unsaved changes")).toBeVisible();
    await page.getByRole("button", { name: "Create role" }).click();
    await expect(
      page.getByText("Role Publisher plus created", { exact: true }),
    ).toBeVisible();
    expect(world.posts).toEqual([
      {
        name: "Publisher plus",
        permissions: [
          "artifacts:read",
          "oci_images:read",
          "registries:read",
          "tokens:write",
        ],
      },
    ]);
    await expect(page).toHaveURL(/role=c-new/);
    await expect(
      detail(page).getByRole("heading", { name: /^Publisher plus/ }),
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
    await expect(page.getByText(/already has this name/).first()).toBeVisible();
    expect(world.posts).toHaveLength(0);
  });

  test("edits a custom role; the guard asks before leaving unsaved changes", async ({
    page,
  }) => {
    const world = newWorld();
    await mockRoles(page, world);
    await page.goto(`${BASE}?role=c-bot`);
    await page.getByRole("button", { name: "Edit role" }).click();
    await expect(
      page.getByRole("button", { name: "Save role" }),
    ).toHaveAttribute("aria-disabled", "true");
    await page.getByRole("checkbox", { name: /registries:read/ }).click();
    await page.getByRole("button", { name: "Cancel" }).click();
    await expect(
      page.getByRole("alertdialog").or(page.getByRole("dialog")),
    ).toContainText("Discard changes?");
    await page.getByRole("button", { name: "Keep editing" }).click();
    await page.getByRole("button", { name: "Save role" }).click();
    await expect(
      page.getByText("Role Deploy bot saved", { exact: true }),
    ).toBeVisible();
    expect(world.puts).toHaveLength(1);
    expect(world.puts[0]).toMatchObject({
      id: "c-bot",
      body: {
        name: "Deploy bot",
        permissions: ["artifacts:read", "oci_images:read", "registries:read"],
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
    await expect(
      dialog.getByRole("heading", { name: "Delete role?" }),
    ).toBeVisible();
    await expect(dialog).toContainText("deletes the role Spare");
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
      page.getByText("Role Spare deleted", { exact: true }),
    ).toBeVisible();
    expect(world.deletes).toEqual(["c-spare"]);
    await expect(page.getByRole("option", { name: /Spare/ })).toHaveCount(0);
  });
});

test.describe("counts and error mapping", () => {
  test("shows member and token counts from the server and blocks Delete with the reason", async ({
    page,
  }) => {
    const world = newWorld({
      counts: {
        publisher: { members: 2, tokens: 0 },
        "Deploy bot": { members: 0, tokens: 3 },
      },
    });
    await mockRoles(page, world);
    await page.goto(`${BASE}?role=c-bot`);
    await expect(detail(page).getByText("oci_images:read")).toBeVisible();
    await page.getByRole("button", { name: "More actions" }).click();
    const item = page.getByRole("menuitem", { name: "Delete role" });
    await expect(item).toHaveAttribute("aria-disabled", "true");
    await item.hover();
    await expect(page.getByText(/3 tokens have this role/)).toBeVisible();
    await page.keyboard.press("Escape");
    // A role nobody holds can still be deleted.
    await page.getByRole("option", { name: /Spare/ }).click();
    await page.getByRole("button", { name: "More actions" }).click();
    await expect(
      page.getByRole("menuitem", { name: "Delete role" }),
    ).not.toHaveAttribute("aria-disabled", "true");
  });

  test("a 403 permission_escalation is shown on the picker; a name 409 on the name field", async ({
    page,
  }) => {
    const world = newWorld({
      postError: {
        status: 403,
        code: "permission_escalation",
        message: "you cannot grant permissions you do not hold yourself",
        details: [{ field: "permissions", message: "tokens:write" }],
      },
    });
    await mockRoles(page, world);
    await page.goto(`${BASE}?form=new`);
    await page.getByLabel(/^Name/).fill("Release");
    await page.getByRole("checkbox", { name: /tokens:write/ }).click();
    await page.getByRole("button", { name: "Create role" }).click();
    const picker = page.locator('[data-slot="role-form-permissions"], form');
    const refusal = picker.getByText(
      "You can't grant permissions you don't have",
    );
    await expect(refusal).toBeVisible();
    // The refused key is listed in code font, from the error's details.
    await expect(refusal.locator("..").locator("code")).toHaveText(
      "tokens:write",
    );
    await expectNoAxeViolations(page);
    await page.getByRole("checkbox", { name: /tokens:write/ }).click();
    await expect(
      page.getByText("You can't grant permissions you don't have"),
    ).toHaveCount(0);

    world.postError = {
      status: 409,
      code: "conflict",
      message: "a role with this name already exists",
      details: [{ field: "name", message: "already used" }],
    };
    await page.getByRole("button", { name: "Create role" }).click();
    await expect(page.getByLabel(/^Name/)).toHaveAttribute(
      "aria-invalid",
      "true",
    );
    await expect(page.getByText(/already has this name/).first()).toBeVisible();
  });
});

test.describe("permission picker layout", () => {
  const rect = async (loc: ReturnType<Page["locator"]>) => {
    const box = await loc.boundingBox();
    if (!box) throw new Error("not rendered");
    return box;
  };

  for (const width of [1440, 900, 390]) {
    test(`the filter's search icon sits inside the field, centred, at ${width}px`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 900 });
      await mockRoles(page, newWorld());
      await page.goto(`${BASE}?form=new`);
      const input = page.getByRole("searchbox", { name: "Filter permissions" });
      const box = page.locator(
        '[data-slot="permission-picker"] [data-slot="text-input"]',
      );
      const icon = box.locator("svg").first();
      await expect(icon).toBeVisible();
      const b = await rect(box);
      const i = await rect(icon);
      const t = await rect(input);
      expect(i.x).toBeGreaterThanOrEqual(b.x + 1);
      expect(i.x + i.width).toBeLessThanOrEqual(b.x + b.width - 1);
      expect(i.y).toBeGreaterThanOrEqual(b.y + 1);
      expect(i.y + i.height).toBeLessThanOrEqual(b.y + b.height - 1);
      expect(
        Math.abs(i.y + i.height / 2 - (b.y + b.height / 2)),
      ).toBeLessThanOrEqual(1.5);
      // The typed text starts after the icon and has room to its start.
      expect(t.x).toBeGreaterThanOrEqual(i.x + i.width);
    });
  }

  test("the icon stays inside, on the start side, in a right-to-left page", async ({
    page,
  }) => {
    await mockRoles(page, newWorld());
    await page.goto(`${BASE}?form=new`);
    await page.evaluate(() => {
      document.documentElement.dir = "rtl";
    });
    const box = page.locator(
      '[data-slot="permission-picker"] [data-slot="text-input"]',
    );
    const b = await rect(box);
    const i = await rect(box.locator("svg").first());
    expect(i.x).toBeGreaterThanOrEqual(b.x + 1);
    expect(i.x + i.width).toBeLessThanOrEqual(b.x + b.width - 1);
    expect(i.x + i.width / 2).toBeGreaterThan(b.x + b.width / 2);
    expect(
      Math.abs(i.y + i.height / 2 - (b.y + b.height / 2)),
    ).toBeLessThanOrEqual(1.5);
  });

  test("groups are cards with the title on the border, two columns when wide and one when narrow", async ({
    page,
  }) => {
    await mockRoles(page, newWorld());
    await page.goto(`${BASE}?form=new`);
    const group = page.getByRole("group", {
      name: /^Registries and upstream credentials/,
    });
    await expect(group).toBeVisible();
    const g = await rect(group);
    const legend = await rect(group.locator("legend"));
    // The legend straddles the card's top edge.
    expect(legend.y).toBeLessThanOrEqual(g.y + 1);
    expect(legend.y + legend.height).toBeGreaterThanOrEqual(g.y);
    await expect(
      page.getByRole("group", { name: /^Identity and access/ }),
    ).toBeVisible();
    const rows = group.locator("li");
    const a = await rect(rows.nth(0));
    const b = await rect(rows.nth(1));
    expect(Math.abs(a.y - b.y)).toBeLessThan(2);
    expect(b.x).toBeGreaterThan(a.x + a.width / 2);
    // The group select sits on the legend line, at the end.
    const select = group.getByRole("button", { name: /^Select all/ });
    const s = await rect(select);
    expect(s.x).toBeGreaterThan(g.x + g.width / 2);
    expect(
      Math.abs(s.y + s.height / 2 - (legend.y + legend.height / 2)),
    ).toBeLessThan(2.5);

    await page.setViewportSize({ width: 390, height: 900 });
    const a2 = await rect(rows.nth(0));
    const b2 = await rect(rows.nth(1));
    expect(Math.abs(a2.x - b2.x)).toBeLessThan(2);
    expect(b2.y).toBeGreaterThan(a2.y);
  });

  test.describe("touch", () => {
    test.use({
      hasTouch: true,
      isMobile: true,
      viewport: { width: 390, height: 844 },
    });
    test("every row is at least 44px tall and nothing scrolls sideways", async ({
      page,
    }) => {
      await mockRoles(page, newWorld());
      await page.goto(`${BASE}?form=new`);
      const rows = page.locator('[data-slot="permission-picker"] li');
      const first = await rect(rows.first());
      expect(first.height).toBeGreaterThanOrEqual(44);
      const overflow = await page.evaluate(
        () =>
          document.documentElement.scrollWidth -
          document.documentElement.clientWidth,
      );
      expect(overflow).toBeLessThanOrEqual(0);
    });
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
      page.getByRole("button", { name: "Create custom role" }),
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
      await expect(
        page.getByText("Custom roles aren't in your plan"),
      ).toBeVisible();
      // The system roles still show; only creating custom roles is licensed.
      await expect(
        page.getByRole("listbox", { name: "System roles" }).getByRole("option"),
      ).not.toHaveCount(0);
      await expect(
        page.getByRole("button", { name: "Create custom role" }),
      ).toHaveCount(0);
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
