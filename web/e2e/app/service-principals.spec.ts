import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Locator, type Page } from "@playwright/test";

import {
  mockServicePrincipals,
  newSpWorld,
  noReadMe,
  SECRET,
  spAuditorMe,
  type SpToken,
  type SpWorld,
} from "./fixtures/service-principals";

const BASE = "/dashboard/access/service-principals";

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
    await page.goto("/dashboard/packages");
    await page
      .getByRole("navigation", { name: "Primary" })
      .getByRole("link", { name: /^Service principals/ })
      .click();
    await expect(page).toHaveURL(/\/dashboard\/access\/service-principals$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Service principals" }),
    ).toBeVisible();
    await expect(page).toHaveTitle("Service principals | Kurra");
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
    // API calls only: the dev server also serves the screen's own modules under paths that name it.
    expect(
      paths.filter(
        (p) => p.startsWith("/api/") && p.includes("service-principals"),
      ),
    ).toEqual([]);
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

const box = async (loc: Locator) => {
  const b = await loc.boundingBox();
  if (!b) throw new Error("not rendered");
  return b;
};

const registryRow = (
  id: string,
  display_name: string,
  kind: "mirror" | "hosted",
) => ({
  id,
  tenant_id: "t1",
  display_name,
  ecosystem: "npm",
  kind,
  addressing: "path",
  slug: id,
  settings: {},
  retention_days: 30,
  state: "active",
  created_at: "2026-09-01T10:00:00Z",
  updated_at: "2026-09-01T10:00:00Z",
});

test.describe("detail layout", () => {
  const scoped = (id: string, name: string): SpToken => ({
    id,
    tenant_id: "t1",
    name,
    role: "publisher",
    created_at: "2026-10-06T21:01:14Z",
    scope: {
      permissions: ["npm:pull", "npm:publish"],
      registry_scope: "selected",
      registry_ids: ["reg-a", "reg-h", "reg-gone"],
    },
  });

  async function open(page: Page, world: SpWorld, id = "sp1") {
    await mockServicePrincipals(page, world);
    await page.route(
      (url) => url.pathname === "/api/v1/tenants/t1/registries",
      (route) => {
        const kind = new URL(route.request().url()).searchParams.get("kind");
        return route.fulfill({
          json: {
            data:
              kind === "mirror"
                ? [registryRow("reg-a", "npm main", "mirror")]
                : [registryRow("reg-h", "npm hosted", "hosted")],
            meta: { has_more: false },
          },
        });
      },
    );
    await page.goto(`${BASE}?principal=${id}`);
    await expect(
      page.getByRole("heading", { level: 1, name: world.principals[0]!.name }),
    ).toBeVisible();
  }

  test("the status pill is as wide as its text, beside the title", async ({
    page,
  }) => {
    await open(page, newSpWorld());
    const pill = page
      .locator('[data-slot="page-header"] [data-slot="badge"]')
      .first();
    await expect(pill).toHaveText("Active");
    const text = await box(pill.locator("xpath=."));
    expect(text.width).toBeLessThan(120);
    const title = await box(page.getByRole("heading", { level: 1 }));
    expect(text.x).toBeGreaterThan(title.x);
  });

  for (const tokens of [0, 4]) {
    test(`Edit and the menu sit at the header's right and Create token in the Tokens heading, with ${tokens} tokens`, async ({
      page,
    }) => {
      const world = newSpWorld();
      world.tokens.sp1 = Array.from({ length: tokens }, (_, i) =>
        scoped(`k${i}`, `tok${i}`),
      );
      await open(page, world);
      const header = page.locator('[data-slot="page-header"]');
      const h = await box(header);
      const edit = await box(header.getByRole("button", { name: "Edit" }));
      const more = await box(
        header.getByRole("button", { name: /^More actions|^Actions/ }),
      );
      expect(edit.x).toBeGreaterThan(h.x + h.width / 2);
      expect(more.x).toBeGreaterThan(h.x + h.width / 2);
      await expect(
        header.getByRole("button", { name: /^Create token/ }),
      ).toHaveCount(0);
      const section = page.locator('[data-slot="account-section-header"]');
      const s = await box(section);
      const create = await box(
        section.getByRole("button", { name: /^Create token/ }),
      );
      expect(create.x).toBeGreaterThan(s.x + s.width / 2);
      expect(create.y).toBeGreaterThanOrEqual(s.y);
      expect(create.y + create.height).toBeLessThanOrEqual(s.y + s.height + 1);
      // The same place whether or not there are tokens.
      expect(Math.round(create.x + create.width)).toBe(
        Math.round(s.x + s.width),
      );
    });
  }

  test("permission keys are one pill each, and registries and the role link to their pages", async ({
    page,
  }) => {
    const world = newSpWorld();
    world.tokens.sp1 = [scoped("k1", "ci")];
    await open(page, world);
    await expect(page.getByRole("link", { name: "Publisher" })).toHaveAttribute(
      "href",
      "/dashboard/access/rbac/roles?role=r-publisher",
    );
    const tokens = page.getByRole("table", { name: "Tokens of release" });
    await tokens.getByRole("button", { name: "Show details for ci" }).click();
    await expect(
      tokens.getByRole("link", { name: "npm main" }),
    ).toHaveAttribute("href", "/dashboard/registry/mirrors?mirror=reg-a");
    await expect(
      tokens.getByRole("link", { name: "npm hosted" }),
    ).toHaveAttribute("href", "/dashboard/registry/hosted?registry=reg-h");
    await expect(tokens.getByRole("link", { name: "reg-gone" })).toHaveCount(0);
    const pills = tokens.locator(
      '[data-slot="permission-pills"] [data-slot="badge"]',
    );
    await expect(pills).toHaveText(["npm:pull", "npm:publish"]);
    await expect(
      tokens.getByRole("list", { name: "Pull packages" }),
    ).toBeVisible();
    // The created time doesn't truncate at 1440.
    const created = tokens.locator("time").first();
    const fits = await created.evaluate(
      (el) => el.scrollWidth <= el.clientWidth,
    );
    expect(fits).toBe(true);
  });

  for (const mode of ["light", "dark"] as const) {
    test(`an expanded token has no axe violations (${mode})`, async ({
      page,
    }) => {
      await theme(page, mode);
      const world = newSpWorld();
      world.tokens.sp1 = [scoped("k1", "ci")];
      await open(page, world);
      await page
        .getByRole("table", { name: "Tokens of release" })
        .getByRole("button", { name: "Show details for ci" })
        .click();
      await expect(
        page.locator('[data-slot="permission-pills"]').first(),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });
  }
});
