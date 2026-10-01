import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { events, mockActivity } from "./fixtures/activity";

const utcLabel = (iso: string) =>
  `${iso.slice(0, 10)} ${iso.slice(11, 19)} UTC`;
import { entitlementsAll } from "./fixtures/shell";

const BASE = "/dashboard-new/organization/activity";

// The full toolbar tier (four inline filters, Export inline) needs a 1280px content area; the narrower tiers have their own test.
test.use({
  viewport: { width: 1700, height: 1000 },
  // A zone that is neither UTC nor the machine's: proves times follow the browser's zone.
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

async function openExport(page: Page) {
  const button = page.getByRole("button", { name: "Export" });
  await expect(button).not.toHaveAttribute("aria-busy", "true");
  await expect(button).not.toHaveAttribute("aria-disabled", "true");
  await button.click();
  return page.getByRole("dialog", { name: "Export activity" });
}

const range = (page: Page, text: string) =>
  page.locator("[data-slot=pagination-range]", { hasText: text });

const table = (page: Page) =>
  page.getByRole("table", { name: "Activity events" });
const rows = (page: Page) => table(page).locator("[data-slot=table-row]");

test.describe("table", () => {
  test("lists the newest events first, with local time in mono, UTC on hover, and names resolved", async ({
    page,
  }) => {
    const rec = await mockActivity(page);
    await page.goto(BASE);
    await expect(rows(page).first()).toBeVisible();
    // The organization-level event is newest.
    await expect(rows(page).first()).toContainText("Organization update");
    await expect(rows(page).first()).toContainText("Organization");
    await expect(rows(page).nth(1)).toContainText("grace@acme.test");
    await expect(rows(page).nth(1)).toContainText("platform-team");
    const time = rows(page).first().locator("time");
    const iso = events[0]!.created_at;
    await expect(time).toHaveAttribute("datetime", iso);
    // Auckland (GMT+12 or +13), not UTC; the exact UTC time is the tooltip and the description.
    await expect(time).toHaveText(
      /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} GMT\+1[23]$/,
    );
    await expect(time).not.toContainText("UTC");
    await time.hover();
    await expect(page.getByRole("tooltip")).toHaveText(utcLabel(iso));
    await expect(time).toHaveAccessibleDescription(utcLabel(iso));
    expect(
      await time.evaluate((el) => getComputedStyle(el).fontFamily),
    ).toMatch(/mono/i);
    expect(rec.activity.at(0)?.get("limit")).toBe("50");
    // The default period is the last 24 hours: sent as `from`, with no `to`, and nothing written to the URL.
    const from = Date.parse(rec.activity.at(0)!.get("from")!);
    expect(Math.abs(Date.now() - 24 * 3_600_000 - from)).toBeLessThan(120_000);
    expect(rec.activity.at(0)!.has("to")).toBe(false);
    expect(new URL(page.url()).search).toBe("");
    await expect(page.getByRole("button", { name: /^Period/ })).toContainText(
      "Last 24 hours",
    );
    // Activity is a router link now, and the current page.
    await expect(
      page.getByRole("navigation").getByRole("link", { name: /^Activity/ }),
    ).toHaveAttribute("aria-current", "page");
  });

  test("a row expands to its full detail with the raw action code", async ({
    page,
  }) => {
    await mockActivity(page);
    await page.goto(BASE);
    await rows(page)
      .nth(1)
      .getByRole("button", { name: /^Show details for/ })
      .click();
    const detail = page.locator("[data-slot=table-row-detail]").first();
    await expect(detail).toContainText("Actor ID");
    await expect(detail).toContainText("upstream.create");
    await expect(detail).not.toContainText("Time (UTC)");
    await expect(
      detail.getByRole("button", { name: "Copy actor ID" }),
    ).toBeVisible();
    // A copy button next to the Actor value; none on the Action.
    await expect(
      detail.getByRole("button", { name: "Copy actor", exact: true }),
    ).toBeVisible();
    await expect(
      detail.getByRole("button", { name: /Copy action/ }),
    ).toHaveCount(0);
  });

  test("an expanded row uses the whole row width and grows modestly", async ({
    page,
  }) => {
    await mockActivity(page);
    await page.goto(BASE);
    const row = rows(page).nth(1);
    const before = (await row.boundingBox())!;
    await row.getByRole("button", { name: /^Show details for/ }).click();
    const detail = page.locator("[data-slot=table-row-detail]").first();
    await expect(detail).toBeVisible();
    const box = (await detail.boundingBox())!;
    const dl = (await detail.locator("dl").boundingBox())!;
    // The description list reaches the row's content edge on both sides (the row pads by 12px; the toggle column is indented on the start side).
    expect(dl.x + dl.width).toBeGreaterThan(box.x + box.width - 24);
    expect(dl.width).toBeGreaterThan(box.width * 0.9);
    // Items flow across the width: three columns at this width, not one tall column.
    const items = await detail
      .locator("[data-slot=description-list-item]")
      .evaluateAll((els) =>
        els.map((el) => Math.round(el.getBoundingClientRect().x)),
      );
    expect(new Set(items).size).toBeGreaterThanOrEqual(2);
    // A typical event adds a few rows of facts, not a screen.
    expect(box.height).toBeLessThan(320);
    expect(before.height).toBeLessThan(48);
  });

  test("a long detail value wraps inside its own scroll area instead of stretching the row", async ({
    page,
  }) => {
    await mockActivity(page, {
      events: [
        {
          actor: "ua1",
          action: "upstream.create",
          artifact: "npm/left-pad@1.0.0",
          detail: `sha256=${"ab".repeat(400)}\n${"line of detail ".repeat(60)}`,
          tenant_id: "t1",
          organization_id: "o1",
          created_at: new Date(Date.now() - 60_000).toISOString(),
        },
      ],
    });
    await page.goto(BASE);
    await rows(page)
      .first()
      .getByRole("button", { name: /^Show details for/ })
      .click();
    const detail = page.locator("[data-slot=table-row-detail]").first();
    const raw = detail.getByRole("group", { name: "Details" });
    await expect(raw).toBeVisible();
    const box = (await detail.boundingBox())!;
    const rawBox = (await raw.boundingBox())!;
    expect(rawBox.height).toBeLessThanOrEqual(130);
    expect(rawBox.x + rawBox.width).toBeLessThanOrEqual(box.x + box.width);
    expect(box.height).toBeLessThan(420);
    expect(await raw.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(
      true,
    );
  });

  test("rows are compact ledger rows (36px)", async ({ page }) => {
    await mockActivity(page);
    await page.goto(BASE);
    await expect(rows(page).first()).toBeVisible();
    expect(
      Math.round((await rows(page).first().boundingBox())!.height),
    ).toBeLessThanOrEqual(40);
  });

  test("shows the empty state when nothing is recorded", async ({ page }) => {
    await mockActivity(page, { events: [] });
    await page.goto(BASE);
    await expect(
      page.getByText("No activity in the last 24 hours"),
    ).toBeVisible();
  });

  test("shows an error with Retry, and Retry recovers", async ({ page }) => {
    await mockActivity(page, { failures: 2 });
    await page.goto(BASE);
    await expect(page.getByText(/Could not load activity/)).toBeVisible();
    await page.getByRole("button", { name: "Retry" }).click();
    await expect(rows(page).first()).toBeVisible();
  });

  test("a non-owner gets the unavailable state with the reason", async ({
    page,
  }) => {
    await mockActivity(page, { status: 403 });
    await page.goto(BASE);
    await expect(
      page.getByText("Activity is limited to organization owners"),
    ).toBeVisible();
    await expect(page.getByRole("button", { name: "Export" })).toHaveCount(0);
  });
});

// The shared multi-select applies when its popup closes (MSL-06).
async function pick(page: Page, filter: string, ...labels: string[]) {
  await page.getByRole("combobox", { name: filter, exact: true }).click();
  for (const label of labels) {
    await page.getByRole("option", { name: label }).click();
  }
  await page.keyboard.press("Escape");
}
const chip = (page: Page, text: string) =>
  page.getByRole("button", { name: new RegExp(`Remove.*${text}`) });

test.describe("filters", () => {
  test("a tenant filter writes tenant to the URL, filters the feed and shows an applied chip; Back undoes it", async ({
    page,
  }) => {
    const rec = await mockActivity(page);
    await page.goto(BASE);
    await expect(rows(page).first()).toBeVisible();
    await pick(page, "Tenant", "data-eng");
    await expect(page).toHaveURL(/tenant=t2/);
    await expect.poll(() => rec.activity.at(-1)?.get("tenant_id")).toBe("t2");
    await expect(chip(page, "Tenant: data-eng")).toBeVisible();
    await expect(rows(page).first()).toContainText("data-eng");
    await page.goBack();
    await expect(page).not.toHaveURL(/tenant=/);
    await expect(chip(page, "Tenant: data-eng")).toHaveCount(0);
  });

  test("several tenants write a comma list, get a chip each, and load as one request, newest first", async ({
    page,
  }) => {
    const rec = await mockActivity(page);
    await page.goto(`${BASE}?limit=25`);
    await expect(rows(page).first()).toBeVisible();
    await pick(page, "Tenant", "platform-team", "data-eng");
    await expect(page).toHaveURL(/tenant=t1(%2C|,)t2/);
    await expect(chip(page, "Tenant: platform-team")).toBeVisible();
    await expect(chip(page, "Tenant: data-eng")).toBeVisible();
    // One request carrying both values as repeated params, not one per value.
    await expect
      .poll(() =>
        rec.activity.some((q) => q.getAll("tenant_id").join() === "t1,t2"),
      )
      .toBe(true);
    expect(
      rec.activity.some(
        (q) =>
          q.getAll("tenant_id").length === 1 && q.get("tenant_id") === "t2",
      ),
    ).toBe(false);
    const times = await rows(page)
      .locator("time")
      .evaluateAll((els) => els.map((e) => e.getAttribute("datetime")!));
    expect([...times].sort().reverse()).toEqual(times);
    await expect(page.getByText(/filter combinations/)).toHaveCount(0);
    // Two of three tenants hold 40 of the 59 tenant events: normal Next and Previous.
    await expect(range(page, "Showing 1 to 25")).toBeVisible();
    await page.getByRole("button", { name: "Next page" }).click();
    await expect(page).toHaveURL(/after=c25/);
    await expect(range(page, "End of results")).toBeVisible();
    await page.getByRole("button", { name: "Previous page" }).click();
    await expect(range(page, "Showing 1 to 25")).toBeVisible();
    await chip(page, "Tenant: data-eng").click();
    await expect(page).toHaveURL(/tenant=t1(&|$)/);
  });

  test("an older server (no meta.multi_filter) falls back to merged streams with a paging note", async ({
    page,
  }) => {
    const rec = await mockActivity(page, { legacy: true });
    await page.goto(`${BASE}?limit=25`);
    await expect(rows(page).first()).toBeVisible();
    await pick(page, "Tenant", "platform-team", "data-eng");
    await expect(page).toHaveURL(/tenant=t1(%2C|,)t2/);
    await expect
      .poll(() =>
        [...new Set(rec.activity.map((q) => q.get("tenant_id")))]
          .sort()
          .join(","),
      )
      .toContain("t1,t2");
    const times = await rows(page)
      .locator("time")
      .evaluateAll((els) => els.map((e) => e.getAttribute("datetime")!));
    expect([...times].sort().reverse()).toEqual(times);
    await expect(page.getByText(/across 2 filter combinations/)).toBeVisible();
    await expect(page.getByRole("button", { name: "Next page" })).toHaveCount(
      0,
    );
  });

  test("multi-select filters stay one flat line with six selected values, and nothing overlaps", async ({
    page,
  }) => {
    await mockActivity(page);
    for (const width of [1700]) {
      await page.setViewportSize({ width, height: 1000 });
      await page.goto(BASE);
      await expect(rows(page).first()).toBeVisible();
      const box = async (name: string) =>
        (await page
          .getByRole("combobox", { name, exact: true })
          .boundingBox())!;
      const emptyHeight = (await box("Tenant")).height;
      await page.goto(
        `${BASE}?tenant=t1,t2,t3&actor=ua1,ua2,ug2&action=upstream.create,tenant.member.grant,token.create,governance.block,organization.update`,
      );
      await expect(rows(page).first()).toBeVisible();
      for (const [name, text] of [
        ["Tenant", "3 selected"],
        ["User", "2 selected"],
        ["Action", "5 selected"],
      ] as const) {
        const trigger = page.getByRole("combobox", { name, exact: true });
        await expect(trigger).toContainText(text);
        expect((await box(name)).height).toBe(emptyHeight);
      }
      // The toolbar's controls: pairwise disjoint, on one row.
      const toolbar = page.getByRole("group", { name: "Filter activity" });
      const slots = await toolbar
        .locator(
          "[data-slot=activity-filter], [data-slot=datetime-picker-trigger], button:visible",
        )
        .evaluateAll((els) =>
          els
            .map((e) => e.getBoundingClientRect())
            .filter((r) => r.width > 0 && r.height > 0)
            .map((r) => ({ l: r.left, r: r.right, t: r.top, b: r.bottom })),
        );
      const overlaps = (a: (typeof slots)[0], b: (typeof slots)[0]) =>
        a.l < b.r - 0.5 &&
        b.l < a.r - 0.5 &&
        a.t < b.b - 0.5 &&
        b.t < a.b - 0.5;
      const outer = slots.filter(
        (a) =>
          !slots.some(
            (b) =>
              b !== a &&
              b.l <= a.l &&
              b.r >= a.r &&
              b.t <= a.t &&
              b.b >= a.b &&
              (b.r - b.l > a.r - a.l || b.b - b.t > a.b - a.t),
          ),
      );
      for (let i = 0; i < outer.length; i++)
        for (let j = i + 1; j < outer.length; j++)
          expect(
            overlaps(outer[i]!, outer[j]!),
            `${width}px: ${i} vs ${j}`,
          ).toBe(false);
      const filterTops = await page
        .locator("[data-slot=activity-filter]")
        .evaluateAll((els) =>
          els.map((e) => Math.round(e.getBoundingClientRect().top)),
        );
      expect(new Set(filterTops).size).toBe(1);
      // The full list stays reachable: the trigger's title and the checked options.
      await expect(
        page.getByRole("combobox", { name: "Action", exact: true }),
      ).toHaveAttribute("title", /Organization update.*Upstream create/);
    }
  });

  test("in the Filters drawer (narrow screens) the multi-selects are flat too", async ({
    page,
  }) => {
    await mockActivity(page);
    await page.setViewportSize({ width: 1000, height: 900 });
    await page.goto(
      `${BASE}?tenant=t1,t2,t3&actor=ua1,ua2,ug2&action=upstream.create,tenant.member.grant,token.create,governance.block,organization.update`,
    );
    await expect(rows(page).first()).toBeVisible();
    await page.getByRole("button", { name: /^Filters/ }).click();
    const drawer = page.getByRole("dialog");
    const heights = await drawer
      .getByRole("combobox")
      .evaluateAll((els) =>
        els.map((e) => Math.round(e.getBoundingClientRect().height)),
      );
    expect(heights.length).toBeGreaterThanOrEqual(2);
    expect(new Set(heights).size).toBe(1);
    await expect(
      drawer.getByRole("combobox", { name: "Action", exact: true }),
    ).toContainText("5 selected");
    await expect(drawer.locator("[data-slot=multi-select-chip]")).toHaveCount(
      0,
    );
  });

  test("action and user filters combine into the request", async ({ page }) => {
    const rec = await mockActivity(page);
    await page.goto(BASE);
    await expect(rows(page).first()).toBeVisible();
    await pick(page, "Action", "Token create");
    await pick(page, "User", "ada@acme.test");
    await expect(page).toHaveURL(/action=token\.create/);
    await expect(page).toHaveURL(/actor=ua1/);
    await expect
      .poll(() => {
        const q = rec.activity.at(-1);
        return `${q?.get("action")}|${q?.get("actor")}`;
      })
      .toBe("token.create|ua1");
  });

  test("filters in the URL open applied, and Clear all removes them", async ({
    page,
  }) => {
    const rec = await mockActivity(page);
    await page.goto(`${BASE}?tenant=t1&action=token.create`);
    await expect(chip(page, "Tenant: platform-team")).toBeVisible();
    await expect(chip(page, "Action: Token create")).toBeVisible();
    expect(rec.activity.at(0)?.get("tenant_id")).toBe("t1");
    await page.getByRole("button", { name: "Clear all" }).click();
    await expect(page).not.toHaveURL(/tenant=|action=/);
    await expect(chip(page, "Tenant: platform-team")).toHaveCount(0);
  });

  test("a filter with no matches shows the filtered-empty state, Clear filters restores the feed", async ({
    page,
  }) => {
    await mockActivity(page);
    await page.goto(`${BASE}?from=2030-01-01T00:00:00.000Z`);
    await expect(
      page.getByText("No activity matches these filters"),
    ).toBeVisible();
    await page
      .locator("[data-slot=table]")
      .getByRole("button", { name: "Clear filters" })
      .click();
    await expect(rows(page).first()).toBeVisible();
    await expect(page).not.toHaveURL(/from=/);
  });

  test("a relative period writes period to the URL, shows a chip, and the chip resets to the default", async ({
    page,
  }) => {
    const rec = await mockActivity(page);
    await page.goto(BASE);
    await expect(rows(page).first()).toBeVisible();
    await page.getByRole("button", { name: /^Period/ }).click();
    await page.getByRole("button", { name: "Last 7 days" }).click();
    await expect(page).toHaveURL(/period=7d/);
    await expect(page).not.toHaveURL(/from=|to=/);
    await expect(page.getByRole("button", { name: /^Period/ })).toContainText(
      "Last 7 days",
    );
    await expect
      .poll(() => {
        const f = rec.activity.at(-1)?.get("from");
        return f ? Date.now() - Date.parse(f) : 0;
      })
      .toBeGreaterThan(6.9 * 24 * 3_600_000);
    await page
      .getByRole("button", { name: /Remove.*Period: Last 7 days/ })
      .click();
    await expect(page).not.toHaveURL(/period=/);
    await expect(page.getByRole("button", { name: /^Period/ })).toContainText(
      "Last 24 hours",
    );
    // Back returns to the 7 day period.
    await page.goBack();
    await expect(page).toHaveURL(/period=7d/);
  });

  test("Last 24 hours is the default: choosing it removes the param", async ({
    page,
  }) => {
    await mockActivity(page);
    await page.goto(`${BASE}?period=30d`);
    await expect(rows(page).first()).toBeVisible();
    await page.getByRole("button", { name: /^Period/ }).click();
    await page.getByRole("button", { name: "Last 24 hours" }).click();
    await expect(page).not.toHaveURL(/period=/);
  });

  test("a custom range is written as from and to, in UTC instants, whatever the zone", async ({
    page,
  }) => {
    const rec = await mockActivity(page);
    await page.goto(BASE);
    await expect(rows(page).first()).toBeVisible();
    await page.getByRole("button", { name: /^Period/ }).click();
    const dialog = page.getByRole("dialog", { name: "Choose date range" });
    // The zone control starts on Local (Auckland); typed times are read there.
    await expect(dialog.getByLabel("Time zone")).toHaveValue("local");
    await dialog.getByRole("button", { name: "Custom" }).click();
    await dialog.getByLabel("Start").fill("2026-09-29 13:00");
    await dialog.getByLabel("End").fill("2026-09-30 01:00");
    await dialog.getByRole("button", { name: "Apply" }).click();
    await expect(page).toHaveURL(/from=2026-09-29T00%3A00%3A00\.000Z/);
    await expect(page).toHaveURL(/to=2026-09-29T12%3A00%3A00\.000Z/);
    await expect
      .poll(() => rec.activity.at(-1)?.get("from"))
      .toBe("2026-09-29T00:00:00.000Z");
    await expect(page.getByRole("button", { name: /^Period/ })).toContainText(
      "GMT+13",
    );
  });

  test("the time zone can be changed in the picker and is remembered", async ({
    page,
  }) => {
    await mockActivity(page);
    await page.goto(
      `${BASE}?from=2026-09-29T00:00:00.000Z&to=2026-09-29T12:00:00.000Z`,
    );
    await expect(page.getByRole("button", { name: /^Period/ })).toContainText(
      "GMT+13",
    );
    await page.getByRole("button", { name: /^Period/ }).click();
    const dialog = page.getByRole("dialog", { name: "Choose date range" });
    await dialog.getByLabel("Time zone").selectOption("utc");
    await expect(dialog.getByLabel("Start")).toHaveValue("2026-09-29 00:00");
    await expect(dialog.getByLabel("End")).toHaveValue("2026-09-29 12:00");
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(page.getByRole("button", { name: /^Period/ })).toContainText(
      "UTC",
    );
    await page.reload();
    await expect(page.getByRole("button", { name: /^Period/ })).toContainText(
      "UTC",
    );
    // The URL is unchanged by the zone: the instants mean the same in every zone.
    expect(page.url()).toContain("from=2026-09-29T00%3A00%3A00.000Z");
  });
});

test.describe("narrower toolbar tiers", () => {
  // 1360px leaves about 1050px for the content (a width near a tier edge flips tiers when a menu hides the scrollbar): the "wide" tier keeps two filters inline and moves Export into More (TLB-03).
  test.use({ viewport: { width: 1360, height: 900 } });

  test("Export lives in More and the rest of the filters in the Filters drawer", async ({
    page,
  }) => {
    const rec = await mockActivity(page);
    await page.goto(BASE);
    await expect(rows(page).first()).toBeVisible();
    await expect(page.getByRole("button", { name: "Export" })).toHaveCount(0);
    // Keyboard: in Chromium the first mouse click on More is swallowed (see the handoff notes).
    const exportItem = page.getByRole("menuitem", { name: "Export" });
    await expect(async () => {
      if (await exportItem.isVisible()) return;
      await page.getByRole("button", { name: "More" }).focus();
      await page.keyboard.press("Enter");
      await expect(exportItem).toBeVisible({ timeout: 1000 });
    }).toPass({ timeout: 15_000 });
    await exportItem.click();
    await expect(
      page.getByRole("dialog", { name: "Export activity" }),
    ).toBeVisible();
    await page.keyboard.press("Escape");
    await page.getByRole("button", { name: /^Filters/ }).click();
    const drawer = page.getByRole("dialog");
    await drawer.getByRole("combobox", { name: "Action" }).click();
    await page.getByRole("option", { name: "Token create" }).click();
    await page.keyboard.press("Escape");
    await drawer.getByRole("button", { name: /Apply|Show/ }).click();
    await expect(page).toHaveURL(/action=token\.create/);
    await expect
      .poll(() => rec.activity.at(-1)?.get("action"))
      .toBe("token.create");
  });
});

test.describe("pagination", () => {
  test("pages forward and back by cursor; the URL carries after and limit", async ({
    page,
  }) => {
    const rec = await mockActivity(page);
    await page.goto(`${BASE}?limit=25`);
    await expect(rows(page)).toHaveCount(25);
    await expect(range(page, "Showing 1 to 25")).toBeVisible();
    await page.getByRole("button", { name: "Next page" }).click();
    await expect(page).toHaveURL(/after=c25/);
    await expect(rows(page)).toHaveCount(25);
    await expect(range(page, "Showing 26 to 50")).toBeVisible();
    expect(rec.activity.at(-1)?.get("cursor")).toBe("c25");
    await page.getByRole("button", { name: "Next page" }).click();
    await expect(rows(page)).toHaveCount(10);
    await expect(range(page, "End of results")).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Next page" }),
    ).toHaveAttribute("aria-disabled", "true");
    await page.getByRole("button", { name: "Previous page" }).click();
    await expect(range(page, "Showing 26 to 50")).toBeVisible();
    // Previous is a history step too: Back returns to the page it left.
    await page.goBack();
    await expect(range(page, "End of results")).toBeVisible();
  });

  test("a deep link into a later page loads that page", async ({ page }) => {
    await mockActivity(page);
    await page.goto(`${BASE}?limit=25&after=c50`);
    await expect(rows(page)).toHaveCount(10);
    await page.getByRole("button", { name: "Previous page" }).click();
    await expect(page).not.toHaveURL(/after=/);
    await expect(rows(page)).toHaveCount(25);
  });

  test("changing the page size resets to the first page", async ({ page }) => {
    const rec = await mockActivity(page);
    await page.goto(`${BASE}?limit=25`);
    await expect(rows(page)).toHaveCount(25);
    await page.getByRole("button", { name: "Next page" }).click();
    await page.getByRole("combobox", { name: "Rows per page" }).click();
    await page.getByRole("option", { name: "50 per page" }).click();
    await expect(page).toHaveURL(/limit=50/);
    await expect(page).not.toHaveURL(/after=/);
    await expect(rows(page)).toHaveCount(50);
    expect(rec.activity.at(-1)?.get("limit")).toBe("50");
  });
});

test.describe("export", () => {
  test("downloads the filtered feed in the chosen format and toasts the file name", async ({
    page,
  }) => {
    const rec = await mockActivity(page);
    await page.goto(`${BASE}?tenant=t2`);
    await expect(rows(page).first()).toBeVisible();
    const dialog = await openExport(page);
    await dialog.getByRole("radio", { name: /CSV/ }).click();
    const download = page.waitForEvent("download");
    await dialog.getByRole("button", { name: "Download" }).click();
    expect((await download).suggestedFilename()).toBe(
      "audit-events-org-activity-o1.csv",
    );
    expect(rec.exports).toHaveLength(1);
    expect(rec.exports[0]?.get("format")).toBe("csv");
    expect(rec.exports[0]?.get("tenant_id")).toBe("t2");
    // The default period is part of "the current filters": resolved when Download was pressed.
    expect(
      Math.abs(
        Date.now() - 24 * 3_600_000 - Date.parse(rec.exports[0]!.get("from")!),
      ),
    ).toBeLessThan(120_000);
    await expect(
      page.locator("[data-slot=toast-message]", {
        hasText: "Downloaded audit-events-org-activity-o1.csv",
      }),
    ).toBeVisible();
    await expect(dialog).toBeHidden();
  });

  test("exports the current filters with several values as repeated params", async ({
    page,
  }) => {
    const rec = await mockActivity(page);
    await page.goto(`${BASE}?tenant=t1,t2&action=token.create,upstream.create`);
    await expect(rows(page).first()).toBeVisible();
    const dialog = await openExport(page);
    await expect(
      dialog.getByRole("radio", { name: /matching the current filters/ }),
    ).not.toHaveAttribute("aria-disabled", "true");
    const download = page.waitForEvent("download");
    await dialog.getByRole("button", { name: "Download" }).click();
    await download;
    expect(rec.exports[0]?.getAll("tenant_id")).toEqual(["t1", "t2"]);
    expect(rec.exports[0]?.getAll("action")).toEqual([
      "token.create",
      "upstream.create",
    ]);
  });

  test("an older server cannot export several values: only all events is offered", async ({
    page,
  }) => {
    await mockActivity(page, { legacy: true });
    await page.goto(`${BASE}?tenant=t1,t2`);
    await expect(rows(page).first()).toBeVisible();
    const dialog = await openExport(page);
    await expect(
      dialog.getByRole("radio", { name: /matching the current filters/ }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  test("can export every event, ignoring the filters", async ({ page }) => {
    const rec = await mockActivity(page);
    await page.goto(`${BASE}?tenant=t2`);
    await expect(rows(page).first()).toBeVisible();
    const dialog = await openExport(page);
    await dialog.getByRole("radio", { name: /All events/ }).click();
    const download = page.waitForEvent("download");
    await dialog.getByRole("button", { name: "Download" }).click();
    await download;
    expect(rec.exports[0]?.has("tenant_id")).toBe(false);
    expect(rec.exports[0]?.has("from")).toBe(false);
    expect(rec.exports[0]?.get("format")).toBe("ndjson");
  });

  test("a failed export stays in the dialog with the reason and retries", async ({
    page,
  }) => {
    await mockActivity(page, { exportStatus: 500 });
    await page.goto(BASE);
    await expect(rows(page).first()).toBeVisible();
    const dialog = await openExport(page);
    await dialog.getByRole("button", { name: "Download" }).click();
    await expect(
      dialog.getByText(/Could not export activity. disk full/),
    ).toBeVisible();
    await expect(
      dialog.getByRole("button", { name: "Download" }),
    ).toBeEnabled();
  });

  test("is unavailable, with a reason, when the plan has no audit export", async ({
    page,
  }) => {
    await mockActivity(page, {
      entitlements: { ...entitlementsAll, audit_export: false },
    });
    await page.goto(BASE);
    await expect(rows(page).first()).toBeVisible();
    const button = page.getByRole("button", { name: "Export" });
    await expect(button).toHaveAttribute("aria-disabled", "true");
    await button.hover();
    await expect(page.getByRole("tooltip")).toContainText("enterprise feature");
    await button.click({ force: true });
    await expect(page.getByRole("dialog")).toHaveCount(0);
  });
});

for (const mode of ["light", "dark"] as const) {
  test.describe(`axe, ${mode}`, () => {
    test("the feed", async ({ page }) => {
      await theme(page, mode);
      await mockActivity(page);
      await page.goto(BASE);
      await expect(rows(page).first()).toBeVisible();
      await expectNoAxeViolations(page);
    });

    test("with filters applied and a row expanded", async ({ page }) => {
      await theme(page, mode);
      await mockActivity(page);
      await page.goto(`${BASE}?tenant=t1&action=upstream.create&limit=25`);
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

    test("the period picker with its time zone control", async ({ page }) => {
      await theme(page, mode);
      await mockActivity(page);
      await page.goto(BASE);
      await expect(rows(page).first()).toBeVisible();
      await page.getByRole("button", { name: /^Period/ }).click();
      await expect(
        page
          .getByRole("dialog", { name: "Choose date range" })
          .getByLabel("Time zone"),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });

    test("the export dialog", async ({ page }) => {
      await theme(page, mode);
      await mockActivity(page);
      await page.goto(BASE);
      await expect(rows(page).first()).toBeVisible();
      await openExport(page);
      await expect(
        page.getByRole("dialog", { name: "Export activity" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });

    test("empty, unavailable and error states", async ({ page }) => {
      await theme(page, mode);
      await mockActivity(page, { events: [] });
      await page.goto(BASE);
      await expect(
        page.getByText("No activity in the last 24 hours"),
      ).toBeVisible();
      await expectNoAxeViolations(page);
      await page.goto(`${BASE}?tenant=t1`);
      await expect(
        page.getByText("No activity matches these filters"),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });

    test("the unavailable state", async ({ page }) => {
      await theme(page, mode);
      await mockActivity(page, { status: 403 });
      await page.goto(BASE);
      await expect(
        page.getByText("Activity is limited to organization owners"),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });
  });
}

test("the fixture covers 60 events over three pages of 25", () => {
  expect(events).toHaveLength(60);
});
