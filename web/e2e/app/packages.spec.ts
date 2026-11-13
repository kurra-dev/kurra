import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { bigSet, mockApi } from "./fixtures/packages";

const BASE = "/dashboard/packages";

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

const option = (page: Page, name: RegExp | string) =>
  page.getByRole("option", { name });

test.describe("cold start (empty tenant)", () => {
  test("shows the checklist with real progress and the bucket warning", async ({
    page,
  }) => {
    await mockApi(page, {
      packages: [],
      mirrors: [],
      tokens: [],
      bucket: "missing",
    });
    await page.goto(BASE);
    await expect(page.getByText("Get started")).toBeVisible();
    await expect(
      page.locator("[data-slot=first-run-progress]", {
        hasText: "0 of 3 steps done",
      }),
    ).toBeVisible();
    await expect(
      page.getByText("No object storage is configured"),
    ).toBeVisible();
    // This person can read storage but not change it: no link, a notice to ask an admin.
    await expect(
      page.getByText(/Ask a tenant admin to set it up/),
    ).toBeVisible();
    await expect(
      page.getByRole("link", { name: "Set up object storage" }),
    ).toHaveCount(0);
    await expect(
      page.getByRole("button", { name: "Create mirror" }),
    ).toBeVisible();
    // Facet toggles are noise while setup is required.
    await expect(
      page.getByRole("button", { name: "npm", exact: true }),
    ).toHaveCount(0);
  });

  test("progress follows mirrors and tokens", async ({ page }) => {
    await mockApi(page, {
      packages: [],
      mirrors: [{ id: "m", ecosystem: "npm" }],
      tokens: [{ id: "k", name: "ci" }],
    });
    await page.goto(BASE);
    await expect(
      page.locator("[data-slot=first-run-progress]", {
        hasText: "2 of 3 steps done",
      }),
    ).toBeVisible();
  });

  test("a tenant with cached packages gets the prompt and the ecosystem toggles", async ({
    page,
  }) => {
    await mockApi(page);
    await page.goto(BASE);
    await expect(
      page.getByText(/Search for a package by name, or select an ecosystem/),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "npm", exact: true }),
    ).toBeVisible();
  });

  for (const mode of ["light", "dark"] as const) {
    test(`axe, ${mode}`, async ({ page }) => {
      await theme(page, mode);
      await mockApi(page, {
        packages: [],
        mirrors: [],
        tokens: [],
        bucket: "missing",
      });
      await page.goto(BASE);
      await expect(page.getByText("Get started")).toBeVisible();
      await expectNoAxeViolations(page);
    });
  }
});

test.describe("results", () => {
  test("a q in the URL searches and lists rows with their facts", async ({
    page,
  }) => {
    const rec = await mockApi(page);
    await page.goto(`${BASE}?q=lodash`);
    await expect(option(page, /lodash/)).toBeVisible();
    await expect(page.locator("[data-slot=package-browser-count]")).toHaveText(
      "1 package",
    );
    await expect(option(page, /lodash/)).toContainText("12 versions");
    await expect(option(page, /lodash/)).toContainText("5 minutes ago");
    expect(rec.artifacts.at(-1)?.get("name")).toBe("lodash");
  });

  test("rows use the compact two-line density (52px)", async ({ page }) => {
    await mockApi(page);
    await page.goto(`${BASE}?q=lodash`);
    const row = option(page, /lodash/);
    await expect(row).toBeVisible();
    expect(Math.round((await row.boundingBox())!.height)).toBe(52);
  });

  test("typing in the search field and pressing Enter writes q to the URL", async ({
    page,
  }) => {
    await mockApi(page);
    await page.goto(BASE);
    await page
      .getByRole("searchbox", { name: "Search packages" })
      .fill("requests");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/q=requests/);
    await expect(option(page, /requests/)).toBeVisible();
  });

  test("qualifiers in the query are sent as discrete params", async ({
    page,
  }) => {
    const rec = await mockApi(page);
    await page.goto(
      `${BASE}?q=${encodeURIComponent("ecosystem:pypi requests")}`,
    );
    await expect(option(page, /requests/)).toBeVisible();
    const last = rec.artifacts.at(-1)!;
    expect(last.get("ecosystem")).toBe("pypi");
    expect(last.get("name")).toBe("requests");
  });

  test("hosted: and mirror: narrow a search to hosted packages or mirrors', and a hosted row says so", async ({
    page,
  }) => {
    const now = new Date().toISOString();
    const pkg = (name: string, hosted: boolean) => ({
      ecosystem: "npm",
      hosted,
      name,
      version_count: 1,
      last_accessed_at: now,
      download_count: 1,
    });
    const rec = await mockApi(page, {
      packages: [pkg("from-a-mirror", false), pkg("from-our-registry", true)],
    });
    await page.goto(`${BASE}?q=${encodeURIComponent("ecosystem:npm hosted:true")}`);
    await expect(option(page, /from-our-registry/)).toBeVisible();
    await expect(option(page, /from-a-mirror/)).toHaveCount(0);
    await expect(option(page, /from-our-registry/)).toContainText("Hosted");
    const last = rec.artifacts.at(-1)!;
    expect(last.get("ecosystem")).toBe("npm");
    expect(last.get("hosted")).toBe("true");
    expect(last.get("mirror")).toBeNull();

    await page.goto(`${BASE}?q=${encodeURIComponent("ecosystem:npm mirror:true")}`);
    await expect(option(page, /from-a-mirror/)).toBeVisible();
    await expect(option(page, /from-our-registry/)).toHaveCount(0);
    await expect(option(page, /from-a-mirror/)).not.toContainText("Hosted");
    expect(rec.artifacts.at(-1)?.get("mirror")).toBe("true");
    expect(rec.artifacts.at(-1)?.get("hosted")).toBeNull();
  });

  test("an ecosystem pill rewrites the search text and q; results then drop the pills and show the qualifier as a chip", async ({
    page,
  }) => {
    const rec = await mockApi(page);
    await page.goto(BASE);
    // The visible input holds one run; the hidden `q` input mirrors the whole query text.
    const box = page.locator('input[name="q"]');
    await page.getByRole("button", { name: "PyPI", exact: true }).click();
    await expect(box).toHaveValue("ecosystem:pypi");
    await expect(page).toHaveURL(/q=ecosystem%3Apypi/);
    await expect(option(page, /requests/)).toBeVisible();
    await expect(option(page, /lodash/)).toHaveCount(0);
    expect(rec.artifacts.at(-1)?.get("ecosystem")).toBe("pypi");
    // Results: the twelve pills are gone and there is no second Ecosystem control, only the chip.
    await expect(
      page.getByRole("button", { name: "npm", exact: true }),
    ).toHaveCount(0);
    await expect(
      page.locator("[data-slot=package-browser-ecosystem-filter]"),
    ).toHaveCount(0);
    await expect(page.getByRole("search").getByRole("listitem")).toHaveText([
      "ecosystem:pypi",
    ]);
  });

  test("landing: search sits directly above the centered pills, the group about 40% down the page", async ({
    page,
  }) => {
    await mockApi(page);
    await page.goto(BASE);
    const box = page.getByRole("searchbox", { name: "Search packages" });
    const first = page.getByRole("button", { name: "npm", exact: true });
    await expect(first).toBeVisible();
    const s = (await box.boundingBox())!;
    const list = (await page
      .getByRole("list", { name: /filter|ecosystem/i })
      .boundingBox())!;
    const main = page.locator("[data-slot=package-browser]");
    const m = (await main.boundingBox())!;
    expect(list.y).toBeGreaterThan(s.y + s.height);
    // Centered horizontally (pills row and field share the page's center line).
    expect(
      Math.abs(list.x + list.width / 2 - (m.x + m.width / 2)),
    ).toBeLessThan(4);
    // The free space is split 2:3 around the group (the prompt line sits under it), so it sits above the middle.
    const top = s.y - m.y;
    const bottom = m.y + m.height - (list.y + list.height);
    expect(top).toBeLessThan(bottom);
    expect(top / (top + bottom)).toBeGreaterThan(0.3);
    expect(top / (top + bottom)).toBeLessThan(0.5);
    expect(top).toBeGreaterThan(80);
  });

  test("no matches shows the empty state and clearing recovers", async ({
    page,
  }) => {
    await mockApi(page);
    await page.goto(`${BASE}?q=zzzz-none`);
    await expect(page.getByText("No matching packages")).toBeVisible();
    await expect(
      page.getByText(/A package appears here after a client first requests it/),
    ).toBeVisible();
    await page
      .getByRole("button", { name: "Clear search and filters" })
      .click();
    await expect(page).not.toHaveURL(/q=/);
    await expect(
      page.getByText(/Search for a package by name, or select an ecosystem/),
    ).toBeVisible();
  });

  test("a failed search shows the error and Try again recovers", async ({
    page,
  }) => {
    // The search fails, through the app's own automatic retry, until the person asks again.
    await mockApi(page);
    let fail = true;
    await page.route(
      (url) => url.pathname.endsWith("/artifacts"),
      (route) =>
        fail
          ? route.fulfill({
              status: 500,
              json: {
                error: {
                  code: "internal_error",
                  message: "database unavailable",
                },
              },
            })
          : route.fallback(),
    );
    await page.goto(`${BASE}?q=lodash`);
    await expect(
      page.getByText(
        /Couldn't load packages Something went wrong on the server\. Try again\./,
      ),
    ).toBeVisible({ timeout: 4_000 });
    await expect(page.getByText(/database unavailable/)).toHaveCount(0);
    fail = false;
    await page.getByRole("button", { name: "Try again" }).click();
    await expect(option(page, /lodash/)).toBeVisible();
  });

  test("Load more pages by cursor until everything is shown", async ({
    page,
  }) => {
    const rec = await mockApi(page, { packages: bigSet });
    await page.goto(`${BASE}?q=pkg`);
    await expect(page.getByRole("option")).toHaveCount(25);
    await page.getByRole("button", { name: "Load more" }).click();
    await expect(page.getByRole("option")).toHaveCount(50);
    await page.getByRole("button", { name: "Load more" }).click();
    await expect(page.getByRole("option")).toHaveCount(60);
    await expect(page.getByRole("button", { name: "Load more" })).toHaveCount(
      0,
    );
    await expect(page.getByText("Showing all 60 packages")).toBeVisible();
    expect(rec.artifacts.map((q) => q.get("cursor"))).toEqual([
      null,
      "25",
      "50",
    ]);
  });
});

test.describe("split pane paging", () => {
  test("with a package selected the list still ends in a reachable Load more", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 700 });
    const rec = await mockApi(page, { packages: bigSet });
    await page.goto(`${BASE}?q=pkg&ecosystem=npm&name=pkg-0`);
    const list = page.locator("[data-slot=package-browser-list]");
    await expect(list.getByRole("option")).toHaveCount(25);
    const scroller = list.locator("div.overflow-y-auto");
    // The list scrolls inside its own container (the page does not), and the button is its last item.
    await scroller.evaluate((el) => {
      el.scrollTop = el.scrollHeight;
    });
    const more = list.getByRole("button", { name: "Load more" });
    await expect(more).toBeVisible();
    const inside = await page.evaluate(() => {
      const box = document
        .querySelector("[data-slot=package-browser-list] div.overflow-y-auto")!
        .getBoundingClientRect();
      const b = document
        .querySelector("[data-slot=package-browser-more] button")!
        .getBoundingClientRect();
      return {
        top: b.top - box.top,
        bottom: box.bottom - b.bottom,
        vh: window.innerHeight,
        btm: b.bottom,
        pageScroll: window.scrollY,
        listBottom: box.bottom,
      };
    });
    expect(inside.top).toBeGreaterThanOrEqual(0);
    expect(inside.bottom).toBeGreaterThanOrEqual(0);
    // Reachable without scrolling the page: the list pane is bounded to the viewport.
    expect(inside.pageScroll).toBe(0);
    expect(inside.btm).toBeLessThanOrEqual(inside.vh);
    expect(inside.listBottom).toBeLessThanOrEqual(inside.vh);
    await more.click();
    await expect(list.getByRole("option")).toHaveCount(50);
    expect(rec.artifacts.map((q) => q.get("cursor"))).toEqual([null, "25"]);
  });
});

test.describe("selection", () => {
  test("picking a package updates the URL, fills the detail slot, and Back returns to the results", async ({
    page,
  }) => {
    await mockApi(page);
    await page.goto(`${BASE}?q=l`);
    await option(page, /lodash/).click();
    await expect(page).toHaveURL(/ecosystem=npm/);
    await expect(page).toHaveURL(/name=lodash/);
    await expect(page).toHaveURL(/q=l/);
    await expect(
      page.locator("[data-slot=package-detail] h2").first(),
    ).toHaveText("lodash");
    await expect(option(page, /lodash/)).toHaveAttribute(
      "aria-selected",
      "true",
    );

    await page.goBack();
    await expect(page).not.toHaveURL(/name=/);
    await expect(page).toHaveURL(/q=l/);
    await expect(option(page, /lodash/)).toBeVisible();
    await expect(
      page.locator("[data-slot=package-detail] h2").first(),
    ).toHaveCount(0);
  });

  test("a deep link with a version opens the split view with the coordinates", async ({
    page,
  }) => {
    await mockApi(page);
    await page.goto(
      `${BASE}?ecosystem=maven&name=${encodeURIComponent("org.apache.commons:commons-lang3")}&version=3.14.0&path=a.jar`,
    );
    await expect(
      page.locator("[data-slot=package-detail] h2").first(),
    ).toHaveText("org.apache.commons:commons-lang3");
    // The pane keeps the URL's coordinates as the selection (the real pane's own spec covers its content).
    await expect(page).toHaveURL(/version=3\.14\.0/);
    await expect(page).toHaveURL(/path=a\.jar/);
    // The pills are hidden in the split view; the seeded ecosystem shows as a chip in the field.
    await expect(page.getByRole("search").getByRole("listitem")).toHaveText(
      "ecosystem:maven",
    );
  });

  test("picking another package drops the previous version and path", async ({
    page,
  }) => {
    await mockApi(page);
    await page.goto(`${BASE}?ecosystem=npm&name=lodash&version=4.17.21&path=x`);
    await option(page, /@types\/node/).click();
    await expect(page).toHaveURL(/name=%40types%2Fnode|name=@types%2Fnode/);
    await expect(page).not.toHaveURL(/version=/);
  });

  test("keyboard: Tab reaches the list, arrows move focus, Enter selects", async ({
    page,
  }) => {
    await mockApi(page);
    await page.goto(`${BASE}?q=l`);
    await expect(option(page, /lodash/)).toBeVisible();
    const first = page.getByRole("option").first();
    await first.focus();
    await page.keyboard.press("ArrowDown");
    const second = page.getByRole("option").nth(1);
    await expect(second).toBeFocused();
    // Arrow keys do not push history entries.
    await expect(page).not.toHaveURL(/name=/);
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/name=/);
    await expect(
      page.locator("[data-slot=package-detail] h2").first(),
    ).toBeVisible();
  });

  test("Tab order: search field, toggles, then the list", async ({ page }) => {
    await mockApi(page);
    await page.goto(`${BASE}?q=l`);
    await expect(option(page, /lodash/)).toBeVisible();
    await page.getByRole("searchbox", { name: "Search packages" }).focus();
    await page.keyboard.press("Tab");
    // The clear control comes first when there is text, then the toggles.
    const seen: string[] = [];
    for (let i = 0; i < 16; i++) {
      await page.keyboard.press("Tab");
      seen.push(
        await page.evaluate(
          () =>
            document.activeElement?.getAttribute("role") ??
            document.activeElement?.tagName ??
            "",
        ),
      );
      if (seen.at(-1) === "option") break;
    }
    expect(seen).toContain("option");
  });
});

test.describe("narrow viewport", () => {
  test.use({ viewport: { width: 640, height: 900 } });

  test("results stack; a selection replaces the list until Back to results", async ({
    page,
  }) => {
    await mockApi(page);
    await page.goto(`${BASE}?q=l`);
    await expect(option(page, /lodash/)).toBeVisible();
    await option(page, /lodash/).click();
    await expect(
      page.locator("[data-slot=package-detail] h2").first(),
    ).toBeVisible();
    await expect(page.getByRole("option")).toHaveCount(0);
    await page.getByRole("button", { name: "Back to results" }).click();
    await expect(option(page, /lodash/)).toBeVisible();
    await expect(page).not.toHaveURL(/name=/);
  });
});

test.describe("wide viewport", () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  test("list and detail sit side by side", async ({ page }) => {
    await mockApi(page);
    await page.goto(`${BASE}?ecosystem=npm&name=lodash`);
    const list = page.getByRole("option").first();
    await expect(list).toBeVisible();
    const detail = page.locator("[data-slot=package-detail] h2").first();
    const a = await list.boundingBox();
    const b = await detail.boundingBox();
    expect(b!.x).toBeGreaterThan(a!.x + a!.width);
    await expect(
      page.getByRole("button", { name: "Back to results" }),
    ).toBeHidden();
  });
});

for (const mode of ["light", "dark"] as const) {
  test.describe(`axe, ${mode}`, () => {
    test("unselected with toggles", async ({ page }) => {
      await theme(page, mode);
      await mockApi(page);
      await page.goto(BASE);
      await expect(
        page.getByText(/Search for a package by name, or select an ecosystem/),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });
    test("results", async ({ page }) => {
      await theme(page, mode);
      await mockApi(page);
      await page.goto(`${BASE}?q=l`);
      await expect(option(page, /lodash/)).toBeVisible();
      await expectNoAxeViolations(page);
    });
    test("empty results", async ({ page }) => {
      await theme(page, mode);
      await mockApi(page);
      await page.goto(`${BASE}?q=zzzz-none`);
      await expect(page.getByText("No matching packages")).toBeVisible();
      await expectNoAxeViolations(page);
    });
    test("selected", async ({ page }) => {
      await theme(page, mode);
      await mockApi(page);
      await page.goto(`${BASE}?q=l&ecosystem=npm&name=lodash`);
      await expect(
        page.locator("[data-slot=package-detail] h2").first(),
      ).toBeVisible();
      // Settle the list too: axe over its loading skeleton is a design-system List finding, not this page's.
      await expect(option(page, /lodash/)).toBeVisible();
      await expectNoAxeViolations(page);
    });
  });
}

// Real screenshots for review: KURRA_SHOTS=<dir> npm run e2e:app -- packages -g shots
test.describe("shots", () => {
  test.skip(!process.env.KURRA_SHOTS, "set KURRA_SHOTS to a directory");
  for (const mode of ["light", "dark"] as const) {
    for (const [label, width] of [
      ["wide", 1440],
      ["narrow", 480],
    ] as const) {
      test(`${mode} ${label}`, async ({ page }) => {
        await theme(page, mode);
        await page.setViewportSize({ width, height: 900 });
        await mockApi(page);
        const dir = process.env.KURRA_SHOTS!;
        const shoot = (name: string) =>
          page.screenshot({ path: `${dir}/${name}-${mode}-${label}.png` });
        await page.goto(BASE);
        await expect(
          page.getByText(
            /Search for a package by name, or select an ecosystem/,
          ),
        ).toBeVisible();
        await shoot("unselected");
        await page.goto(`${BASE}?q=l`);
        await expect(option(page, /lodash/)).toBeVisible();
        await shoot("results");
        await page.goto(`${BASE}?q=l&ecosystem=npm&name=lodash`);
        await expect(
          page.locator("[data-slot=package-detail] h2").first(),
        ).toBeVisible();
        await shoot("selected");
      });
      test(`${mode} ${label} cold start`, async ({ page }) => {
        await theme(page, mode);
        await page.setViewportSize({ width, height: 1000 });
        await mockApi(page, {
          packages: [],
          mirrors: [],
          tokens: [],
          bucket: "missing",
        });
        await page.goto(BASE);
        await expect(page.getByText("Get started")).toBeVisible();
        await page.screenshot({
          path: `${process.env.KURRA_SHOTS}/cold-start-${mode}-${label}.png`,
        });
      });
    }
  }
});

test.describe("query chips in the search field", () => {
  const field = (page: Page) => page.getByRole("search");
  const chips = (page: Page) => field(page).getByRole("listitem");

  test("a deep link's qualifiers are chips, free words stay text, and repeated keys keep one chip each", async ({
    page,
  }) => {
    await mockApi(page);
    await page.goto(
      `${BASE}?q=${encodeURIComponent("react ecosystem:npm ecosystem:pypi -ecosystem:docker size:>10mb")}`,
    );
    await expect(chips(page)).toHaveText([
      "ecosystem:npm",
      "ecosystem:pypi",
      "-ecosystem:docker",
      "size:>10mb",
    ]);
    await expect(field(page).getByText("react", { exact: true })).toBeVisible();
    await expect(page.locator('input[name="q"]')).toHaveValue(
      "react ecosystem:npm ecosystem:pypi -ecosystem:docker size:>10mb",
    );
  });

  test("typing a qualifier and a space makes a chip, Enter commits it, and focus stays in the field", async ({
    page,
  }) => {
    await mockApi(page);
    await page.goto(BASE);
    const box = page.getByRole("searchbox", { name: "Search packages" });
    await box.click();
    await page.keyboard.type("ecosystem:npm");
    await expect(chips(page)).toHaveCount(0);
    await page.keyboard.type(" react");
    await expect(chips(page)).toHaveText(["ecosystem:npm"]);
    await expect(box).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(
      /q=ecosystem%3Anpm\+react|q=ecosystem%3Anpm%20react/,
    );
    await expect(box).toBeFocused();
    await expect(
      page.locator("[data-slot=package-browser-ecosystem-filter]"),
    ).toHaveCount(0);
  });

  test("Backspace after a chip removes it, the x commits a removal", async ({
    page,
  }) => {
    await mockApi(page);
    await page.goto(
      `${BASE}?q=${encodeURIComponent("react ecosystem:npm ecosystem:pypi")}`,
    );
    const box = page.getByRole("searchbox", { name: "Search packages" });
    await box.click();
    await page.keyboard.press("End");
    await page.keyboard.press("Backspace");
    await expect(chips(page)).toHaveText(["ecosystem:npm"]);
    await field(page)
      .getByRole("button", { name: "Remove ecosystem:npm" })
      .click();
    await expect(page).toHaveURL(/q=react$/);
    await expect(chips(page)).toHaveCount(0);
    await expect(box).toBeFocused();
  });

  test("arrowing onto a chip opens its word for editing; a typo is fixed in place and the chip returns", async ({
    page,
  }) => {
    await mockApi(page);
    await page.goto(
      `${BASE}?q=${encodeURIComponent("package:really-long-name ecosystem:npm")}`,
    );
    const box = page.getByRole("searchbox", { name: "Search packages" });
    await box.click();
    await page.keyboard.press("ArrowLeft");
    await expect(chips(page)).toHaveText(["package:really-long-name"]);
    await expect(box).toHaveValue("ecosystem:npm");
    await page.keyboard.press("Backspace");
    await page.keyboard.type("x");
    await expect(box).toHaveValue("ecosystem:npx");
    await page.keyboard.press("Enter");
    await expect(chips(page)).toHaveText([
      "package:really-long-name",
      "ecosystem:npx",
    ]);
    await expect(page.locator('input[name="q"]')).toHaveValue(
      "package:really-long-name ecosystem:npx",
    );
  });

  for (const mode of ["light", "dark"] as const) {
    test(`chips, an unknown filter and the focus ring have no axe violations, ${mode}`, async ({
      page,
    }) => {
      await theme(page, mode);
      await mockApi(page);
      await page.goto(BASE);
      await page.getByRole("searchbox", { name: "Search packages" }).click();
      await page.keyboard.type(
        "react ecosystem:npm -ecosystem:docker size:>10mb foo:bar ",
      );
      await expect(chips(page)).toHaveCount(4);
      await expectNoAxeViolations(page);
    });
  }
});

test.describe("query chips, coarse pointer", () => {
  test.use({ hasTouch: true });

  test("chip remove targets and the field are at least 44px", async ({
    page,
  }) => {
    await mockApi(page);
    await page.goto(`${BASE}?q=${encodeURIComponent("react ecosystem:npm")}`);
    const remove = page.getByRole("button", { name: "Remove ecosystem:npm" });
    await expect(remove).toBeVisible();
    expect(
      await page.evaluate(() => matchMedia("(pointer: coarse)").matches),
    ).toBe(true);
    const r = (await remove.boundingBox())!;
    expect(r.width).toBeGreaterThanOrEqual(44);
    expect(r.height).toBeGreaterThanOrEqual(44);
    const b = (await page
      .locator('[data-slot="query-input-box"]')
      .boundingBox())!;
    expect(b.height).toBeGreaterThanOrEqual(44);
    const clear = (await page
      .getByRole("button", { name: "Clear search", exact: true })
      .boundingBox())!;
    expect(clear.width).toBeGreaterThanOrEqual(44);
    expect(clear.height).toBeGreaterThanOrEqual(44);
  });
});

test.describe("ultrawide screens", () => {
  test("the package browser keeps the whole panel while other pages are capped", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 3440, height: 1200 });
    await mockApi(page);
    await page.goto(BASE);
    await expect(page.locator("[data-slot=package-browser]")).toBeVisible();
    const [panel, body] = await page.evaluate(() => {
      const p = document.querySelector("[data-slot=shell-panel]")!;
      return [
        p.clientWidth,
        p.firstElementChild!.getBoundingClientRect().width,
      ];
    });
    // Padding included, the body is as wide as the panel.
    expect(Math.abs(panel! - body!)).toBeLessThanOrEqual(2);
  });
});
