import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Locator, type Page } from "@playwright/test";

import {
  assumeRoleBucket,
  mockStorage,
  newStorageWorld,
  noBucketAccessMe,
  passingTest,
  readerMe,
  SECRET,
  staticBucket,
} from "./fixtures/storage";

const BASE = "/dashboard/registry/storage";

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

const form = (page: Page) => page.locator('form[data-variant="page"]');
const save = (f: Locator) => f.getByRole("button", { name: /^Save/ });

async function fillAssumeRole(f: Locator) {
  await f.getByLabel(/^Bucket/).fill("acme-kurra");
  await f.getByLabel(/^Region/).fill("eu-west-1");
  await f.getByLabel(/^Role ARN/).fill("arn:aws:iam::123456789012:role/kurra");
}

test.describe("page", () => {
  test("is reached from the Registry menu", async ({ page }) => {
    await mockStorage(page, newStorageWorld({ bucket: assumeRoleBucket() }));
    await page.goto("/dashboard/packages");
    await page
      .getByRole("navigation")
      .getByRole("link", { name: /^Object storage/ })
      .click();
    await expect(page).toHaveURL(/\/dashboard\/registry\/storage$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Object storage" }),
    ).toBeVisible();
    await expect(page).toHaveTitle("Object storage | Kurra");
  });

  test("says so without bucket:read", async ({ page }) => {
    await mockStorage(page, newStorageWorld(), { me: noBucketAccessMe });
    await page.goto(BASE);
    await expect(page.getByText("You can't view object storage")).toBeVisible();
  });

  for (const mode of ["light", "dark"] as const) {
    test(`has no axe violations in ${mode}`, async ({ page }) => {
      await theme(page, mode);
      await mockStorage(page, newStorageWorld({ bucket: assumeRoleBucket() }));
      await page.goto(BASE);
      await expect(form(page)).toBeVisible();
      await expect(
        page.getByRole("region", { name: "AWS policies" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
      await page.getByRole("button", { name: "Test connection" }).click();
      await expect(
        page.getByRole("region", { name: "Test connection" }),
      ).toContainText("Test link signed");
      await expectNoAxeViolations(page);
    });
  }
});

test.describe("create", () => {
  test("with no storage it says nothing can be fetched, then saves an assumed role and shows the policies", async ({
    page,
  }) => {
    const world = newStorageWorld();
    await mockStorage(page, world);
    await page.goto(BASE);
    await expect(
      page.getByText("No object storage is configured"),
    ).toBeVisible();
    await expect(
      page.getByText(/Nothing can be fetched or published until you save/),
    ).toBeVisible();
    // Nothing to test or remove yet.
    await expect(
      page.getByRole("button", { name: "Test connection" }),
    ).toHaveCount(0);

    const f = form(page);
    await fillAssumeRole(f);
    await save(f).click();
    await expect(
      page.getByText("Saved object storage", { exact: true }),
    ).toBeVisible();
    expect(world.puts).toEqual([
      {
        bucket: "acme-kurra",
        region: "eu-west-1",
        auth_mode: "assume_role",
        role_arn: "arn:aws:iam::123456789012:role/kurra",
      },
    ]);
    const policies = page.getByRole("region", { name: "AWS policies" });
    await expect(policies).toContainText("sts:AssumeRole");
    await expect(policies).toContainText("s3:ListBucket");
    await expect(
      policies.getByRole("button", { name: /Copy.*Trust policy JSON/ }),
    ).toBeVisible();
    await expect(
      policies.getByRole("button", { name: /Copy.*Bucket policy JSON/ }),
    ).toBeVisible();
    await expect(
      page.getByText(
        /This bucket has a public endpoint, so registries can use redirect delivery/,
      ),
    ).toBeVisible();
  });

  test("the signed-link age and source range switches add statements to the shown bucket policy", async ({
    page,
  }) => {
    await mockStorage(page, newStorageWorld({ bucket: assumeRoleBucket() }));
    await page.goto(BASE);
    const policies = page.getByRole("region", { name: "AWS policies" });
    const policy = policies.locator(
      '[aria-labelledby="storage-bucket-policy"]',
    );
    await expect(policy).not.toContainText("s3:signatureAge");
    await policies
      .getByRole("switch", { name: "Limit the age of a signed link" })
      .click();
    await expect(policy).toContainText('"s3:signatureAge": 600000');
    await policies
      .getByRole("switch", { name: "Limit signed links to network ranges" })
      .click();
    await policies.getByLabel(/^Network ranges/).fill("203.0.113.0/24");
    await expect(policy).toContainText("aws:SourceIp");
    await expect(policy).toContainText("203.0.113.0/24");
    await expect(policy).toContainText("KurraListBucket");
  });

  test("access keys: the secret is sent once and never echoed", async ({
    page,
  }) => {
    const world = newStorageWorld();
    await mockStorage(page, world);
    await page.goto(BASE);
    const f = form(page);
    await f.getByRole("combobox", { name: /^Authentication/ }).click();
    await page.getByRole("option", { name: "Access key" }).click();
    await f.getByLabel(/^Bucket/).fill("acme-kurra");
    await f.getByLabel(/^Region/).fill("us-east-1");
    await f.getByLabel(/^Endpoint/).fill("https://s3.example.com");
    await f.getByRole("switch", { name: /path-style/ }).click();
    await f.getByLabel(/^Access key ID/).fill("AKIAEXAMPLE");
    await f.getByLabel(/^Secret access key/).fill(SECRET);
    await save(f).click();
    await expect(
      page.getByText("Saved object storage", { exact: true }),
    ).toBeVisible();
    expect(world.puts).toEqual([
      {
        bucket: "acme-kurra",
        region: "us-east-1",
        auth_mode: "static",
        endpoint: "https://s3.example.com",
        force_path_style: true,
        access_key_id: "AKIAEXAMPLE",
        secret_access_key: SECRET,
      },
    ]);
    await expect(f.getByLabel(/^Secret access key/)).toHaveValue("");
    await expect(page.getByText(/A secret access key is saved/)).toBeVisible();
    await expect(
      page.getByRole("region", { name: "AWS policies" }),
    ).toHaveCount(0);
    const body = await page.locator("body").innerText();
    expect(body).not.toContain(SECRET);
    for (const value of await page
      .locator("input")
      .evaluateAll((els) => els.map((el) => (el as HTMLInputElement).value)))
      expect(value).not.toContain(SECRET);
  });

  test("validates before sending: bucket, region and role", async ({
    page,
  }) => {
    const world = newStorageWorld();
    await mockStorage(page, world);
    await page.goto(BASE);
    const f = form(page);
    await save(f).click();
    await expect(f.getByText("Enter a bucket name.").first()).toBeVisible();
    await expect(f.getByText("Enter a region.").first()).toBeVisible();
    await expect(f.getByLabel(/^Bucket/)).toHaveAttribute(
      "aria-invalid",
      "true",
    );
    expect(world.puts).toHaveLength(0);
  });
});

test.describe("public endpoint", () => {
  test("is explained in the words of the design", async ({ page }) => {
    await mockStorage(page, newStorageWorld());
    await page.goto(BASE);
    await expect(form(page)).toContainText(
      "The address your clients use to download directly, if it differs from the address Kurra uses. For example, an external load balancer in front of storage that runs inside your cluster.",
    );
  });

  for (const [value, message] of [
    [
      "https://storage.example.com/bucket",
      /Remove the path, query and fragment/,
    ],
    [
      "https://user:pw@storage.example.com",
      /Remove the user name and password/,
    ],
    ["ftp://storage.example.com", /Use an https address/],
  ] as const)
    test(`refuses ${value} before anything is sent`, async ({ page }) => {
      const world = newStorageWorld();
      await mockStorage(page, world);
      await page.goto(BASE);
      const f = form(page);
      await fillAssumeRole(f);
      await f.getByLabel(/^Public endpoint/).fill(value);
      await save(f).click();
      await expect(f.getByText(message)).toBeVisible();
      expect(world.puts).toHaveLength(0);
    });

  test("warns about http, and leaves the decision to the server", async ({
    page,
  }) => {
    const world = newStorageWorld();
    await mockStorage(page, world);
    await page.goto(BASE);
    const f = form(page);
    await fillAssumeRole(f);
    await f
      .getByLabel(/^Public endpoint/)
      .fill("http://storage.internal.example");
    await expect(f.getByText(/This address uses http/)).toBeVisible();
    await save(f).click();
    await expect(
      page.getByText("Saved object storage", { exact: true }),
    ).toBeVisible();
    expect(world.puts[0]).toMatchObject({
      public_endpoint: "http://storage.internal.example",
    });
  });

  test("the server's refusal is shown on the field", async ({ page }) => {
    await mockStorage(
      page,
      newStorageWorld({
        putError: {
          status: 422,
          code: "validation_error",
          message: "bucket config is invalid",
          details: [
            {
              field: "public_endpoint",
              message:
                "must use https: signed URLs sent over http can be read on the wire",
            },
          ],
        },
      }),
    );
    await page.goto(BASE);
    const f = form(page);
    await fillAssumeRole(f);
    await f.getByLabel(/^Public endpoint/).fill("http://storage.example.com");
    await save(f).click();
    await expect(
      f.getByText(
        "must use https: signed URLs sent over http can be read on the wire",
      ),
    ).toBeVisible();
  });
});

test.describe("edit", () => {
  test("changes the region, asks for the secret again, and never shows it", async ({
    page,
  }) => {
    const world = newStorageWorld({ bucket: staticBucket() });
    await mockStorage(page, world);
    await page.goto(BASE);
    const f = form(page);
    await expect(f.getByLabel(/^Bucket/)).toHaveValue("acme-kurra");
    await expect(f.getByLabel(/^Secret access key/)).toHaveValue("");
    await f.getByLabel(/^Region/).fill("eu-central-1");
    await f.getByLabel(/^Secret access key/).fill(SECRET);
    await save(f).click();
    await expect(
      page.getByText("Saved object storage", { exact: true }),
    ).toBeVisible();
    expect(world.puts).toHaveLength(1);
    expect(world.puts[0]).toMatchObject({
      bucket: "acme-kurra",
      region: "eu-central-1",
      auth_mode: "static",
      secret_access_key: SECRET,
    });
    await expect(f.getByLabel(/^Region/)).toHaveValue("eu-central-1");
    await expect(f.getByLabel(/^Secret access key/)).toHaveValue("");
    expect(await page.locator("body").innerText()).not.toContain(SECRET);
  });

  test("once the tenant has content the bucket is fixed, with the reason", async ({
    page,
  }) => {
    await mockStorage(
      page,
      newStorageWorld({ bucket: assumeRoleBucket({ has_content: true }) }),
    );
    await page.goto(BASE);
    const f = form(page);
    await expect(f.getByLabel(/^Bucket/)).toHaveAttribute("readonly", "");
    await expect(f).toContainText(
      "This tenant has stored content, so the bucket can't change. Switching to a different bucket isn't supported.",
    );
    await expect(f.getByLabel(/^Region/)).not.toHaveAttribute("readonly", "");
    await expect(
      page.getByRole("button", { name: "Remove object storage" }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  for (const message of [
    "another tenant already uses this bucket; each tenant needs a bucket of its own",
    "the bucket name can't change once this tenant has stored content; switching a tenant to a different bucket isn't supported",
  ])
    test(`shows the server's conflict unchanged: ${message.slice(0, 30)}`, async ({
      page,
    }) => {
      await mockStorage(
        page,
        newStorageWorld({
          bucket: assumeRoleBucket(),
          putError: { status: 409, code: "conflict", message },
        }),
      );
      await page.goto(BASE);
      const f = form(page);
      await f.getByLabel(/^Region/).fill("eu-west-2");
      await save(f).click();
      await expect(f.getByRole("alert")).toContainText(message);
      await expect(f.getByLabel(/^Region/)).toHaveValue("eu-west-2");
    });

  test("with only bucket:read the form is read-only and Save and Test are unavailable", async ({
    page,
  }) => {
    await mockStorage(page, newStorageWorld({ bucket: assumeRoleBucket() }), {
      me: readerMe,
    });
    await page.goto(BASE);
    const f = form(page);
    await expect(f.getByLabel(/^Bucket/)).toHaveAttribute("readonly", "");
    await expect(save(f)).toHaveAttribute("aria-disabled", "true");
    await expect(
      page.getByRole("button", { name: "Test connection" }),
    ).toHaveAttribute("aria-disabled", "true");
    await expect(
      page.getByRole("button", { name: "Remove object storage" }),
    ).toHaveCount(0);
  });

  test("says when the storage has no public endpoint to sign links for", async ({
    page,
  }) => {
    await mockStorage(
      page,
      newStorageWorld({ bucket: assumeRoleBucket({ can_presign: false }) }),
    );
    await page.goto(BASE);
    await expect(
      page.getByText(
        /This bucket has no public endpoint, so registries stream downloads through Kurra/,
      ),
    ).toBeVisible();
  });
});

test.describe("test connection", () => {
  test("shows the endpoint result and the public endpoint result, with the curl command and its expiry", async ({
    page,
  }) => {
    const world = newStorageWorld({ bucket: assumeRoleBucket() });
    await mockStorage(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Test connection" }).click();
    const panel = page.getByRole("region", { name: "Test connection" });
    await expect(panel).toContainText("Storage endpoint");
    await expect(panel).toContainText(
      "Kurra can connect to the configured storage bucket.",
    );
    await expect(panel).toContainText("Public endpoint");
    await expect(panel).toContainText("Test link signed");
    await expect(panel).toContainText(world.test.public_endpoint.message);
    await expect(panel).toContainText(world.test.public_endpoint.curl_command!);
    await expect(
      panel.getByRole("button", { name: /Copy.*curl command/ }),
    ).toBeVisible();
    await expect(panel).toContainText(/expires a few minutes after the test/);
    expect(world.tests).toBe(1);
  });

  test("shows both results when the endpoint check fails and the public check wasn't run", async ({
    page,
  }) => {
    const world = newStorageWorld({
      bucket: assumeRoleBucket(),
      test: {
        ok: false,
        reason: "access denied: the role can't list the bucket",
        can_presign: true,
        public_endpoint: {
          ...passingTest().public_endpoint,
          status: "not_checked",
          message:
            "The public endpoint wasn't checked because the bucket check failed.",
        },
      },
    });
    await mockStorage(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Test connection" }).click();
    const panel = page.getByRole("region", { name: "Test connection" });
    await expect(panel).toContainText("Kurra couldn't reach the bucket.");
    await expect(panel).toContainText(
      "access denied: the role can't list the bucket",
    );
    await expect(panel).toContainText("Not checked");
  });
});

test.describe("remove", () => {
  test("asks first, then goes back to the blank state", async ({ page }) => {
    const world = newStorageWorld({ bucket: assumeRoleBucket() });
    await mockStorage(page, world);
    await page.goto(BASE);
    await page.getByRole("button", { name: "Remove object storage" }).click();
    const dialog = page.getByRole("alertdialog");
    await expect(dialog).toContainText(
      "Kurra doesn't delete anything in the bucket.",
    );
    await dialog.getByRole("button", { name: "Remove object storage" }).click();
    await expect(
      page.getByText("Removed object storage", { exact: true }),
    ).toBeVisible();
    expect(world.deletes).toBe(1);
    await expect(
      page.getByText("No object storage is configured"),
    ).toBeVisible();
  });
});
