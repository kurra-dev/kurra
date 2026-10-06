import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { mockGovernance, overrides } from "./fixtures/governance";
import {
  adminPermissions,
  entitlementsCore,
  me,
  mockOldApp,
  ownerOrgKeys,
} from "./fixtures/shell";

const BASE = "/dashboard-new/compliance/governance";

// The full toolbar tier needs a wide content area; narrower tiers are the toolbar's own tests.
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

const queue = (page: Page, name = "Isolated artifacts") =>
  page.getByRole("table", { name });
const rows = (page: Page, name?: string) =>
  queue(page, name).locator("[data-slot=table-row]");
// The toast's visible message (the live region repeats it as text).
const toastMessage = (page: Page, text: string) =>
  page.locator("[data-slot=toast-message]", { hasText: text });
const menu = (page: Page) => page.getByRole("navigation", { name: "Primary" });

async function openQueue(
  page: Page,
  options: Parameters<typeof mockGovernance>[1] = {},
  path = BASE,
) {
  await mockOldApp(page);
  const rec = await mockGovernance(page, options);
  await page.goto(path);
  return rec;
}

test.describe("queue", () => {
  test("lists the isolated artifacts oldest first, with counts, and the menu count agrees", async ({
    page,
  }) => {
    await openQueue(page);
    await expect(rows(page).first()).toBeVisible();
    await expect(rows(page)).toHaveCount(3);
    await expect(rows(page).nth(0)).toContainText("event-stream");
    await expect(rows(page).nth(0)).toContainText("3.3.6");
    await expect(rows(page).nth(1)).toContainText("requests-oauth");
    await expect(rows(page).nth(2)).toContainText("left-pad");
    await expect(rows(page).nth(2)).toContainText("All versions");
    await expect(page.getByRole("radio", { name: /Isolated/ })).toBeChecked();
    await expect(page.getByRole("radio", { name: /Denylisted/ })).toContainText(
      "2",
    );
    await expect(
      menu(page).getByRole("link", { name: "Governance, 3 quarantined" }),
    ).toBeVisible();
    // One request serves the page and the menu.
    const time = rows(page).nth(2).locator("time");
    await expect(time).toHaveAttribute("datetime", /^2026-09-29T10:00:00/);
  });

  test("the denylist lens is a URL, shows automated entries without actions, and sorts newest first", async ({
    page,
  }) => {
    await openQueue(page, {}, `${BASE}?decision=block`);
    const t = "Denylisted artifacts";
    await expect(rows(page, t)).toHaveCount(2);
    await expect(rows(page, t).nth(0)).toContainText("colors");
    const auto = rows(page, t).nth(1);
    await expect(auto).toContainText("flatmap-stream");
    await expect(auto).toContainText("Automated");
    await expect(auto.getByRole("button", { name: /Release/ })).toHaveCount(0);
    await expect(
      rows(page, t).nth(0).getByRole("button", { name: "Release colors" }),
    ).toBeVisible();
    await expect(page.getByRole("button", { name: /Escalate/ })).toHaveCount(0);
  });

  test("the lens, search and filters go to the URL", async ({ page }) => {
    await openQueue(page);
    await expect(rows(page)).toHaveCount(3);
    await page.getByRole("radio", { name: /Denylisted/ }).click();
    await expect(page).toHaveURL(/decision=block/);
    await page.getByRole("radio", { name: /Isolated/ }).click();
    await expect(page).not.toHaveURL(/decision=/);
    await page
      .getByRole("searchbox", { name: "Search artifacts" })
      .fill("stream");
    await expect(rows(page)).toHaveCount(1);
    await expect(page).toHaveURL(/q=stream/);
    await expect(
      page
        .getByRole("button", { name: /Remove.*Search: stream|Search: stream/ })
        .first(),
    ).toBeVisible();
  });

  test("a filter that matches nothing offers Clear filters", async ({
    page,
  }) => {
    await openQueue(page, {}, `${BASE}?eco=pypi&q=zzz`);
    await expect(
      page.getByText("No artifacts match these filters"),
    ).toBeVisible();
    await page
      .getByRole("button", { name: /Clear (all )?filters/ })
      .first()
      .click();
    await expect(rows(page)).toHaveCount(3);
  });

  test("expands a row to the whole override and a link to the package", async ({
    page,
  }) => {
    await openQueue(page);
    await rows(page)
      .first()
      .getByRole("button", { name: /^Show details for/ })
      .click();
    const detail = page.locator("[data-slot=table-row-detail]").first();
    await expect(detail).toContainText("reported malicious dependency");
    await expect(detail).toContainText("Version 3.3.6");
    await expect(
      detail.getByRole("link", { name: "Open package" }),
    ).toHaveAttribute(
      "href",
      "/dashboard-new/packages?ecosystem=npm&name=event-stream&version=3.3.6",
    );
  });
});

async function expectFiltersLegible(page: Page, min: number) {
  const boxes = await page.evaluate(() => {
    const r = (e: Element) => {
      const b = e.getBoundingClientRect();
      return {
        x: b.x,
        y: b.y,
        w: b.width,
        h: b.height,
        r: b.right,
        b: b.bottom,
      };
    };
    // The toolbar also keeps hidden measuring copies (zero-size triggers): only filters on screen count.
    const shown = [
      ...document.querySelectorAll("[data-slot=activity-filter]"),
    ].filter(
      (f) =>
        (f
          .querySelector("[data-slot=multi-select-trigger]")
          ?.getBoundingClientRect().width ?? 0) > 0 &&
        getComputedStyle(f).visibility === "visible",
    );
    return shown.map((f) => {
      const label = f.querySelector("span")!;
      const trigger = f.querySelector("[data-slot=multi-select-trigger]")!;
      const icon = f.querySelector("[data-slot=multi-select-icon]")!;
      // The text's own rect, not the (absolutely positioned) button's.
      const range = document.createRange();
      range.selectNodeContents(trigger);
      return {
        name: label.textContent,
        label: r(label),
        labelClipped: label.scrollWidth > label.clientWidth,
        trigger: r(trigger),
        wrapper: r(f),
        slot: r(f.closest("[data-slot=toolbar-filter]") ?? f),
        text: r(range as unknown as Element),
        icon: r(icon),
      };
    });
  });
  expect(boxes.length).toBeGreaterThanOrEqual(min);
  for (const b of boxes) {
    expect(b.labelClipped, `${b.name} label clipped`).toBe(false);
    expect(b.label.h, `${b.name} label wraps`).toBeLessThan(24);
    // Label sits left of the trigger with a gap; the trigger is wide enough for its text and icon.
    expect(b.trigger.x - b.label.r, `${b.name} gap`).toBeGreaterThanOrEqual(4);
    expect(b.trigger.w, `${b.name} width`).toBeGreaterThanOrEqual(96);
    expect(b.wrapper.r, `${b.name} fits its toolbar slot`).toBeLessThanOrEqual(
      b.slot.r + 1,
    );
    expect(b.text.r, `${b.name} text meets icon`).toBeLessThanOrEqual(b.icon.x);
    expect(b.icon.r).toBeLessThanOrEqual(b.trigger.r);
  }
}

test.describe("toolbar", () => {
  test("the filters are legible at 1440: label whole, text clear of the icon, no result count", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await openQueue(page);
    await expect(rows(page)).toHaveCount(3);
    const bar = page.getByRole("group", { name: "Filter artifacts" });
    await expect(bar.getByText("Ecosystem", { exact: true })).toBeVisible();
    await expect(bar.getByText("Set by", { exact: true })).toBeVisible();
    await expectFiltersLegible(page, 2);
    await expect(
      page.locator("[data-slot=filter-bulk-result-count]"),
    ).toHaveCount(0);
  });

  test("and at about 1000, where the toolbar may move filters into More", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1000, height: 900 });
    await openQueue(page);
    await expect(rows(page)).toHaveCount(3);
    // Whatever stays in the row is legible; the rest moved into More (the toolbar contract).
    await expectFiltersLegible(page, 0);
  });

  test("the Set column shows the whole time, not an ellipsis, at 1440", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await openQueue(page);
    const time = rows(page).first().locator("time");
    await expect(time).toBeVisible();
    const clipped = await time.evaluate((el) => {
      const out: string[] = [];
      for (let n: Element | null = el; n; n = n.parentElement) {
        out.push(
          n.tagName +
            ":" +
            n.scrollWidth +
            "/" +
            n.clientWidth +
            ":" +
            getComputedStyle(n).overflow,
        );
        if (n.tagName === "TD" || /cell/.test(n.getAttribute("role") ?? ""))
          break;
      }
      return out.some((o) => {
        const [, w] = o.split(":");
        const [sw, cw] = w!.split("/").map(Number);
        return sw! > cw! + 1;
      });
    });
    expect(clipped).toBe(false);
    await expect(time).toHaveText(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2} /);
  });
});

test.describe("actions", () => {
  test("Release asks once, writes, updates the list and the menu count, and Undo restores it", async ({
    page,
  }) => {
    const rec = await openQueue(page);
    await expect(rows(page)).toHaveCount(3);
    await rows(page)
      .filter({ hasText: "left-pad" })
      .getByRole("button", { name: "Release left-pad" })
      .click();
    const dialog = page.getByRole("alertdialog", { name: "Release artifact" });
    await dialog.getByRole("button", { name: "Release", exact: true }).click();
    await expect(toastMessage(page, "Released left-pad")).toBeVisible();
    await expect(rows(page)).toHaveCount(2);
    expect(rec.clears.at(0)?.get("name")).toBe("left-pad");
    await expect(
      menu(page).getByRole("link", { name: "Governance, 2 quarantined" }),
    ).toBeVisible();
    await page.getByRole("button", { name: "Undo" }).click();
    await expect(rows(page)).toHaveCount(3);
    expect(rec.sets.at(-1)).toMatchObject({
      name: "left-pad",
      decision: "quarantine",
      reason: "maintainer changed, under review",
    });
    await expect(
      menu(page).getByRole("link", { name: "Governance, 3 quarantined" }),
    ).toBeVisible();
  });

  test("Escalate moves an artifact from Isolated to Denylisted", async ({
    page,
  }) => {
    const rec = await openQueue(page);
    await rows(page)
      .filter({ hasText: "event-stream" })
      .getByRole("button", { name: /^Escalate event-stream/ })
      .click();
    await page
      .getByRole("alertdialog", { name: "Escalate to the denylist" })
      .getByRole("button", { name: "Escalate", exact: true })
      .click();
    await expect(
      toastMessage(page, "Escalated event-stream to the denylist"),
    ).toBeVisible();
    expect(rec.sets.at(0)).toMatchObject({
      name: "event-stream",
      version: "3.3.6",
      decision: "block",
      reason: "reported malicious dependency",
    });
    await expect(rows(page)).toHaveCount(2);
    await expect(page.getByRole("radio", { name: /Denylisted/ })).toContainText(
      "3",
    );
  });

  test("a failed write keeps the confirmation open with the server's message", async ({
    page,
  }) => {
    await openQueue(page, { failWrites: true });
    await rows(page)
      .first()
      .getByRole("button", { name: /^Release/ })
      .click();
    const dialog = page.getByRole("alertdialog", { name: "Release artifact" });
    await dialog.getByRole("button", { name: "Release", exact: true }).click();
    await expect(dialog).toContainText("database unavailable");
    // Nothing changed: after closing, all three rows are still there.
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(rows(page)).toHaveCount(3);
  });

  test("a selection is released at once with one toast and Undo", async ({
    page,
  }) => {
    const rec = await openQueue(page);
    await expect(rows(page)).toHaveCount(3);
    await rows(page).nth(0).getByRole("checkbox").check();
    await rows(page).nth(1).getByRole("checkbox").check();
    const bar = page.getByRole("region", { name: "Bulk actions" });
    await expect(bar).toContainText("2 selected");
    await bar.getByRole("button", { name: "Release" }).click();
    await expect(toastMessage(page, "Released 2 artifacts")).toBeVisible();
    expect(rec.clears).toHaveLength(2);
    await expect(rows(page)).toHaveCount(1);
    await page.getByRole("button", { name: "Undo" }).click();
    await expect(rows(page)).toHaveCount(3);
  });
});

test.describe("a newer server (filtered list, batch route, release reason)", () => {
  test("the menu count is the server's total from a one-row request, and still follows a release", async ({
    page,
  }) => {
    const rec = await openQueue(page, { batch: true });
    await expect(rows(page)).toHaveCount(3);
    await expect(
      menu(page).getByRole("link", { name: "Governance, 3 quarantined" }),
    ).toBeVisible();
    expect(
      rec.counts.map((q) => `${q.get("decision")}:${q.get("limit")}`),
    ).toEqual(["quarantine:1"]);
    await rows(page)
      .filter({ hasText: "left-pad" })
      .getByRole("button", { name: "Release left-pad" })
      .click();
    await page
      .getByRole("alertdialog", { name: "Release artifact" })
      .getByRole("button", { name: "Release", exact: true })
      .click();
    await expect(
      menu(page).getByRole("link", { name: "Governance, 2 quarantined" }),
    ).toBeVisible();
  });

  test("Release takes an optional reason that goes with the request, and Undo restores the old decision and reason", async ({
    page,
  }) => {
    const rec = await openQueue(page, { batch: true });
    await rows(page)
      .filter({ hasText: "left-pad" })
      .getByRole("button", { name: "Release left-pad" })
      .click();
    const dialog = page.getByRole("alertdialog", { name: "Release artifact" });
    await dialog
      .getByRole("textbox", { name: /Reason/ })
      .fill("false positive");
    await dialog.getByRole("button", { name: "Release", exact: true }).click();
    await expect(toastMessage(page, "Released left-pad")).toBeVisible();
    expect(rec.clears.at(0)?.get("reason")).toBe("false positive");
    await page.getByRole("button", { name: "Undo" }).click();
    await expect(rows(page)).toHaveCount(3);
    expect(rec.sets.at(-1)).toMatchObject({
      name: "left-pad",
      decision: "quarantine",
      reason: "maintainer changed, under review",
    });
  });

  test("a bulk Release confirms with a Reason and is one atomic request; Undo is one too", async ({
    page,
  }) => {
    const rec = await openQueue(page, { batch: true });
    await expect(rows(page)).toHaveCount(3);
    await rows(page).nth(0).getByRole("checkbox").check();
    await rows(page).nth(1).getByRole("checkbox").check();
    await page
      .getByRole("region", { name: "Bulk actions" })
      .getByRole("button", { name: "Release" })
      .click();
    const dialog = page.getByRole("alertdialog", {
      name: "Release 2 artifacts?",
    });
    await dialog.getByRole("textbox", { name: /Reason/ }).fill("reviewed");
    await dialog.getByRole("button", { name: "Release 2 artifacts" }).click();
    await expect(toastMessage(page, "Released 2 artifacts")).toBeVisible();
    await expect(rows(page)).toHaveCount(1);
    expect(rec.batches).toHaveLength(1);
    expect(
      rec.batches[0]!.entries.map((e) => [e.action, e.name, e.reason]),
    ).toEqual([
      ["clear", "event-stream", "reviewed"],
      ["clear", "requests-oauth", "reviewed"],
    ]);
    expect(rec.clears).toHaveLength(0);
    await page.getByRole("button", { name: "Undo" }).click();
    await expect(rows(page)).toHaveCount(3);
    expect(rec.batches).toHaveLength(2);
    expect(
      rec.batches[1]!.entries.every(
        (e) => e.action === "set" && e.decision === "quarantine",
      ),
    ).toBe(true);
  });

  test("a rejected batch is all or nothing: the message says nothing was applied and the selection stays", async ({
    page,
  }) => {
    const rec = await openQueue(page, { batch: true, failBatch: 422 });
    await expect(rows(page)).toHaveCount(3);
    await rows(page).nth(0).getByRole("checkbox").check();
    await rows(page).nth(1).getByRole("checkbox").check();
    await page
      .getByRole("region", { name: "Bulk actions" })
      .getByRole("button", { name: "Escalate" })
      .click();
    await expect(
      page.getByText(/None of the changes were applied/).first(),
    ).toBeVisible();
    expect(rec.batches).toHaveLength(1);
    await expect(rows(page)).toHaveCount(3);
    await expect(
      page.getByRole("region", { name: "Bulk actions" }),
    ).toContainText("2 selected");
  });

  test("people are shown by name and filtered by id", async ({ page }) => {
    await openQueue(
      page,
      {
        batch: true,
        overrides: overrides.map((o) =>
          o.set_by
            ? {
                ...o,
                set_by_id: `u-${o.set_by}`,
                set_by: `u-${o.set_by}`,
                set_by_name: `${o.set_by}@example.com`,
              }
            : o,
        ),
      },
      `${BASE}?by=u-grace`,
    );
    await expect(rows(page)).toHaveCount(1);
    await expect(rows(page).first()).toContainText("grace@example.com");
  });
});

test.describe("an older server (no meta, no batch route)", () => {
  test("the menu counts the full list, Release has no Reason field, and a bulk Release is one call per row", async ({
    page,
  }) => {
    const rec = await openQueue(page);
    await expect(rows(page)).toHaveCount(3);
    await expect(
      menu(page).getByRole("link", { name: "Governance, 3 quarantined" }),
    ).toBeVisible();
    await rows(page)
      .filter({ hasText: "left-pad" })
      .getByRole("button", { name: "Release left-pad" })
      .click();
    const dialog = page.getByRole("alertdialog", { name: "Release artifact" });
    await expect(dialog.getByRole("textbox")).toHaveCount(0);
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await rows(page).nth(0).getByRole("checkbox").check();
    await rows(page).nth(1).getByRole("checkbox").check();
    await page
      .getByRole("region", { name: "Bulk actions" })
      .getByRole("button", { name: "Release" })
      .click();
    await expect(toastMessage(page, "Released 2 artifacts")).toBeVisible();
    expect(rec.clears).toHaveLength(2);
    expect(rec.clears.every((q) => !q.has("reason"))).toBe(true);
    // The batch route is never probed: the list's meta is the only advertisement.
    expect(rec.batchHits).toBe(0);
  });
});

test.describe("states", () => {
  test("governance:read alone: the list and detail, no selection, no actions", async ({
    page,
  }) => {
    await openQueue(page, {
      me: {
        ...me,
        role: "auditor",
        permissions: adminPermissions.filter((p) => p !== "governance:write"),
      },
    });
    await expect(rows(page)).toHaveCount(3);
    await expect(queue(page).getByRole("checkbox")).toHaveCount(0);
    await expect(
      queue(page).getByRole("button", { name: /^Release/ }),
    ).toHaveCount(0);
  });

  test("not licensed: the locked state, and the list is never requested", async ({
    page,
  }) => {
    const rec = await openQueue(page, { entitlements: entitlementsCore });
    await expect(
      page.getByText("Artifact governance isn't in your plan"),
    ).toBeVisible();
    await expect(
      page.getByRole("link", { name: "Contact sales" }),
    ).toHaveAttribute("href", /^mailto:sales@kurra\.dev/);
    expect(rec.lists).toBe(0);
  });

  test("a tenant admin without an organization role: the tenant's view of the plan shows the locked state", async ({
    page,
  }) => {
    const planRequests: string[] = [];
    page.on("request", (req) => {
      const p = new URL(req.url()).pathname;
      if (p.endsWith("/entitlements")) planRequests.push(p);
    });
    const rec = await openQueue(page, {
      me: {
        ...me,
        org_role: null,
        permissions: [
          ...adminPermissions.filter((p) => !ownerOrgKeys.includes(p)),
          "tenants:read",
        ],
      },
      entitlements: entitlementsCore,
    });
    await expect(page.getByText("Governance isn't in your plan")).toBeVisible();
    expect(rec.lists).toBe(0);
    expect(planRequests).toContain("/api/v1/tenants/t1/entitlements");
    expect(planRequests).not.toContain("/api/v1/organizations/o1/entitlements");
  });

  test("without governance:read: the no-permission state", async ({ page }) => {
    await openQueue(page, {
      me: { ...me, role: "viewer", permissions: ["artifacts:read"] },
    });
    await expect(page.getByText("You can't view governance")).toBeVisible();
  });

  test("a list error offers Retry", async ({ page }) => {
    await openQueue(page, { listStatus: 500 });
    await expect(
      page.getByText("Couldn't load governance decisions"),
    ).toBeVisible();
    await expect(page.getByRole("button", { name: "Retry" })).toBeVisible();
  });
});

for (const mode of ["light", "dark"] as const) {
  test.describe(`axe, ${mode}`, () => {
    test("the queue", async ({ page }) => {
      await theme(page, mode);
      await openQueue(page);
      await expect(rows(page).first()).toBeVisible();
      await expectNoAxeViolations(page);
    });

    test("with a row expanded and a selection", async ({ page }) => {
      await theme(page, mode);
      await openQueue(page);
      await expect(rows(page).first()).toBeVisible();
      await rows(page)
        .first()
        .getByRole("button", { name: /^Show details for/ })
        .click();
      await rows(page).nth(1).getByRole("checkbox").check();
      await expect(
        page.getByRole("region", { name: "Bulk actions" }),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });

    test("the denylist", async ({ page }) => {
      await theme(page, mode);
      await openQueue(page, {}, `${BASE}?decision=block`);
      await expect(rows(page, "Denylisted artifacts").first()).toBeVisible();
      await expectNoAxeViolations(page);
    });

    test("locked", async ({ page }) => {
      await theme(page, mode);
      await openQueue(page, { entitlements: entitlementsCore });
      await expect(
        page.getByText("Artifact governance isn't in your plan"),
      ).toBeVisible();
      await expectNoAxeViolations(page);
    });
  });
}
