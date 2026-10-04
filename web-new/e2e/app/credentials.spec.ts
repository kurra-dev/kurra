import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import {
  mockCredentials,
  newWorld,
  noAccessMe,
  readOnlyMe,
} from "./fixtures/credentials";
import { mockOldApp } from "./fixtures/shell";

const BASE = "/dashboard-new/registry/credentials";
const SECRET = "s3cr3t-Value-0123456789";
const SECRET2 = "n3w-Rotated-Value-98765";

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

/** No trace of a secret in anything the page renders. */
async function expectNoSecret(page: Page, ...secrets: string[]) {
  const html = await page.content();
  for (const s of secrets) expect(html).not.toContain(s);
  expect(await page.title()).not.toContain(secrets[0]);
  expect(page.url()).not.toContain(secrets[0]);
}

const ledger = (page: Page) =>
  page.getByRole("table", { name: "Credentials", exact: true });
const rowFor = (page: Page, name: string) =>
  ledger(page)
    .getByRole("row")
    .filter({ has: page.getByRole("link", { name, exact: true }) });

test.describe("page", () => {
  test("is reached from the Registry menu and lists every credential with the mirrors using it", async ({
    page,
  }) => {
    await mockCredentials(page, newWorld());
    await mockOldApp(page);
    await page.goto("/dashboard-new/packages");
    await page
      .getByRole("navigation")
      .getByRole("link", { name: /^Credentials/ })
      .click();
    await expect(page).toHaveURL(/\/dashboard-new\/registry\/credentials$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Credentials" }),
    ).toBeVisible();
    await expect(page).toHaveTitle("Credentials | kurra");
    await expect(ledger(page).getByRole("row")).toHaveCount(4);
    const hub = rowFor(page, "hub-login");
    await expect(hub).toContainText("Basic");
    await expect(hub).toContainText("ci-bot");
    await expect(hub).toContainText("Docker Hub");
    await expect(hub).toContainText("+1 more");
    await expect(
      hub.getByRole("link", { name: "Docker Hub", exact: true }),
    ).toHaveAttribute("href", "/dashboard-new/registry/mirrors?mirror=hub");
    await expect(rowFor(page, "cargo-key")).toContainText("Not used");
    await expect(hub.locator('[data-slot="timestamp"]').first()).toBeVisible();
  });

  test("search and the scheme filter live in the URL and survive a reload", async ({
    page,
  }) => {
    await mockCredentials(page, newWorld());
    await page.goto(BASE);
    await expect(ledger(page).getByRole("row")).toHaveCount(4);
    await page
      .getByRole("searchbox", { name: "Search credentials" })
      .fill("ghcr");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/q=ghcr/);
    await expect(ledger(page).getByRole("row")).toHaveCount(2);
    await page.reload();
    await expect(ledger(page).getByRole("row")).toHaveCount(2);
    await expect(
      page.getByRole("searchbox", { name: "Search credentials" }),
    ).toHaveValue("ghcr");

    await page.goto(`${BASE}?scheme=raw,basic&use=unused`);
    await expect(ledger(page).getByRole("row")).toHaveCount(2);
    await expect(rowFor(page, "cargo-key")).toBeVisible();
  });

  test("sorting writes the URL and orders the rows", async ({ page }) => {
    await mockCredentials(page, newWorld());
    await page.goto(`${BASE}?sort=name&dir=desc`);
    await expect(ledger(page).getByRole("row").nth(1)).toContainText(
      "hub-login",
    );
  });

  test("shows the first-run state when there are none", async ({ page }) => {
    const world = newWorld();
    world.credentials = [];
    await mockCredentials(page, world);
    await page.goto(BASE);
    await expect(page.getByText("No credentials yet")).toBeVisible();
  });

  test("a person without credentials:read sees the no-permission state", async ({
    page,
  }) => {
    await mockCredentials(page, newWorld(), { me: noAccessMe });
    await page.goto(BASE);
    await expect(page.getByText("You can't view credentials")).toBeVisible();
  });

  test("a reader sees the list but every change is unavailable with its reason", async ({
    page,
  }) => {
    await mockCredentials(page, newWorld(), { me: readOnlyMe });
    await page.goto(BASE);
    await expect(rowFor(page, "hub-login")).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Add credential" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations in ${mode}`, async ({ page }) => {
      test.slow(); // five states, each loaded and scanned
      await theme(page, mode);
      await mockCredentials(page, newWorld());
      await page.goto(BASE);
      await expect(rowFor(page, "hub-login")).toBeVisible();
      await expectNoAxeViolations(page);

      // The Add dialog.
      await page.getByRole("button", { name: "Add credential" }).click();
      await expect(
        page.getByRole("dialog", { name: "Add credential" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
      await page.keyboard.press("Escape");

      // The drawer (the non-modal inspector at this width).
      await page.goto(`${BASE}?credential=cr1`);
      await expect(
        page.getByRole("complementary", { name: "hub-login" }),
      ).toBeVisible();
      await expect(page.getByText("Extra index")).toBeVisible();
      await expectNoAxeViolations(page);

      // The Edit and Rotate dialogs.
      await page.goto(`${BASE}?edit=cr1`);
      await expect(
        page.getByRole("dialog", { name: "Edit hub-login" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
      await page.goto(`${BASE}?rotate=cr1`);
      await expect(
        page.getByRole("dialog", { name: "Rotate the secret of hub-login" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });
  }
});

test.describe("a credential's drawer", () => {
  test("opens from the name, has its own URL, and closes back to the list", async ({
    page,
  }) => {
    await mockCredentials(page, newWorld());
    await page.goto(BASE);
    await page.getByRole("link", { name: "hub-login", exact: true }).click();
    await expect(page).toHaveURL(/credential=cr1/);
    const drawer = page.getByRole("complementary", { name: "hub-login" });
    await expect(drawer).toContainText("Docker Hub pulls");
    await expect(drawer).toContainText("Write-only");
    await expect(drawer.getByRole("link", { name: "Corp npm" })).toBeVisible();
    await expect(drawer.locator("input")).toHaveCount(0);
    await drawer.getByRole("button", { name: "Close" }).first().click();
    await expect(page).not.toHaveURL(/credential=/);
    await expect(drawer).toHaveCount(0);
  });

  test("a link to a credential that does not exist says so", async ({
    page,
  }) => {
    await mockCredentials(page, newWorld());
    await page.goto(`${BASE}?credential=nope`);
    await expect(page.getByText("That credential doesn't exist")).toBeVisible();
  });
});

test.describe("add, edit and rotate", () => {
  test("adds a bearer credential, sends the secret once and leaves no trace of it", async ({
    page,
  }) => {
    const world = newWorld();
    await mockCredentials(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Add credential" }).click();
    await expect(page).toHaveURL(/new=add/);
    const dialog = page.getByRole("dialog", { name: "Add credential" });
    await dialog.getByLabel(/^Name/).fill("npm-ci");
    await dialog.getByLabel(/^Description/).fill("CI token");
    const secret = dialog.locator('input[name="secret"]');
    await expect(secret).toHaveAttribute("type", "password");
    await secret.fill(SECRET);
    await dialog.getByRole("button", { name: "Add credential" }).click();
    await expect(page.getByText("Added npm-ci", { exact: true })).toBeVisible();
    await expect(page).toHaveURL(/credential=cr-new/);
    expect(world.posts).toEqual([
      {
        path: "/api/v1/tenants/t1/upstream-credentials",
        body: {
          name: "npm-ci",
          description: "CI token",
          scheme: "bearer",
          secret: SECRET,
        },
      },
    ]);
    await expect(
      page.getByRole("complementary", { name: "npm-ci" }),
    ).toBeVisible();
    await expectNoSecret(page, SECRET);
  });

  test("Basic asks for a username, and a taken name lands on its field", async ({
    page,
  }) => {
    await mockCredentials(page, newWorld());
    await page.goto(`${BASE}?new=add`);
    const dialog = page.getByRole("dialog", { name: "Add credential" });
    await expect(dialog.getByLabel(/^Username/)).toHaveCount(0);
    await dialog.getByRole("combobox", { name: /^Scheme/ }).click();
    await page.getByRole("option", { name: "Basic" }).click();
    await dialog.getByLabel(/^Name/).fill("hub-login");
    await dialog.getByLabel(/^Username/).fill("svc");
    await dialog.locator('input[name="secret"]').fill(SECRET);
    await dialog.getByRole("button", { name: "Add credential" }).click();
    await expect(
      dialog.getByText("A credential with this name already exists.").first(),
    ).toBeVisible();
    await expect(dialog).toBeVisible();
  });

  test("edits only what changed", async ({ page }) => {
    const world = newWorld();
    await mockCredentials(page, world);
    await page.goto(`${BASE}?edit=cr2`);
    const dialog = page.getByRole("dialog", { name: "Edit ghcr-token" });
    await dialog.getByLabel(/^Name/).fill("ghcr-prod");
    await dialog.getByRole("button", { name: "Save changes" }).click();
    await expect(
      page.getByText("Saved ghcr-prod", { exact: true }),
    ).toBeVisible();
    expect(world.patches).toEqual([
      {
        path: "/api/v1/tenants/t1/upstream-credentials/cr2",
        body: { name: "ghcr-prod" },
      },
    ]);
    await expect(rowFor(page, "ghcr-prod")).toBeVisible();
  });

  test("rotates the secret: only the new value is sent, and it is gone from the page afterwards", async ({
    page,
  }) => {
    const world = newWorld();
    await mockCredentials(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Actions for hub-login" }).click();
    await page.getByRole("menuitem", { name: "Rotate secret" }).click();
    await expect(page).toHaveURL(/rotate=cr1/);
    const dialog = page.getByRole("dialog", {
      name: "Rotate the secret of hub-login",
    });
    await expect(dialog).toContainText("3 mirrors");
    await dialog.locator('input[name="secret"]').fill(SECRET2);
    await dialog.getByRole("button", { name: "Rotate secret" }).click();
    await expect(
      page.getByText("Rotated the secret of hub-login", { exact: true }),
    ).toBeVisible();
    expect(world.patches).toEqual([
      {
        path: "/api/v1/tenants/t1/upstream-credentials/cr1",
        body: { secret: SECRET2 },
      },
    ]);
    await expect(dialog).toHaveCount(0);
    await expectNoSecret(page, SECRET2);
  });
});

test.describe("delete", () => {
  test("deletes an unused credential after typing its name", async ({
    page,
  }) => {
    const world = newWorld();
    await mockCredentials(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Actions for cargo-key" }).click();
    await page.getByRole("menuitem", { name: "Delete credential" }).click();
    const dialog = page.getByRole("alertdialog");
    await expect(dialog).toContainText("No mirror uses it");
    await expect(
      dialog.getByRole("button", { name: "Delete credential" }),
    ).toHaveAttribute("aria-disabled", "true");
    await dialog.getByRole("textbox").fill("cargo-key");
    await dialog.getByRole("button", { name: "Delete credential" }).click();
    await expect(
      page.getByText("Deleted cargo-key", { exact: true }),
    ).toBeVisible();
    expect(world.deletes).toEqual(["cr3"]);
    await expect(rowFor(page, "cargo-key")).toHaveCount(0);
  });

  test("refuses a credential a mirror uses and lists the mirrors with links", async ({
    page,
  }) => {
    const world = newWorld();
    await mockCredentials(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Actions for hub-login" }).click();
    await page.getByRole("menuitem", { name: "Delete credential" }).click();
    const dialog = page.getByRole("dialog", { name: "hub-login is in use" });
    await expect(dialog).toContainText("3 mirrors use it");
    for (const [name, id] of [
      ["Docker Hub", "hub"],
      ["Corp npm", "corp"],
      ["Extra index", "extra"],
    ])
      await expect(dialog.getByRole("link", { name })).toHaveAttribute(
        "href",
        `/dashboard-new/registry/mirrors?mirror=${id}`,
      );
    await expect(dialog.getByRole("textbox")).toHaveCount(0);
    expect(world.deletes).toEqual([]);
    await dialog.getByRole("button", { name: "Close" }).first().click();
    await expect(dialog).toHaveCount(0);
  });
});
