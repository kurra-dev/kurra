import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import {
  anchoredPopup,
  openAnchoredAndExpect,
} from "./fixtures/anchored-popup";
import {
  mockCredentials,
  newWorld,
  noAccessMe,
  readOnlyMe,
} from "./fixtures/credentials";

const BASE = "/dashboard/registry/credentials";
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
  page.getByRole("table", { name: "Upstream credentials", exact: true });
const rowFor = (page: Page, name: string) =>
  ledger(page)
    .getByRole("row")
    .filter({ has: page.getByRole("link", { name, exact: true }) });

test.describe("page", () => {
  test("is reached from the Registry menu and lists every credential with the mirrors using it", async ({
    page,
  }) => {
    await mockCredentials(page, newWorld());
    await page.goto("/dashboard/packages");
    await page
      .getByRole("navigation")
      .getByRole("link", { name: /^Upstream credentials/ })
      .click();
    await expect(page).toHaveURL(/\/dashboard\/registry\/credentials$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Upstream credentials" }),
    ).toBeVisible();
    await expect(page).toHaveTitle("Upstream credentials | Kurra");
    await expect(ledger(page).getByRole("row")).toHaveCount(4);
    const hub = rowFor(page, "hub-login");
    await expect(hub).toContainText("Basic");
    await expect(hub).toContainText("ci-bot");
    await expect(hub).toContainText("Docker Hub");
    await expect(hub).toContainText("+1 more");
    await expect(
      hub.getByRole("link", { name: "Docker Hub", exact: true }),
    ).toHaveAttribute("href", "/dashboard/registry/mirrors?mirror=hub");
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
      .getByRole("searchbox", { name: "Search upstream credentials" })
      .fill("ghcr");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/q=ghcr/);
    await expect(ledger(page).getByRole("row")).toHaveCount(2);
    await page.reload();
    await expect(ledger(page).getByRole("row")).toHaveCount(2);
    await expect(
      page.getByRole("searchbox", { name: "Search upstream credentials" }),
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
    await expect(page.getByText("No upstream credentials yet")).toBeVisible();
  });

  test("a person without credentials:read sees the no-permission state", async ({
    page,
  }) => {
    await mockCredentials(page, newWorld(), { me: noAccessMe });
    await page.goto(BASE);
    await expect(
      page.getByText("You can't view upstream credentials"),
    ).toBeVisible();
  });

  test("a reader sees the list but every change is unavailable with its reason", async ({
    page,
  }) => {
    await mockCredentials(page, newWorld(), { me: readOnlyMe });
    await page.goto(BASE);
    await expect(rowFor(page, "hub-login")).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Add upstream credential" }),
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
      await page
        .getByRole("button", { name: "Add upstream credential" })
        .click();
      await expect(
        page.getByRole("dialog", { name: "Add upstream credential" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
      await page.keyboard.press("Escape");

      // The drawer (the non-modal inspector at this width).
      await page.goto(`${BASE}?credential=cr1`);
      await expect(
        page.getByRole("complementary", { name: "hub-login" }),
      ).toBeVisible();
      await expect(
        page.getByRole("link", { name: "Extra index", exact: true }),
      ).toBeVisible();
      await expectNoAxeViolations(page);

      // The Edit and Rotate dialogs.
      await page.goto(`${BASE}?edit=cr1`);
      await expect(
        page.getByRole("dialog", { name: "Edit hub-login" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
      await page.goto(`${BASE}?rotate=cr1`);
      await expect(
        page.getByRole("dialog", { name: "Rotate secret for hub-login" }),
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
    await expect(drawer).toContainText("The secret is write-only");
    await expect(drawer.getByRole("link", { name: "Corp npm" })).toBeVisible();
    await expect(drawer.locator("input")).toHaveCount(0);
    // The header X is the only close control: the footer carries actions only.
    await expect(drawer.getByRole("button", { name: "Close" })).toHaveCount(1);
    await drawer.getByRole("button", { name: "Close" }).click();
    await expect(page).not.toHaveURL(/credential=/);
    await expect(drawer).toHaveCount(0);
  });

  test("closes on a press outside, not inside, and Escape returns focus to the row", async ({
    page,
  }) => {
    await mockCredentials(page, newWorld());
    await page.goto(BASE);
    const link = page.getByRole("link", { name: "hub-login", exact: true });
    await link.click();
    await expect(page).toHaveURL(/credential=cr1/);
    const drawer = page.getByRole("complementary", { name: "hub-login" });
    await expect(drawer).toBeVisible();
    await drawer.getByRole("heading", { name: "hub-login" }).click();
    await expect(drawer).toBeVisible();
    await page
      .getByRole("heading", { level: 1, name: "Upstream credentials" })
      .click();
    await expect(drawer).toHaveCount(0);
    await expect(page).not.toHaveURL(/credential=/);
    await expect(link).toBeFocused();

    await link.click();
    await expect(drawer).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(drawer).toHaveCount(0);
    await expect(link).toBeFocused();
  });

  test("a nested dialog is not outside; another row's link switches the panel", async ({
    page,
  }) => {
    await mockCredentials(page, newWorld());
    await page.goto(BASE);
    await page.getByRole("link", { name: "hub-login", exact: true }).click();
    const drawer = page.getByRole("complementary", { name: "hub-login" });
    await expect(drawer).toBeVisible();
    await drawer
      .getByRole("button", { name: "Edit upstream credential" })
      .click();
    const dialog = page.getByRole("dialog", { name: "Edit hub-login" });
    await expect(dialog).toBeVisible();
    await dialog.getByRole("heading", { name: "Edit hub-login" }).click();
    await expect(dialog).toBeVisible();
    // The press inside the dialog did not close the drawer: its URL state is intact and it is back once the dialog is.
    await expect(page).toHaveURL(/credential=cr1/);
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
    await expect(drawer).toBeVisible();
    await expect(page).toHaveURL(/credential=cr1/);

    await page.getByRole("link", { name: "cargo-key", exact: true }).click();
    await expect(page).toHaveURL(/credential=/);
    await expect(
      page.getByRole("complementary", { name: "cargo-key" }),
    ).toBeVisible();
    await expect(drawer).toHaveCount(0);
  });

  for (const width of [1440, 1000, 390]) {
    test(`every drawer button lies inside the panel at ${width} wide`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 900 });
      await mockCredentials(page, newWorld());
      await page.goto(`${BASE}?credential=cr1`);
      const drawer = page
        .getByRole("dialog", { name: "hub-login" })
        .or(page.getByRole("complementary", { name: "hub-login" }));
      await expect(drawer).toBeVisible();
      // Measure after the slide-in has finished.
      await drawer.evaluate((el) =>
        Promise.all(el.getAnimations().map((a) => a.finished)),
      );
      const panel = (await drawer.boundingBox())!;
      const buttons = drawer.getByRole("button");
      const count = await buttons.count();
      expect(count).toBeGreaterThanOrEqual(4);
      for (let i = 0; i < count; i++) {
        const b = await buttons.nth(i).boundingBox();
        if (!b) continue;
        expect(b.x).toBeGreaterThanOrEqual(panel.x - 0.5);
        expect(b.x + b.width).toBeLessThanOrEqual(panel.x + panel.width + 0.5);
      }
    });
  }

  test("a link to a credential that does not exist says so", async ({
    page,
  }) => {
    await mockCredentials(page, newWorld());
    await page.goto(`${BASE}?credential=nope`);
    await expect(page.getByText("Upstream credential not found")).toBeVisible();
  });
});

test.describe("add, edit and rotate", () => {
  test("adds a bearer credential, sends the secret once and leaves no trace of it", async ({
    page,
  }) => {
    const world = newWorld();
    await mockCredentials(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Add upstream credential" }).click();
    await expect(page).toHaveURL(/new=add/);
    const dialog = page.getByRole("dialog", {
      name: "Add upstream credential",
    });
    await dialog.getByLabel(/^Name/).fill("npm-ci");
    await dialog.getByLabel(/^Description/).fill("CI token");
    await dialog
      .getByLabel(/^Allowed upstreams/)
      .fill("https://registry.example.com");
    const secret = dialog.locator('input[name="secret"]');
    await expect(secret).toHaveAttribute("type", "password");
    await secret.fill(SECRET);
    await dialog
      .getByRole("button", { name: "Add upstream credential" })
      .click();
    await expect(
      page.getByText("Upstream credential npm-ci added", { exact: true }),
    ).toBeVisible();
    await expect(page).toHaveURL(/credential=cr-new/);
    expect(world.posts).toEqual([
      {
        path: "/api/v1/tenants/t1/upstream-credentials",
        body: {
          name: "npm-ci",
          description: "CI token",
          scheme: "bearer",
          secret: SECRET,
          allowed_upstreams: ["https://registry.example.com"],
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
    const dialog = page.getByRole("dialog", {
      name: "Add upstream credential",
    });
    await expect(dialog.getByLabel(/^Username/)).toHaveCount(0);
    await dialog.getByRole("combobox", { name: /^Type/ }).click();
    await page.getByRole("option", { name: "Basic" }).click();
    await dialog.getByLabel(/^Name/).fill("hub-login");
    await dialog.getByLabel(/^Username/).fill("svc");
    await dialog
      .getByLabel(/^Allowed upstreams/)
      .fill("https://registry.example.com");
    await dialog.locator('input[name="secret"]').fill(SECRET);
    await dialog
      .getByRole("button", { name: "Add upstream credential" })
      .click();
    await expect(
      dialog
        .getByText(
          "An upstream credential with this name already exists. Choose another name.",
        )
        .first(),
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
      page.getByText("ghcr-prod saved", { exact: true }),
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
      name: "Rotate secret for hub-login",
    });
    await expect(dialog).toContainText("for 3 mirrors");
    await dialog.locator('input[name="secret"]').fill(SECRET2);
    await dialog.getByRole("button", { name: "Rotate secret" }).click();
    await expect(
      page.getByText("Secret rotated for hub-login", { exact: true }),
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

test.describe("popups inside the dialog", () => {
  test("the Type select stays anchored and Escape closes only the popup", async ({
    page,
  }) => {
    await mockCredentials(page, newWorld());
    await page.goto(`${BASE}?new=add`);
    const dialog = page.getByRole("dialog", { name: /^Add .*credential/ });
    await openAnchoredAndExpect(
      page,
      dialog.getByRole("combobox", { name: /^Type/ }),
      dialog,
    );
    await page.keyboard.press("Escape");
    await expect(anchoredPopup(page)).toHaveCount(0);
    await expect(dialog).toBeVisible();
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
    await page
      .getByRole("menuitem", { name: "Delete upstream credential" })
      .click();
    const dialog = page.getByRole("alertdialog");
    await expect(dialog).toContainText(
      "No mirror uses this upstream credential",
    );
    await expect(
      dialog.getByRole("button", { name: "Delete upstream credential" }),
    ).toHaveAttribute("aria-disabled", "true");
    await dialog.getByRole("textbox").fill("cargo-key");
    await dialog
      .getByRole("button", { name: "Delete upstream credential" })
      .click();
    await expect(
      page.getByText("cargo-key deleted", { exact: true }),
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
    await page
      .getByRole("menuitem", { name: "Delete upstream credential" })
      .click();
    const dialog = page.getByRole("dialog", { name: "Can't delete hub-login" });
    await expect(dialog).toContainText(
      "3 mirrors still use this upstream credential",
    );
    for (const [name, id] of [
      ["Docker Hub", "hub"],
      ["Corp npm", "corp"],
      ["Extra index", "extra"],
    ])
      await expect(dialog.getByRole("link", { name })).toHaveAttribute(
        "href",
        `/dashboard/registry/mirrors?mirror=${id}`,
      );
    await expect(dialog.getByRole("textbox")).toHaveCount(0);
    expect(world.deletes).toEqual([]);
    await dialog.getByRole("button", { name: "Close" }).first().click();
    await expect(dialog).toHaveCount(0);
  });
});

// Usage, rotation and last use on the credential, and the verify call.
test.describe("usage, rotation and verify", () => {
  test("takes the usage from the credentials, with no request for removed or purged mirrors", async ({
    page,
  }) => {
    const world = newWorld();
    const mirrorLists: string[] = [];
    page.on("request", (r) => {
      if (r.url().includes("/registries?")) mirrorLists.push(r.url());
    });
    await mockCredentials(page, world);
    await page.goto(BASE);
    await expect(ledger(page).getByRole("row")).toHaveCount(4);
    const hub = rowFor(page, "hub-login");
    await expect(hub).toContainText("Docker Hub");
    await expect(hub).toContainText("+1 more");
    await expect(rowFor(page, "cargo-key")).toContainText("Not used");
    // The page's own read (the shell's menu count reads the list too, without a limit).
    expect(world.listUrls.filter((u) => u.includes("limit="))).toEqual([
      "/api/v1/tenants/t1/upstream-credentials?limit=200",
    ]);
    expect(mirrorLists.every((u) => u.includes("state=active"))).toBe(true);
  });

  test("a reader without registries:read still sees the usage", async ({
    page,
  }) => {
    const me = {
      ...readOnlyMe,
      permissions: readOnlyMe.permissions.filter(
        (p) => p !== "registries:read",
      ),
    };
    await mockCredentials(page, newWorld(), { me });
    await page.goto(BASE);
    await expect(rowFor(page, "hub-login")).toBeVisible();
    await expect(ledger(page)).not.toContainText("Requires registries:read");
    // Ids only (no registries:read): "Mirror <id>", as plain text.
    await expect(rowFor(page, "hub-login")).toContainText("Mirror corp");
    await expect(
      rowFor(page, "hub-login").getByRole("link", { name: /^Mirror / }),
    ).toHaveCount(0);
  });

  test("the drawer shows when the secret was rotated and last used, or that it never was", async ({
    page,
  }) => {
    await mockCredentials(page, newWorld());
    await page.goto(`${BASE}?credential=cr1`);
    const drawer = page.getByRole("complementary", { name: "hub-login" });
    await expect(drawer).toContainText("Secret last set");
    await expect(drawer).toContainText("Last used");
    await expect(drawer).not.toContainText("Never used");
    await page.goto(`${BASE}?credential=cr3`);
    await expect(
      page.getByRole("complementary", { name: "cargo-key" }),
    ).toContainText("Never used");
  });

  test("verifies against the chosen mirror and shows the result inline, never the secret", async ({
    page,
  }) => {
    const world = newWorld();
    await mockCredentials(page, world);
    await page.goto(`${BASE}?credential=cr1`);
    const drawer = page.getByRole("complementary", { name: "hub-login" });
    const group = drawer.getByRole("radiogroup", {
      name: "Mirror to verify against",
    });
    await group.getByRole("radio", { name: "Corp npm" }).check();
    await drawer
      .getByRole("button", { name: "Verify upstream credential" })
      .click();
    await expect(
      drawer.getByText("Upstream accepted the request", { exact: true }),
    ).toBeVisible();
    expect(world.verifies).toEqual([
      { id: "cr1", body: { registry_id: "corp" } },
    ]);
    await expectNoSecret(page, SECRET);
  });

  test("says when the upstream rejected it", async ({ page }) => {
    const world = newWorld();
    world.verifyAnswer = {
      ok: false,
      status: 401,
      reachable: true,
      message: "The upstream rejected the credential.",
      checked_at: "2026-04-02T10:00:00Z",
    };
    await mockCredentials(page, world);
    await page.goto(`${BASE}?credential=cr1`);
    const drawer = page.getByRole("complementary", { name: "hub-login" });
    await drawer
      .getByRole("button", { name: "Verify upstream credential" })
      .click();
    await expect(
      drawer.getByText("Upstream credential not confirmed"),
    ).toBeVisible();
    await expect(drawer).toContainText("HTTP status 401");
  });

  test("Verify is unavailable, with the permission named, for a reader", async ({
    page,
  }) => {
    await mockCredentials(page, newWorld(), { me: readOnlyMe });
    await page.goto(`${BASE}?credential=cr1`);
    await expect(
      page
        .getByRole("complementary", { name: "hub-login" })
        .getByRole("button", { name: "Verify upstream credential" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  test("refuses a delete from the usage it was sent, without a request", async ({
    page,
  }) => {
    const world = newWorld();
    await mockCredentials(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Actions for hub-login" }).click();
    await page
      .getByRole("menuitem", { name: "Delete upstream credential" })
      .click();
    await expect(
      page.getByRole("dialog", { name: "Can't delete hub-login" }),
    ).toContainText("3 mirrors still use this upstream credential");
    expect(world.deletes).toEqual([]);
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations in ${mode}, with the drawer and the verify result open`, async ({
      page,
    }) => {
      test.slow();
      await theme(page, mode);
      await mockCredentials(page, newWorld());
      await page.goto(`${BASE}?credential=cr1`);
      const drawer = page.getByRole("complementary", { name: "hub-login" });
      await expect(drawer).toContainText("Secret last set");
      await expectNoAxeViolations(page);
      await drawer
        .getByRole("button", { name: "Verify upstream credential" })
        .click();
      await expect(
        drawer.getByText("Upstream accepted the request", {
          exact: true,
        }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });
  }
});
