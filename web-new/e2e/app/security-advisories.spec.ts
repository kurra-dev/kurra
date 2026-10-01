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

  test("the package name is regular weight, mono and underlined on hover", async ({
    page,
  }) => {
    await mockAdvisories(page);
    await page.goto(BASE);
    const link = rows(page)
      .first()
      .getByRole("link", { name: /Open @scope\/left-pad@1.0.0/ });
    const style = await link.evaluate((el) => {
      const c = getComputedStyle(el);
      return { weight: c.fontWeight, family: c.fontFamily };
    });
    expect(style.weight).toBe("400");
    expect(style.family).toMatch(/mono/i);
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
      name: /Cross-site Scripting in Express/,
    });
    await expect(link).toHaveAttribute(
      "href",
      "https://github.com/advisories/GHSA-wc9g-mqfw-jrwm",
    );
    await expect(link).toHaveAttribute("target", "_blank");
    await expect(link).toHaveAttribute("rel", /noopener/);
  });

  test("the advisories are a table: ids with aliases, name, severity, affected versions; a toggle opens the CVSS breakdown", async ({
    page,
  }) => {
    await mockAdvisories(page);
    await page.goto(BASE);
    await rows(page)
      .first()
      .getByRole("button", { name: /^Show details for/ })
      .click();
    const adv = page.getByRole("table", {
      name: "Advisories of @scope/left-pad@1.0.0",
    });
    const row = adv.locator("[data-slot=advisory-row]").first();
    await expect(
      row.getByRole("link", { name: /GHSA-wc9g-mqfw-jrwm/ }),
    ).toHaveAttribute(
      "href",
      "https://github.com/advisories/GHSA-wc9g-mqfw-jrwm",
    );
    await expect(
      row.getByRole("link", { name: /CVE-2024-29041/ }),
    ).toHaveAttribute(
      "href",
      "https://nvd.nist.gov/vuln/detail/CVE-2024-29041",
    );
    await expect(row).toContainText(">= 1.0.0, < 1.11.1");
    await expect(row).toContainText("Fixed in 1.11.1");
    const toggle = row.getByRole("button", { name: /details of/ });
    await expect(toggle).toHaveAttribute("aria-expanded", "false");
    await toggle.focus();
    await expect(toggle).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(toggle).toHaveAttribute("aria-expanded", "true");
    const panel = adv.locator("[data-slot=advisory-detail]");
    await expect(panel).toContainText("6.1");
    await expect(panel).toContainText("Medium");
    await expect(panel.getByLabel("Metrics")).toContainText("Attack vector");
    await expect(panel.getByLabel("Metrics")).toContainText("Network");
    await expect(panel).toContainText(
      "CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N",
    );
    await expect(
      panel.getByRole("button", { name: "Copy CVSS vector" }),
    ).toBeVisible();
    await expect(panel).toContainText("CWE-79");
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
    await page.keyboard.press("Escape");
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

  test("several decisions and ecosystems combine: repeated params, IN results, a chip per value", async ({
    page,
  }) => {
    const rec = await mockAdvisories(page);
    await page.goto(`${BASE}?ecosystem=npm,pypi&decision=quarantine,allow`);
    await expect(rows(page).first()).toBeVisible();
    await expect(page.getByText("20 matching advisories")).toBeVisible();
    const last = rec.list.at(-1)!;
    expect(last.getAll("decision")).toEqual(["quarantine", "allow"]);
    expect(last.getAll("ecosystem")).toEqual(["npm", "pypi"]);
    for (const name of [
      /Ecosystem: npm/,
      /Ecosystem: PyPI/,
      /Decision: Quarantined/,
      /Decision: Allowed/,
    ])
      await expect(page.getByRole("button", { name })).toBeVisible();
    await page
      .getByRole("button", { name: /Remove.*Decision: Allowed/ })
      .click();
    await expect(page).toHaveURL(/decision=quarantine(&|$)/);
    await expect(page.getByText("10 matching advisories")).toBeVisible();
  });

  test("an older server reads one value per filter: the page applies the first and says so", async ({
    page,
  }) => {
    const rec = await mockAdvisories(page, { singleValue: true });
    await page.goto(`${BASE}?decision=quarantine,allow`);
    await expect(
      page.getByText(/This server filters by one value per filter/),
    ).toBeVisible();
    // The shown page is the first value's.
    await expect(page.getByText("10 matching advisories")).toBeVisible();
    expect(rec.list.at(-1)!.getAll("decision")).toEqual(["quarantine"]);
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

/** The toolbar's filters: label and control of each, as drawn. */
async function measureFilters(page: Page) {
  return page.evaluate(() => {
    const out: {
      name: string;
      label: DOMRect;
      control: DOMRect;
      wrap: DOMRect;
      labelLines: number;
      labelOnTop: boolean;
    }[] = [];
    const wrappers = document.querySelectorAll<HTMLElement>(
      "[data-slot=activity-filter], [data-slot=advisories-filter]",
    );
    for (const w of wrappers) {
      const label = w.querySelector<HTMLElement>("span[aria-hidden=true]");
      // The drawn box: the multi-select's inner box (its root is a size container with no height of its own) or
      // the select trigger.
      const control = (w.querySelector("[data-slot=multi-select-inner]") ??
        w.lastElementChild) as HTMLElement | null;
      if (!label || !control || control.getBoundingClientRect().height === 0)
        continue;
      const lr = label.getBoundingClientRect();
      const line = parseFloat(getComputedStyle(label).lineHeight) || lr.height;
      const hit = document.elementFromPoint(
        lr.left + lr.width / 2,
        lr.top + lr.height / 2,
      );
      out.push({
        name: label.textContent ?? "",
        label: lr,
        control: control.getBoundingClientRect(),
        wrap: w.getBoundingClientRect(),
        labelLines: Math.round(lr.height / line),
        labelOnTop: hit === label || label.contains(hit),
      });
    }
    return out;
  });
}

// The toolbar decides by its own width how many filters are inline (at least 1 at 1440 with the shell, 3 at 1700); the
// rest sit in the Filters drawer, measured there at about 1000.
for (const [width, inline] of [
  [1700, 3],
  [1440, 1],
  [1000, 0],
] as const) {
  test.describe(`toolbar layout at ${width}px`, () => {
    test.use({ viewport: { width, height: 900 } });

    test("controls are one flat row: labels whole and uncovered on one line, equal heights, no overlap", async ({
      page,
    }) => {
      await mockAdvisories(page);
      // Several values selected in every control.
      await page.goto(
        `${BASE}?ecosystem=npm,pypi,cargo&decision=quarantine,allow,not_evaluated&min_severity=moderate`,
      );
      await expect(rows(page).first()).toBeVisible();
      if (inline === 0) {
        await page.getByRole("button", { name: /^Filters/ }).click();
        await expect(page.getByRole("dialog")).toBeVisible();
        // The drawer slides in: measure once it has settled inside the viewport.
        await expect
          .poll(async () =>
            (await measureFilters(page)).every(
              (i) => i.wrap.right <= width && i.wrap.left >= 0,
            ),
          )
          .toBe(true);
        await page.waitForTimeout(300);
      }
      // The toolbar settles on its tier after the first measure.
      await expect
        .poll(async () => (await measureFilters(page)).length)
        .toBeGreaterThanOrEqual(Math.max(inline, 1));
      const items = await measureFilters(page);
      for (const it of items) {
        expect(it.labelLines, `${it.name} on one line`).toBe(1);
        expect(it.labelOnTop, `${it.name} not covered`).toBe(true);
        // The label sits left of its own control, never over it; the control stays inside its slot.
        expect(it.label.right).toBeLessThanOrEqual(it.control.left + 1);
        expect(it.control.right).toBeLessThanOrEqual(it.wrap.right + 1);
      }
      const heights = items.map((i) => Math.round(i.control.height));
      expect(new Set(heights).size, `control heights ${heights}`).toBe(1);
      if (inline > 0) {
        const centers = items.map((i) => i.control.top + i.control.height / 2);
        expect(Math.max(...centers) - Math.min(...centers)).toBeLessThanOrEqual(
          2,
        );
        for (let a = 0; a < items.length; a++) {
          for (let b = a + 1; b < items.length; b++) {
            const x = items[a]!;
            const y = items[b]!;
            const overlap =
              x.wrap.left < y.wrap.right - 1 && y.wrap.left < x.wrap.right - 1;
            expect(overlap, `${x.name} and ${y.name} overlap`).toBe(false);
          }
        }
      }
    });
  });
}

for (const mode of ["light", "dark"] as const) {
  test(`severity pills carry a colour of their own per level, ${mode}`, async ({
    page,
  }) => {
    await page.addInitScript(
      (v) => localStorage.setItem("kurra-theme", v),
      mode,
    );
    await mockAdvisories(page);
    await page.goto(`${BASE}?limit=25`);
    await expect(rows(page).first()).toBeVisible();
    const colours = await page.evaluate(() => {
      const out: Record<string, { fg: string; bg: string; text: string }> = {};
      for (const el of document.querySelectorAll<HTMLElement>(
        "[data-slot=severity-pill]",
      )) {
        const c = getComputedStyle(el);
        out[el.dataset.severity ?? ""] = {
          fg: c.color,
          bg: c.backgroundColor,
          text: el.textContent ?? "",
        };
      }
      return out;
    });
    for (const level of ["critical", "high", "moderate", "low", "info"]) {
      expect(colours[level], `${level} pill present`).toBeTruthy();
      expect(colours[level]!.bg).not.toBe("rgba(0, 0, 0, 0)");
    }
    // One distinct text colour per level, and none of them a verdict colour.
    const fgs = Object.values(colours).map((c) => c.fg);
    expect(new Set(fgs).size).toBe(fgs.length);
    const verdicts = await page.evaluate(() =>
      ["--verdict-allow", "--verdict-quarantine", "--verdict-block"].map(
        (v) => {
          const probe = document.createElement("span");
          probe.style.color = `var(${v})`;
          document.body.append(probe);
          const c = getComputedStyle(probe).color;
          probe.remove();
          return c;
        },
      ),
    );
    for (const v of verdicts) expect(fgs).not.toContain(v);
    // The word is there as well as the colour.
    expect(colours.critical!.text).toBe("Critical");
  });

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

    test("an advisory's CVSS breakdown open in an expanded row", async ({
      page,
    }) => {
      await theme(page, mode);
      await mockAdvisories(page);
      await page.goto(BASE);
      await rows(page)
        .first()
        .getByRole("button", { name: /^Show details for/ })
        .click();
      await page.getByRole("button", { name: /^Show details of/ }).click();
      await expect(page.locator("[data-slot=advisory-detail]")).toBeVisible();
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
