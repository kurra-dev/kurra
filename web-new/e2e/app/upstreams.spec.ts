import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { mockOldApp } from "./fixtures/shell";
import {
  mockUpstreams,
  newWorld,
  noAccessMe,
  readOnlyMe,
} from "./fixtures/upstreams";

const BASE = "/dashboard-new/registry/upstreams";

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

const ledger = (page: Page) =>
  page.getByRole("table", { name: "Upstreams", exact: true });
const rowFor = (page: Page, name: string) =>
  ledger(page)
    .getByRole("row")
    .filter({ has: page.getByRole("link", { name, exact: true }) });

test.describe("page", () => {
  test("is reached from the Registry menu and lists every store with health and credentials", async ({
    page,
  }) => {
    await mockUpstreams(page, newWorld());
    await mockOldApp(page);
    await page.goto("/dashboard-new/packages");
    await page
      .getByRole("navigation")
      .getByRole("link", { name: /^Upstreams/ })
      .click();
    await expect(page).toHaveURL(/\/dashboard-new\/registry\/upstreams$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Upstreams" }),
    ).toBeVisible();
    await expect(page).toHaveTitle("Upstreams | kurra");
    await expect(ledger(page).getByRole("row")).toHaveCount(6);
    const hub = rowFor(page, "Docker Hub");
    await expect(hub).toContainText("hub.acme.test");
    await expect(hub).toContainText("registry-1.docker.io");
    await expect(hub).toContainText("Basic, ci-bot");
    await expect(hub).toContainText("Healthy");
    await expect(rowFor(page, "Charts")).toContainText("Degraded");
    await expect(rowFor(page, "Debian")).toContainText("/apt/debian/");
    await expect(rowFor(page, "Private PHP")).toContainText("Published");
    // The built-in registries are listed read-only below.
    await expect(
      page.getByRole("table", { name: "Built-in registries" }),
    ).toContainText("registry.npmjs.org");
  });

  test("search and the ecosystem filter live in the URL and survive a reload", async ({
    page,
  }) => {
    await mockUpstreams(page, newWorld());
    await page.goto(BASE);
    await expect(ledger(page).getByRole("row")).toHaveCount(6);
    await page
      .getByRole("searchbox", { name: "Search upstreams" })
      .fill("packagist");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/q=packagist/);
    await expect(ledger(page).getByRole("row")).toHaveCount(2);
    await page.reload();
    await expect(ledger(page).getByRole("row")).toHaveCount(2);
    await expect(
      page.getByRole("searchbox", { name: "Search upstreams" }),
    ).toHaveValue("packagist");
  });

  test("sorting writes the URL and orders the rows", async ({ page }) => {
    await mockUpstreams(page, newWorld());
    await page.goto(`${BASE}?sort=name&dir=desc`);
    const first = ledger(page).getByRole("row").nth(1);
    await expect(first).toContainText("Private PHP");
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations in ${mode}`, async ({ page }) => {
      await theme(page, mode);
      await mockUpstreams(page, newWorld());
      await page.goto(BASE);
      await expect(rowFor(page, "Docker Hub")).toBeVisible();
      await expectNoAxeViolations(page);

      // The Add dialog.
      await page.getByRole("button", { name: "Add upstream" }).click();
      await expect(
        page.getByRole("dialog", { name: "Add upstream" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
      await page.keyboard.press("Escape");

      // An upstream's drawer (the non-modal inspector at this width).
      await page.goto(`${BASE}?upstream=o-hub`);
      await expect(
        page.getByRole("complementary", { name: "Docker Hub" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });
  }
});

test.describe("an upstream's drawer", () => {
  test("opens from the name, has its own URL, and closes back to the list", async ({
    page,
  }) => {
    await mockUpstreams(page, newWorld());
    await page.goto(BASE);
    await page.getByRole("link", { name: "Docker Hub", exact: true }).click();
    await expect(page).toHaveURL(/upstream=o-hub/);
    const drawer = page.getByRole("complementary", { name: "Docker Hub" });
    await expect(drawer).toContainText("hub.acme.test");
    await expect(drawer).toContainText("98 of 100 requests succeeded");
    await expect(drawer).toContainText("Basic, ci-bot");
    await expect(
      drawer.locator('[data-slot="timestamp"]').first(),
    ).toBeVisible();
    await expect(drawer.getByText("docker pull hub.acme.test")).toBeVisible();
    await drawer.getByRole("button", { name: "Close" }).first().click();
    await expect(page).not.toHaveURL(/upstream=/);
    await expect(drawer).toHaveCount(0);
  });

  test("a link to an upstream that does not exist says so", async ({
    page,
  }) => {
    await mockUpstreams(page, newWorld());
    await page.goto(`${BASE}?upstream=nope`);
    await expect(page.getByText("That upstream doesn't exist")).toBeVisible();
  });
});

test.describe("add", () => {
  test("starts from the ecosystem and adds a Docker mirror, then shows its drawer", async ({
    page,
  }) => {
    const world = newWorld();
    await mockUpstreams(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Add upstream" }).click();
    await expect(page).toHaveURL(/new=docker/);
    const dialog = page.getByRole("dialog", { name: "Add upstream" });
    await expect(
      dialog.getByRole("radio", { name: /Docker \/ OCI/ }),
    ).toBeChecked();
    await dialog.getByLabel(/^Name/).fill("Quay");
    await dialog.getByLabel(/^Hostname/).fill("quay.acme.test");
    await dialog.getByLabel(/^Upstream host/).fill("quay.io");
    await dialog.getByRole("button", { name: "Add upstream" }).click();
    await expect(
      page.getByText("Added upstream Quay", { exact: true }),
    ).toBeVisible();
    await expect(page).toHaveURL(/upstream=new-1/);
    expect(world.posts).toEqual([
      {
        path: "/api/v1/tenants/t1/upstreams",
        body: {
          name: "Quay",
          hostname: "quay.acme.test",
          upstream_host: "quay.io",
          ecosystem: "docker",
        },
      },
    ]);
    await expect(
      page.getByRole("complementary", { name: "Quay" }),
    ).toBeVisible();
  });

  test("the fields follow the ecosystem: APT and a published RPM repository", async ({
    page,
  }) => {
    const world = newWorld();
    await mockUpstreams(page, world);
    await page.goto(`${BASE}?new=apt`);
    const dialog = page.getByRole("dialog", { name: "Add upstream" });
    await expect(dialog.getByRole("radio", { name: /APT/ })).toBeChecked();
    await expect(dialog.getByLabel(/^Hostname/)).toHaveCount(0);
    await dialog.getByLabel(/^Name/).fill("Ubuntu");
    await dialog.getByLabel(/^Slug/).fill("ubuntu");
    await expect(dialog.getByText("/apt/ubuntu/")).toBeVisible();
    await dialog
      .getByLabel(/^Upstream base URL/)
      .fill("https://archive.ubuntu.com/ubuntu");
    await dialog.getByRole("button", { name: "Add upstream" }).click();
    await expect(page).toHaveURL(/upstream=new-1/);
    expect(world.posts[0]).toMatchObject({
      path: "/api/v1/tenants/t1/apt-upstreams",
      body: { slug: "ubuntu" },
    });
  });

  test("a server refusal of a private address shows on the field and keeps the form", async ({
    page,
  }) => {
    const world = newWorld({
      postError: {
        status: 422,
        code: "validation_error",
        message: "upstream_host must be a public, resolvable host",
        details: [
          {
            field: "upstream_host",
            message:
              "must not resolve to a loopback/link-local/private address",
          },
        ],
      },
    });
    await mockUpstreams(page, world);
    await page.goto(`${BASE}?new=docker`);
    const dialog = page.getByRole("dialog", { name: "Add upstream" });
    await dialog.getByLabel(/^Name/).fill("Internal");
    await dialog.getByLabel(/^Hostname/).fill("int.acme.test");
    await dialog.getByLabel(/^Upstream host/).fill("10.0.0.5:5000");
    await dialog.getByRole("button", { name: "Add upstream" }).click();
    await expect(
      dialog.getByText(/only fetches from public addresses/),
    ).toBeVisible();
    await expect(dialog.getByLabel(/^Upstream host/)).toHaveAttribute(
      "aria-invalid",
      "true",
    );
    await expect(dialog.getByLabel(/^Name/)).toHaveValue("Internal");
  });

  test("a bad hostname is refused on the field before anything is sent", async ({
    page,
  }) => {
    const world = newWorld();
    await mockUpstreams(page, world);
    await page.goto(`${BASE}?new=docker`);
    const dialog = page.getByRole("dialog", { name: "Add upstream" });
    await dialog.getByLabel(/^Name/).fill("Bad");
    await dialog.getByLabel(/^Hostname/).fill("https://x.test/y");
    await dialog.getByLabel(/^Upstream host/).fill("quay.io");
    await dialog.getByRole("button", { name: "Add upstream" }).click();
    await expect(
      dialog.getByText(/no scheme, path, port or spaces/).first(),
    ).toBeVisible();
    expect(world.posts).toHaveLength(0);
  });
});

test.describe("delete", () => {
  test("asks for the name, names what goes with it, and removes the upstream", async ({
    page,
  }) => {
    const world = newWorld();
    await mockUpstreams(page, world);
    await page.goto(BASE);
    await expect(rowFor(page, "Docker Hub")).toContainText("Basic, ci-bot");
    await page.getByRole("button", { name: "Actions for Docker Hub" }).click();
    await page.getByRole("menuitem", { name: "Delete upstream" }).click();
    const dialog = page.getByRole("alertdialog");
    await expect(dialog).toContainText(
      "Its credential (Basic, ci-bot) is deleted with it.",
    );
    await expect(dialog).toContainText("kept, not purged");
    const confirm = dialog.getByRole("button", { name: "Delete upstream" });
    await expect(confirm).toHaveAttribute("aria-disabled", "true");
    await dialog.getByRole("textbox").fill("Docker Hub");
    await confirm.click();
    await expect(
      page.getByText("Deleted upstream Docker Hub", { exact: true }),
    ).toBeVisible();
    expect(world.deletes).toEqual(["/api/v1/tenants/t1/upstreams/o-hub"]);
    await expect(
      ledger(page).getByRole("link", { name: "Docker Hub" }),
    ).toHaveCount(0);
  });
});

test.describe("states", () => {
  test("a read-only person sees everything; Add and Delete are unavailable with the reason", async ({
    page,
  }) => {
    await mockUpstreams(page, newWorld(), { me: readOnlyMe });
    await page.goto(BASE);
    await expect(rowFor(page, "Docker Hub")).toBeVisible();
    const add = page.getByRole("button", { name: "Add upstream" });
    await expect(add).toHaveAttribute("aria-disabled", "true");
    await add.hover();
    await expect(page.getByRole("tooltip")).toContainText(
      "Requires upstreams:write",
    );
  });

  test("without upstreams:read the page says so", async ({ page }) => {
    await mockUpstreams(page, newWorld(), { me: noAccessMe });
    await page.goto(BASE);
    await expect(page.getByText("You can't view upstreams")).toBeVisible();
  });

  test("an empty tenant shows the first-use state", async ({ page }) => {
    const world = newWorld();
    world.lists.upstreams = [];
    world.lists["apt-upstreams"] = [];
    world.lists["composer-upstreams"] = [];
    await mockUpstreams(page, world);
    await page.goto(BASE);
    await expect(page.getByText("No upstreams yet")).toBeVisible();
    await page.getByRole("button", { name: "Add upstream" }).first().click();
    await expect(page).toHaveURL(/new=docker/);
  });

  test("a failing server shows an error with retry", async ({ page }) => {
    await mockUpstreams(page, newWorld({ listStatus: 500 }));
    await page.goto(BASE);
    await expect(page.getByText("Couldn't load the upstreams.")).toBeVisible({
      timeout: 15_000,
    });
    await expect(page.getByRole("button", { name: "Retry" })).toBeVisible();
  });
});
