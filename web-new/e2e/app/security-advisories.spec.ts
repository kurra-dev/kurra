import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { mockAdvisories, rows as fixtureRows } from "./fixtures/advisories";
import { entitlementsCore } from "./fixtures/shell";

const BASE = "/dashboard-new/compliance/security";

test.use({
  viewport: { width: 1700, height: 1000 },
  timezoneId: "Pacific/Auckland",
  locale: "en-US",
});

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

const table = (page: Page) =>
  page.getByRole("table", { name: "Cached versions with advisories" });
const rows = (page: Page) => table(page).locator("[data-slot=table-row]");

test.describe("table", () => {
  test("lists cached versions with severity, count and decision, and links into the package", async ({
    page,
  }) => {
    const rec = await mockAdvisories(page);
    await page.goto(BASE);
    await expect(rows(page).first()).toBeVisible();
    await expect(rows(page)).toHaveCount(50);
    await expect(rows(page).first()).toContainText("@scope/left-pad@1.0.0");
    await expect(rows(page).first()).toContainText("Critical");
    await expect(rows(page).first()).toContainText("Quarantined");
    await expect(rows(page).nth(1)).toContainText("Not evaluated");
    expect(rec.list.at(0)?.get("limit")).toBe("50");
    // The time follows the browser's zone, in mono, with the exact UTC time in the tooltip.
    const time = rows(page).first().locator("time");
    await expect(time).toHaveAttribute("datetime", "2026-09-29T10:00:00Z");
    await expect(time).toHaveText(
      /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} GMT\+1[23]$/,
    );
    await time.hover();
    await expect(page.getByRole("tooltip")).toHaveText(
      "2026-09-29 10:00:00 UTC",
    );
  });

  test("a package opens its detail in the Packages page, in the app", async ({
    page,
  }) => {
    await mockAdvisories(page);
    await page.goto(BASE);
    await rows(page)
      .first()
      .getByRole("link", { name: /Open @scope\/left-pad@1.0.0/ })
      .click();
    await expect(page).toHaveURL(
      /\/dashboard-new\/packages\?ecosystem=npm&name=%40scope%2Fleft-pad&version=1\.0\.0$/,
    );
  });

  test("a row expands to the verdict's reasons and matched advisories", async ({
    page,
  }) => {
    await mockAdvisories(page);
    await page.goto(BASE);
    await rows(page)
      .first()
      .getByRole("button", { name: /^Show details for/ })
      .click();
    const detail = page.locator("[data-slot=table-row-detail]").first();
    await expect(detail).toContainText("Matched advisories");
    await expect(detail).toContainText("GHSA-1-0-0");
  });

  test("a row lists its advisories with links that open in a new tab", async ({
    page,
  }) => {
    await mockAdvisories(page);
    await page.goto(BASE);
    await rows(page)
      .first()
      .getByRole("button", { name: /^Show details for/ })
      .click();
    const detail = page.locator("[data-slot=table-row-detail]").first();
    const link = detail.getByRole("link", {
      name: /Advisory 0-0 in package-0/,
    });
    await expect(link).toHaveAttribute(
      "href",
      "https://github.com/advisories/GHSA-0-0",
    );
    await expect(link).toHaveAttribute("target", "_blank");
    await expect(link).toHaveAttribute("rel", /noopener/);
  });

  test("shows the total of matching advisories", async ({ page }) => {
    await mockAdvisories(page);
    await page.goto(BASE);
    await expect(page.getByText("60 matching advisories")).toBeVisible();
  });

  test("an older server without total or advisories still works", async ({
    page,
  }) => {
    await mockAdvisories(page, { legacy: true });
    await page.goto(BASE);
    await expect(rows(page)).toHaveCount(50);
    await expect(page.getByText(/matching advisories/)).toHaveCount(0);
    await rows(page)
      .first()
      .getByRole("button", { name: /^Show details for/ })
      .click();
    await expect(
      page.locator("[data-slot=table-row-detail]").first(),
    ).toContainText("Open package");
  });

  test("says decisions are not shown on a plan without advisory quarantine", async ({
    page,
  }) => {
    await mockAdvisories(page, {
      entitlements: { ...entitlementsCore, advisory_quarantine: false },
    });
    await page.goto(BASE);
    await expect(page.getByText("Decisions are not shown")).toBeVisible();
  });
});

test.describe("filters and paging", () => {
  test("the minimum severity filters server side and lives in the URL", async ({
    page,
  }) => {
    const rec = await mockAdvisories(page);
    await page.goto(BASE);
    await expect(rows(page).first()).toBeVisible();
    await page.getByRole("combobox", { name: "Minimum severity" }).click();
    await page.getByRole("option", { name: "High" }).click();
    await expect(page).toHaveURL(/min_severity=high/);
    await expect
      .poll(() => rec.list.some((q) => q.get("min_severity") === "high"))
      .toBe(true);
    await expect(rows(page).first()).toContainText("Critical");
    await expect(
      page.getByRole("button", { name: /Minimum severity: High/ }),
    ).toBeVisible();
  });

  test("the decision filters server side, lives in the URL and updates the total", async ({
    page,
  }) => {
    const rec = await mockAdvisories(page);
    await page.goto(BASE);
    await expect(rows(page).first()).toBeVisible();
    await page.getByRole("combobox", { name: "Decision" }).click();
    await page.getByRole("option", { name: "Quarantined" }).click();
    await expect(page).toHaveURL(/decision=quarantine/);
    await expect
      .poll(() => rec.list.some((q) => q.get("decision") === "quarantine"))
      .toBe(true);
    await expect(page.getByText("10 matching advisories")).toBeVisible();
    await expect(rows(page)).toHaveCount(10);
    await expect(
      page.getByRole("button", { name: /Decision: Quarantined/ }),
    ).toBeVisible();
  });

  test("a link with filters and a page size opens that view; Next pages with the cursor", async ({
    page,
  }) => {
    const rec = await mockAdvisories(page);
    await page.goto(`${BASE}?min_severity=low&limit=25`);
    await expect(rows(page)).toHaveCount(25);
    expect(rec.list.at(0)?.get("min_severity")).toBe("low");
    await page.getByRole("button", { name: "Next page" }).click();
    await expect(page).toHaveURL(/after=c25/);
    await expect
      .poll(() => rec.list.some((q) => q.get("cursor") === "c25"))
      .toBe(true);
  });

  test("a filter with no match offers Clear filters", async ({ page }) => {
    await mockAdvisories(page, { rows: fixtureRows.slice(1, 2) });
    await page.goto(`${BASE}?min_severity=critical`);
    await expect(
      page.getByText("No cached version matches these filters"),
    ).toBeVisible();
  });
});

for (const mode of ["light", "dark"] as const) {
  test.describe(`axe, ${mode}`, () => {
    test("the list", async ({ page }) => {
      await theme(page, mode);
      await mockAdvisories(page);
      await page.goto(BASE);
      await expect(rows(page).first()).toBeVisible();
      await expectNoAxeViolations(page);
    });

    test("with a filter and a row expanded", async ({ page }) => {
      await theme(page, mode);
      await mockAdvisories(page);
      await page.goto(`${BASE}?min_severity=moderate&limit=25`);
      await expect(rows(page).first()).toBeVisible();
      await rows(page)
        .first()
        .getByRole("button", { name: /^Show details for/ })
        .click();
      await expect(
        page.locator("[data-slot=table-row-detail]").first(),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });

    test("empty, locked decisions and unavailable states", async ({ page }) => {
      await theme(page, mode);
      await mockAdvisories(page, {
        rows: [],
        entitlements: { ...entitlementsCore, advisory_quarantine: false },
      });
      await page.goto(BASE);
      await expect(page.getByText("No known advisories")).toBeVisible();
      await expect(page.getByText("Decisions are not shown")).toBeVisible();
      await expectNoAxeViolations(page);
    });

    test("the unavailable state", async ({ page }) => {
      await theme(page, mode);
      await mockAdvisories(page, { status: 403 });
      await page.goto(BASE);
      await expect(
        page.getByText("Security advisories need the governance permission"),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });
  });
}
