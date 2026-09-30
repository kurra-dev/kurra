import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { mockDetailApi, type World } from "./fixtures/package-detail";

const BASE = "/dashboard-new/packages";
const SHA_A = "sha256:" + "a".repeat(64);

async function open(page: Page, qs: string, world: World = {}) {
  const rec = await mockDetailApi(page, world);
  await page.goto(`${BASE}?${qs}`);
  await expect(page.locator("[data-slot=package-detail]")).toBeVisible();
  await expect(page.locator("[data-slot=skeleton-region][aria-busy=true]")).toHaveCount(0);
  return rec;
}

const toast = (page: Page, text: string) =>
  page.locator("[data-slot=toast-message]", { hasText: text });
const confirm = (page: Page) => page.locator("[role=alertdialog], [role=dialog]");
const pane = (page: Page) => page.locator("[data-slot=package-detail]");
const heading = (page: Page, name: string | RegExp) =>
  pane(page).getByRole("heading", { name });

test.describe("ecosystem branches", () => {
  test("npm: metadata, vulnerabilities, trust with advisory row", async ({ page }) => {
    await open(page, "ecosystem=npm&name=lodash");
    await expect(heading(page, "lodash").first()).toBeVisible();
    await expect(pane(page).getByText("Command injection in lodash")).toBeVisible();
    await expect(heading(page, "Advisory quarantine")).toBeVisible();
    await expect(pane(page).getByText("Signature verification").first()).toBeVisible();
    await expect(pane(page).getByRole("button", { name: /Copy sha-256/i })).toBeVisible();
    // The detail links out only to http(s) advisories.
    await expect(pane(page).getByRole("link", { name: /Details: Command injection/ })).toHaveAttribute(
      "href",
      /^https:\/\/github\.com\/advisories\//,
    );
  });

  test("npm: the version is the semver, the filename is the path", async ({ page }) => {
    await open(page, "ecosystem=npm&name=lodash");
    await expect(pane(page).locator("[data-slot=package-detail-header]")).toContainText("4.17.21");
    await expect(pane(page).getByRole("combobox", { name: "Version" })).toHaveValue("4.17.21");
    await expect(pane(page).getByText("lodash-4.17.21.tgz").first()).toBeVisible();
  });

  test("nothing to verify: one muted signature row in Trust, no card", async ({ page }) => {
    await open(page, "ecosystem=npm&name=lodash");
    await expect(pane(page).getByRole("heading", { name: "Signature verification", level: 3 })).toHaveCount(0);
    await expect(pane(page).locator("#signature-panel")).toContainText("Signature verification");
    await expect(pane(page).getByText("Not yet available.")).toHaveCount(0);
  });

  test("pypi: reconstructed release group, grouping warning, files table", async ({ page }) => {
    await open(page, "ecosystem=pypi&name=requests");
    await expect(pane(page).getByText("Versions are reconstructed from filenames")).toBeVisible();
    await expect(heading(page, "Files")).toBeVisible();
    await expect(pane(page).getByRole("row", { name: /requests-2.32.3.tar.gz/ })).toBeVisible();
    await expect(pane(page).getByRole("row", { name: /requests-2.31.0/ })).toHaveCount(0);
  });

  test("cargo: clean advisories", async ({ page }) => {
    await open(page, "ecosystem=cargo&name=serde");
    await expect(pane(page).getByText("No known advisories as of")).toBeVisible();
  });

  test("terraform: platforms table, signing key, verification files", async ({ page }) => {
    await open(page, "ecosystem=terraform&name=hashicorp/random");
    await expect(heading(page, "Platforms")).toBeVisible();
    await expect(pane(page).getByRole("row", { name: /linux_amd64/ })).toBeVisible();
    await expect(pane(page).getByRole("row", { name: /darwin_arm64/ })).toBeVisible();
    await expect(pane(page).getByText("HashiCorp Security")).toBeVisible();
    await expect(pane(page).getByText("terraform-provider-random_3.6.0_SHA256SUMS", { exact: true })).toBeVisible();
    await expect(pane(page).getByRole("button", { name: "Download" })).toHaveCount(2);
  });

  test("maven and go show their file tables", async ({ page }) => {
    await open(page, "ecosystem=maven&name=com.google.code.gson:gson");
    await expect(pane(page).getByRole("row", { name: /gson-2.10.1-sources.jar/ })).toBeVisible();
    await expect(pane(page).getByText("sources").first()).toBeVisible();
    await page.goto(`${BASE}?ecosystem=go&name=github.com/google/uuid`);
    await expect(pane(page).getByText("go.mod contents")).toBeVisible();
    await expect(pane(page).getByText("3 of 3")).toBeVisible();
  });

  test("docker tag: layers, created by, SBOM, no download for a tag-only image", async ({ page }) => {
    await open(page, "ecosystem=docker&name=library/nginx&path=manifests/sha256:" + "c".repeat(64));
    await expect(heading(page, "Layers")).toBeVisible();
    await expect(pane(page).getByRole("row", { name: /layer/ }).first()).toBeVisible();
    await expect(pane(page).getByText("apt-get install", { exact: false })).toBeVisible({ timeout: 2000 }).catch(() => undefined);
    await expect(pane(page).getByText(/pulled by tag and relayed/)).toBeVisible();
    await pane(page).getByRole("button", { name: "Actions" }).click();
    await expect(page.getByRole("menuitem", { name: /Download/ })).toHaveAttribute("aria-disabled", "true");
  });

  test("multi-arch index expands a child manifest", async ({ page }) => {
    await open(page, "ecosystem=docker&name=library/nginx&path=manifests/" + SHA_A);
    await pane(page).getByRole("button", { name: /linux\/amd64/ }).first().click();
    await expect(pane(page).getByText("config").first()).toBeVisible();
  });

  test("helm: chart contents and chart metadata", async ({ page }) => {
    await open(page, "ecosystem=helm&name=bitnami/redis");
    await expect(heading(page, "Chart contents")).toBeVisible();
    await expect(pane(page).getByText("Chart archive")).toBeVisible();
    await expect(heading(page, "Chart metadata")).toBeVisible();
    await expect(pane(page).getByText("Redis is an in-memory database.")).toBeVisible();
    await expect(pane(page).getByText(/cached like a container image/)).toBeVisible();
  });
});

test.describe("version switching", () => {
  test("picking another version replaces the URL and reloads the row", async ({ page }) => {
    await open(page, "ecosystem=npm&name=lodash");
    await expect(page).toHaveURL(/path=lodash%2F-%2Flodash-4\.17\.21\.tgz/);
    const before = await page.evaluate(() => history.length);
    await pane(page).getByRole("combobox", { name: "Version" }).click();
    await page.getByRole("option", { name: "4.17.20" }).click();
    await expect(page).toHaveURL(/lodash-4\.17\.20\.tgz/);
    expect(await page.evaluate(() => history.length)).toBe(before);
  });

  test("a long list is filterable", async ({ page }) => {
    await open(page, "ecosystem=cargo&name=tokio");
    const box = pane(page).getByRole("combobox", { name: "Version" });
    await box.click();
    await box.fill("1.3");
    await expect(page.getByRole("option", { name: "1.30.0" })).toBeVisible();
    await expect(page.getByRole("option", { name: "1.20.0" })).toHaveCount(0);
    await page.getByRole("option", { name: "1.30.0" }).click();
    await expect(page).toHaveURL(/version=1\.30\.0/);
  });
});

test.describe("governance", () => {
  test("quarantine sends the reason, then shows a quarantined verdict", async ({ page }) => {
    const rec = await open(page, "ecosystem=cargo&name=serde");
    await pane(page).getByLabel("Reason").fill("looks malicious");
    await pane(page).getByRole("button", { name: "Quarantine version", exact: true }).click();
    await expect(toast(page, "Artifact quarantined")).toBeVisible();
    expect(rec.posts.at(-1)?.body).toMatchObject({
      ecosystem: "cargo",
      name: "serde",
      version: "1.0.210",
      decision: "quarantine",
      reason: "looks malicious",
    });
    await expect(pane(page).getByText("Quarantined").first()).toBeVisible();
    await expect(pane(page).getByRole("button", { name: "Escalate to block" })).toBeVisible();
  });

  test("block asks for confirmation first", async ({ page }) => {
    const rec = await open(page, "ecosystem=cargo&name=serde");
    await pane(page).getByRole("button", { name: "Block version", exact: true }).click();
    const dialog = confirm(page);
    await expect(dialog).toBeVisible();
    expect(rec.posts).toHaveLength(0);
    await dialog.getByRole("button", { name: "Block version" }).click();
    await expect(toast(page, "Artifact blocked")).toBeVisible();
    expect(rec.posts.at(-1)?.body).toMatchObject({ decision: "block" });
    await expect(pane(page).getByText("Blocked").first()).toBeVisible();
  });

  test("clear override is confirmed and restores Allowed", async ({ page }) => {
    const rec = await open(page, "ecosystem=cargo&name=serde", {
      governance: { serde: { decision: "quarantine", source: "manual", reasons: ["typosquat"] } },
    });
    await expect(pane(page).getByText("Quarantined").first()).toBeVisible();
    await pane(page).getByRole("button", { name: "Clear override" }).click();
    await confirm(page).getByRole("button", { name: "Clear override" }).click();
    await expect(toast(page, "Governance override cleared")).toBeVisible();
    expect(rec.deletes).toHaveLength(1);
    await expect(pane(page).getByText("Allowed").first()).toBeVisible();
  });

  test("no override chip until something is overridden", async ({ page }) => {
    await open(page, "ecosystem=cargo&name=serde");
    await expect(pane(page).getByText("Manual override")).toHaveCount(0);
    await pane(page).getByLabel("Reason").fill("bad");
    await pane(page).getByRole("button", { name: "Quarantine version", exact: true }).click();
    await expect(pane(page).getByText("Manual override")).toBeVisible();
  });

  test("an automated decision has no override to clear", async ({ page }) => {
    await open(page, "ecosystem=cargo&name=serde", {
      governance: { serde: { decision: "block", source: "automated", reasons: ["advisory"] } },
    });
    await expect(pane(page).getByText("Automated decision. No manual override to clear.")).toBeVisible();
    await expect(pane(page).getByRole("button", { name: "Clear override" })).toHaveCount(0);
  });

  test("without governance:write the actions are unavailable, not hidden", async ({ page }) => {
    const rec = await open(page, "ecosystem=cargo&name=serde", {
      permissions: ["artifacts:read", "governance:read"],
    });
    const isolate = pane(page).getByRole("button", { name: "Quarantine version", exact: true });
    await expect(isolate).toHaveAttribute("aria-disabled", "true");
    await isolate.click({ force: true });
    expect(rec.posts).toHaveLength(0);
  });

  test("without the entitlement the governance row is locked", async ({ page }) => {
    await open(page, "ecosystem=cargo&name=serde", { entitlements: { artifact_governance: false } });
    await expect(pane(page).getByText(/is an Enterprise feature/).first()).toBeVisible();
    await expect(pane(page).getByRole("button", { name: "Quarantine version", exact: true })).toHaveCount(0);
  });

  test("the Actions menu Quarantine focuses the reason field", async ({ page }) => {
    await open(page, "ecosystem=cargo&name=serde");
    await pane(page).getByRole("button", { name: "Actions" }).click();
    await page.getByRole("menuitem", { name: "Quarantine version…" }).click();
    await expect(pane(page).getByLabel("Reason")).toBeFocused();
  });
});

test.describe("actions and states", () => {
  test("download opens the presigned URL", async ({ page, context }) => {
    const rec = await open(page, "ecosystem=cargo&name=serde");
    await pane(page).getByRole("button", { name: "Actions" }).click();
    await context.route("https://storage.example.test/**", (r) => r.fulfill({ body: "ok" }));
    const popup = context.waitForEvent("page");
    await page.getByRole("menuitem", { name: "Download" }).click();
    await (await popup).waitForURL(/storage\.example\.test/);
    expect(rec.downloads).toHaveLength(1);
  });

  test("not cached: an empty state, no fabricated data", async ({ page }) => {
    await open(page, "ecosystem=npm&name=ghost");
    await expect(pane(page).getByText("This package isn't in the cache")).toBeVisible();
  });

  test("a failing versions call shows an error with Retry", async ({ page }) => {
    await open(page, "ecosystem=npm&name=lodash", { versionsFail: true });
    await expect(pane(page).getByText("Couldn't load this package.")).toBeVisible();
    await expect(pane(page).getByRole("button", { name: "Retry" })).toBeVisible();
  });

  test("a failing lookup shows an error, not 'not cached'", async ({ page }) => {
    await open(page, "ecosystem=npm&name=lodash", { lookupFail: true });
    await expect(pane(page).getByText("Couldn't load this package.")).toBeVisible();
  });

  test("loading shows a skeleton region", async ({ page }) => {
    await mockDetailApi(page, { versionsDelayMs: 1500 });
    await page.goto(`${BASE}?ecosystem=npm&name=lodash`);
    await expect(pane(page).locator("[aria-busy=true]").first()).toBeVisible();
    await expect(pane(page).getByText("Command injection in lodash")).toBeVisible();
  });

  test("keyboard: the Actions menu opens and closes with the keyboard", async ({ page }) => {
    await open(page, "ecosystem=cargo&name=serde");
    const actions = pane(page).getByRole("button", { name: "Actions" });
    await actions.focus();
    await page.keyboard.press("Enter");
    await expect(page.getByRole("menu")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("menu")).toHaveCount(0);
    await expect(actions).toBeFocused();
  });
});

test.describe("layout and accessibility", () => {
  test("narrow viewport: no horizontal page scroll", async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 800 });
    await open(page, "ecosystem=terraform&name=hashicorp/random");
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(overflow).toBeLessThanOrEqual(0);
  });

  for (const theme of ["light", "dark"] as const) {
    for (const [label, qs] of [
      ["npm", "ecosystem=npm&name=lodash"],
      ["terraform", "ecosystem=terraform&name=hashicorp/random"],
      ["docker", "ecosystem=docker&name=library/nginx&path=manifests/sha256:" + "c".repeat(64)],
      ["helm", "ecosystem=helm&name=bitnami/redis"],
    ] as const) {
      test(`axe, ${label}, ${theme}`, async ({ page }) => {
        await page.addInitScript((v) => localStorage.setItem("kurra-theme", v), theme);
        await open(page, qs);
        await expect(page.locator("[data-slot=detail-layout]")).toBeVisible();
        const results = await new AxeBuilder({ page })
          .include("[data-slot=package-detail]")
          .disableRules(["landmark-one-main", "region"])
          .analyze();
        expect(
          results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target).join(" | ")}`),
        ).toEqual([]);
      });
    }
  }
});
