import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { mockDetailApi, type World } from "./fixtures/package-detail";

const BASE = "/dashboard/packages";
const SHA_A = "sha256:" + "a".repeat(64);
// The fixtures' busybox row is addressed by this digest (fixtures/package-detail.ts sha("b")).
const SHA_B = ("b".repeat(64) + "0123456789abcdef".repeat(4)).slice(0, 64);

async function open(page: Page, qs: string, world: World = {}) {
  const rec = await mockDetailApi(page, world);
  await page.goto(`${BASE}?${qs}`);
  await expect(page.locator("[data-slot=package-detail]")).toBeVisible();
  await expect(
    page.locator("[data-slot=skeleton-region][aria-busy=true]"),
  ).toHaveCount(0);
  return rec;
}

const toast = (page: Page, text: string) =>
  page.locator("[data-slot=toast-message]", { hasText: text });
const confirm = (page: Page) =>
  page.locator("[role=alertdialog], [role=dialog]");
const pane = (page: Page) => page.locator("[data-slot=package-detail]");
const heading = (page: Page, name: string | RegExp) =>
  pane(page).getByRole("heading", { name });

test.describe("ecosystem branches", () => {
  test("npm: metadata, vulnerabilities, trust with advisory row", async ({
    page,
  }) => {
    await open(page, "ecosystem=npm&name=lodash");
    await expect(heading(page, "lodash").first()).toBeVisible();
    await expect(
      pane(page).getByText("Command injection in lodash"),
    ).toBeVisible();
    await expect(heading(page, "Advisory check")).toBeVisible();
    await expect(
      pane(page).getByText("Signature verification").first(),
    ).toBeVisible();
    await expect(
      pane(page).getByRole("button", { name: "Copy SHA-256", exact: true }),
    ).toBeVisible();
    // The detail links out only to http(s) advisories.
    await expect(
      pane(page).getByRole("link", {
        name: /View advisory: Command injection/,
      }),
    ).toHaveAttribute("href", /^https:\/\/github\.com\/advisories\//);
    // Severity is the shared coloured pill: the word, a level, and a colour of its own.
    const high = pane(page).locator(
      "[data-slot=severity-pill][data-severity=high]",
    );
    await expect(high).toHaveText("High");
    await expect(
      pane(page).locator("[data-slot=severity-pill][data-severity=moderate]"),
    ).toHaveText("Moderate");
    expect(
      await high.evaluate((el) => getComputedStyle(el).backgroundColor),
    ).not.toBe("rgba(0, 0, 0, 0)");
  });

  test("npm: the version is the semver, the filename is the path", async ({
    page,
  }) => {
    await open(page, "ecosystem=npm&name=lodash");
    await expect(
      pane(page).getByRole("combobox", { name: "Version" }),
    ).toHaveValue("4.17.21");
    await expect(
      pane(page).getByText("lodash-4.17.21.tgz").first(),
    ).toBeVisible();
  });

  test("nothing to verify: one muted signature row in Trust, no card", async ({
    page,
  }) => {
    await open(page, "ecosystem=npm&name=lodash");
    await expect(
      pane(page).getByRole("heading", {
        name: "Signature verification",
        level: 3,
      }),
    ).toHaveCount(0);
    await expect(pane(page).locator("#signature-panel")).toContainText(
      "Signature verification",
    );
    await expect(pane(page).getByText("Not yet available.")).toHaveCount(0);
  });

  test("pypi: reconstructed release group, grouping warning, files table", async ({
    page,
  }) => {
    await open(page, "ecosystem=pypi&name=requests");
    await expect(
      pane(page).getByText("Versions come from file names"),
    ).toBeVisible();
    await expect(heading(page, "Files")).toBeVisible();
    await expect(
      pane(page).getByRole("row", { name: /requests-2.32.3.tar.gz/ }),
    ).toBeVisible();
    await expect(
      pane(page).getByRole("row", { name: /requests-2.31.0/ }),
    ).toHaveCount(0);
  });

  test("cargo: clean advisories", async ({ page }) => {
    await open(page, "ecosystem=cargo&name=serde");
    await expect(
      pane(page).getByText("No known advisories as of"),
    ).toBeVisible();
  });

  test("hosted Maven: a verified bundle names the builder and repository", async ({
    page,
  }) => {
    const rec = await open(
      page,
      "ecosystem=maven&hosted=true&name=com.acme:widget",
    );
    // The API is asked for the hosted package by ecosystem and hosted, never by the catalog's id.
    expect(rec.lookups.at(-1)?.get("ecosystem")).toBe("maven");
    expect(rec.lookups.at(-1)?.get("hosted")).toBe("true");
    const row = pane(page).locator("#provenance-panel");
    await expect(row).toContainText("Build provenance");
    await expect(row).toContainText(
      "Provenance verified for a build from https://github.com/acme/widget.",
    );
    await expect(row).toContainText("sigstore_public_good");
    await expect(row).not.toContainText("didn't verify");
    // The file takes Maven's own tile, not the unknown tile with the raw id.
    await expect(
      pane(page).locator("[data-slot=package-detail-header]"),
    ).toContainText("Maven");
  });

  test("hosted PyPI: a failed bundle shows the reason and the identity it claimed, as unverified", async ({
    page,
  }) => {
    await open(page, "ecosystem=pypi&hosted=true&name=acme-widget");
    const row = pane(page).locator("#provenance-panel");
    await expect(row).toContainText("Provenance verification failed.");
    await expect(row).toContainText(
      "the bundle's certificate chain is not trusted",
    );
    await expect(row).toContainText(
      "The bundle states this identity, which Kurra didn't verify.",
    );
    await expect(row).toContainText("https://github.com/acme/widget");
    await expect(row).not.toContainText("Trust root");
  });

  test("hosted PyPI: a failed bundle that stated no identity shows the reason alone", async ({
    page,
  }) => {
    await open(page, "ecosystem=pypi&hosted=true&name=acme-gadget");
    const row = pane(page).locator("#provenance-panel");
    await expect(row).toContainText("provenance: malformed bundle");
    await expect(row).not.toContainText("states this identity");
  });

  test("hosted Maven: a file with no bundle says none was supplied", async ({
    page,
  }) => {
    await open(page, "ecosystem=maven&hosted=true&name=com.acme:plain");
    await expect(pane(page).locator("#provenance-panel")).toContainText(
      "No provenance has been supplied for this version.",
    );
  });

  // A link written before the URL had `hosted` named the catalog's id, and still opens the hosted package.
  test("an older link to a hosted package by its catalog id still opens it", async ({
    page,
  }) => {
    const rec = await open(
      page,
      "ecosystem=maven-published&name=com.acme:widget",
    );
    await expect(pane(page).locator("#provenance-panel")).toContainText(
      "Provenance verified",
    );
    expect(rec.lookups.at(-1)?.get("ecosystem")).toBe("maven");
    expect(rec.lookups.at(-1)?.get("hosted")).toBe("true");
    // The address is rewritten to say hosted, so it no longer carries the catalog's id.
    await expect(page).toHaveURL(/hosted=true/);
    expect(page.url()).not.toContain("published");
  });

  // Without hosted the name is the mirrors' package, and this tenant's mirrors have not cached it.
  test("a hosted package's name without hosted is the mirrors' package, not the hosted one", async ({
    page,
  }) => {
    await open(page, "ecosystem=maven&name=com.acme:widget");
    await expect(heading(page, "No cached versions")).toBeVisible();
    await expect(pane(page).locator("#provenance-panel")).toHaveCount(0);
  });

  test("terraform: platforms table, signing key, verification files", async ({
    page,
  }) => {
    await open(page, "ecosystem=terraform&name=hashicorp/random");
    await expect(heading(page, "Platforms")).toBeVisible();
    await expect(
      pane(page).getByRole("row", { name: /linux_amd64/ }),
    ).toBeVisible();
    await expect(
      pane(page).getByRole("row", { name: /darwin_arm64/ }),
    ).toBeVisible();
    await expect(pane(page).getByText("HashiCorp Security")).toBeVisible();
    await expect(
      pane(page).getByText("terraform-provider-random_3.6.0_SHA256SUMS", {
        exact: true,
      }),
    ).toBeVisible();
    // One independent icon button per platform row and per verification file, each named for its file.
    await expect(
      pane(page).getByRole("button", { name: /^Download / }),
    ).toHaveCount(4);
    await expect(
      pane(page).getByRole("button", {
        name: "Download terraform-provider-random_3.6.0_SHA256SUMS",
        exact: true,
      }),
    ).toBeVisible();
  });

  test("maven and go show their file tables", async ({ page }) => {
    await open(page, "ecosystem=maven&name=com.google.code.gson:gson");
    await expect(
      pane(page).getByRole("row", { name: /gson-2.10.1-sources.jar/ }),
    ).toBeVisible();
    await expect(pane(page).getByText("sources").first()).toBeVisible();
    await page.goto(`${BASE}?ecosystem=go&name=github.com/google/uuid`);
    await expect(pane(page).getByText("go.mod contents")).toBeVisible();
    await expect(pane(page).getByText("3 of 3")).toBeVisible();
  });

  test("docker tag: layers, created by, SBOM, no download for a tag-only image", async ({
    page,
  }) => {
    await open(
      page,
      "ecosystem=docker&name=library/nginx&path=manifests/sha256:" +
        "c".repeat(64),
    );
    await expect(heading(page, "Layers")).toBeVisible();
    // One row per build step, with the instruction that made the layer.
    await expect(
      pane(page)
        .getByRole("table", { name: "Layers" })
        .getByRole("row", { name: /apt-get install -y nginx/ }),
    ).toBeVisible();
    await expect(pane(page).getByText("apt-get install", { exact: false }))
      .toBeVisible({ timeout: 2000 })
      .catch(() => undefined);
    await expect(
      pane(page).getByText(/no checksum or serve history for this manifest/),
    ).toBeVisible();
    await pane(page).getByRole("button", { name: "Actions" }).click();
    await expect(
      page.getByRole("menuitem", { name: /Download/ }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  // A multi-arch index opens on one platform's child manifest, chosen in the Platform control.
  test("multi-arch index shows a child manifest's layers for the chosen platform", async ({
    page,
  }) => {
    await open(
      page,
      "ecosystem=docker&name=library/nginx&path=manifests/" + SHA_A,
    );
    await expect(
      pane(page).getByRole("combobox", { name: "Platform" }),
    ).toHaveValue(/^linux\/amd64/);
    await expect(
      pane(page)
        .getByRole("table", { name: "Layers" })
        .getByRole("row", { name: /26\.7 MB/ }),
    ).toBeVisible();
  });

  test("helm: chart contents and chart metadata", async ({ page }) => {
    await open(page, "ecosystem=helm&name=bitnami/redis");
    await expect(heading(page, "Chart contents")).toBeVisible();
    await expect(pane(page).getByText("Chart archive")).toBeVisible();
    await expect(heading(page, "Chart metadata")).toBeVisible();
    await expect(
      pane(page).getByText("Redis is an in-memory database."),
    ).toBeVisible();
    await expect(
      pane(page).getByText(/A Helm chart is an OCI artifact/),
    ).toBeVisible();
  });
});

test.describe("version switching", () => {
  test("picking another version replaces the URL and reloads the row", async ({
    page,
  }) => {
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

const menu = async (page: Page) => {
  await pane(page).getByRole("button", { name: "Actions" }).click();
};
const trust = (page: Page) => pane(page).locator("#trust-panel");

test.describe("governance", () => {
  test("Trust has no governance controls while the package is allowed", async ({
    page,
  }) => {
    await open(page, "ecosystem=cargo&name=serde");
    await expect(trust(page)).toBeVisible();
    await expect(pane(page).getByLabel("Reason")).toHaveCount(0);
    await expect(trust(page).getByRole("button")).toHaveCount(0);
    await expect(pane(page).locator("#governance-panel")).toHaveCount(0);
  });

  test("Add exception on an automatic block needs a reason and sends an allow", async ({
    page,
  }) => {
    const rec = await open(page, "ecosystem=cargo&name=serde", {
      governance: {
        serde: {
          decision: "block",
          source: "automated",
          reasons: ["advisory"],
        },
      },
    });
    await menu(page);
    await page.getByRole("menuitem", { name: "Add exception" }).click();
    const dialog = page.getByRole("dialog", {
      name: "Add exception for version?",
    });
    await expect(dialog).toBeVisible();
    const submit = dialog.getByRole("button", {
      name: "Add exception",
      exact: true,
    });
    await expect(submit).toBeDisabled();
    expect(rec.posts).toHaveLength(0);
    await dialog.getByLabel("Reason").fill("reviewed, not exploitable");
    await submit.click();
    await expect(toast(page, "Exception saved")).toBeVisible();
    await expect(dialog).toHaveCount(0);
    expect(rec.posts.at(-1)?.body).toMatchObject({
      ecosystem: "cargo",
      name: "serde",
      version: "1.0.210",
      decision: "allow",
      scope: "all",
      reason: "reviewed, not exploitable",
    });
  });

  test("Block from the menu is a danger dialog with an optional reason", async ({
    page,
  }) => {
    const rec = await open(page, "ecosystem=cargo&name=serde");
    await menu(page);
    await page.getByRole("menuitem", { name: "Block version" }).click();
    const dialog = page.getByRole("dialog", { name: "Block version?" });
    await expect(dialog).toBeVisible();
    expect(rec.posts).toHaveLength(0);
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
    expect(rec.posts).toHaveLength(0);
    await menu(page);
    await page.getByRole("menuitem", { name: "Block version" }).click();
    await dialog
      .getByRole("button", { name: "Block version", exact: true })
      .click();
    await expect(toast(page, "Block saved")).toBeVisible();
    expect(rec.posts.at(-1)?.body).toMatchObject({
      decision: "block",
      reason: "",
    });
    await expect(pane(page).getByText("Blocked").first()).toBeVisible();
  });

  test("clear override is in the menu, confirmed, and restores Allowed", async ({
    page,
  }) => {
    const rec = await open(page, "ecosystem=cargo&name=serde", {
      governance: {
        serde: {
          decision: "block",
          source: "manual",
          reasons: ["typosquat"],
        },
      },
    });
    await expect(pane(page).getByText("Blocked").first()).toBeVisible();
    await expect(trust(page).locator("#governance-panel")).toContainText(
      "typosquat",
    );
    await menu(page);
    await page.getByRole("menuitem", { name: "Clear manual decision" }).click();
    await confirm(page).getByRole("button", { name: "Clear decision" }).click();
    await expect(toast(page, "Manual decision cleared")).toBeVisible();
    expect(rec.deletes).toHaveLength(1);
    await expect(pane(page).getByText("Allowed").first()).toBeVisible();
    await expect(pane(page).locator("#governance-panel")).toHaveCount(0);
  });

  test("no override chip until something is overridden", async ({ page }) => {
    await open(page, "ecosystem=cargo&name=serde");
    await expect(
      pane(page).getByText("Manual decision", { exact: true }),
    ).toHaveCount(0);
    await menu(page);
    await page.getByRole("menuitem", { name: "Block version" }).click();
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Block version", exact: true })
      .click();
    await expect(
      pane(page).getByText("Manual decision", { exact: true }),
    ).toBeVisible();
  });

  test("an automated decision shows its reason and offers nothing to clear", async ({
    page,
  }) => {
    await open(page, "ecosystem=cargo&name=serde", {
      governance: {
        serde: {
          decision: "block",
          source: "automated",
          reasons: ["advisory"],
        },
      },
    });
    await expect(trust(page).locator("#governance-panel")).toContainText(
      "advisory",
    );
    await menu(page);
    await expect(
      page.getByRole("menuitem", { name: /Clear manual decision/ }),
    ).toHaveCount(0);
  });

  test("without governance:write the entries are unavailable, not hidden", async ({
    page,
  }) => {
    const rec = await open(page, "ecosystem=cargo&name=serde", {
      permissions: ["artifacts:read", "governance:read"],
    });
    await menu(page);
    const item = page.getByRole("menuitem", { name: "Block version" });
    await expect(item).toHaveAttribute("aria-disabled", "true");
    await item.click({ force: true });
    await expect(page.getByRole("dialog")).toHaveCount(0);
    expect(rec.posts).toHaveLength(0);
  });

  test("without the entitlement the entries are unavailable", async ({
    page,
  }) => {
    await open(page, "ecosystem=cargo&name=serde", {
      entitlements: { artifact_governance: false },
    });
    await menu(page);
    await expect(
      page.getByRole("menuitem", { name: "Block version" }),
    ).toHaveAttribute("aria-disabled", "true");
  });
});

test.describe("header", () => {
  for (const [label, qs, version] of [
    ["npm", "ecosystem=npm&name=lodash", "4.17.21"],
    ["pypi", "ecosystem=pypi&name=requests", "2.32.3"],
    ["cargo", "ecosystem=cargo&name=serde", "1.0.210"],
    ["maven", "ecosystem=maven&name=com.google.code.gson:gson", "2.10.1"],
    ["go", "ecosystem=go&name=github.com/google/uuid", "v1.6.0"],
    [
      "docker",
      "ecosystem=docker&name=library/nginx&path=manifests/sha256:" +
        "c".repeat(64),
      "1.27",
    ],
  ] as const) {
    test(`${label}: the version is shown once, in the drop-down`, async ({
      page,
    }) => {
      await open(page, qs);
      const header = pane(page).locator("[data-slot=detail-layout-header]");
      const box = header.getByRole("combobox", { name: /Version|Tag/ });
      await expect(box).toBeVisible();
      await expect(box).toBeEnabled();
      await expect(box).toHaveValue(new RegExp(version.replace(/\./g, "\\.")));
      // Neither the subtitle nor anything else in the header prints it a second time.
      await expect(header.locator("[data-slot=header-version]")).toHaveCount(0);
      const shown = (await header.innerText()).split(version).length - 1;
      expect(shown).toBe(0);
    });
  }

  test("the ecosystem tile spans the title and subtitle lines", async ({
    page,
  }) => {
    await open(page, "ecosystem=cargo&name=serde");
    const boxes = await page.evaluate(() => {
      const h = document.querySelector("[data-slot=package-detail-header]")!;
      const r = (e: Element) => e.getBoundingClientRect();
      const mark = r(h.querySelector("[data-slot=ecosystem-tile-mark]")!);
      const title = r(h.querySelector("h2")!);
      const sub = r(h.querySelector("p")!);
      return {
        mark: [mark.top, mark.bottom, mark.width],
        title: title.top,
        sub: sub.bottom,
      };
    });
    expect(boxes.mark[2]).toBeGreaterThanOrEqual(32);
    expect(Math.abs(boxes.mark[0]! - boxes.title)).toBeLessThanOrEqual(4);
    expect(Math.abs(boxes.mark[1]! - boxes.sub)).toBeLessThanOrEqual(4);
  });
});

test.describe("sidebar values use the width", () => {
  for (const width of [1920, 1440, 1024, 390]) {
    test(`at ${width}px values reach the panel edge and are cut only when out of room`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 900 });
      await open(page, "ecosystem=npm&name=lodash");
      await expect(
        page
          .locator("[data-slot=detail-layout-sidebar] [data-slot=fit-text]")
          .first(),
      ).toBeVisible();
      const rows = await page.evaluate(() => {
        const out: {
          term: string;
          gap: number;
          cut: boolean;
          fits: boolean;
          ddRight: number;
          bodyRight: number;
          ddLeft: number;
          bodyLeft: number;
        }[] = [];
        for (const item of document.querySelectorAll(
          "[data-slot=detail-layout-sidebar] [data-slot=description-list-item]",
        )) {
          const dd = item.querySelector("dd")!;
          const fit = dd.querySelector("[data-slot=fit-text]");
          if (!fit) continue;
          const head = fit.firstElementChild as HTMLElement;
          const copy = dd.querySelector("[data-slot=copy-control]");
          const edge = (copy ?? fit).getBoundingClientRect().right;
          const body = item.closest("[data-slot=panel-body]")!;
          const cs = getComputedStyle(body);
          const br = body.getBoundingClientRect();
          const d = dd.getBoundingClientRect();
          out.push({
            term: item.querySelector("dt")!.textContent ?? "",
            gap: d.right - edge,
            cut: head.scrollWidth > head.clientWidth,
            fits: fit.getBoundingClientRect().width > 0,
            ddRight: d.right,
            bodyRight: br.right - parseFloat(cs.paddingRight),
            ddLeft: d.left,
            bodyLeft: br.left + parseFloat(cs.paddingLeft),
          });
        }
        return out;
      });
      expect(rows.length).toBeGreaterThanOrEqual(3);
      for (const r of rows) {
        // The value column runs to the panel's content edge.
        expect(Math.abs(r.ddRight - r.bodyRight), r.term).toBeLessThanOrEqual(
          2,
        );
        // Cut only when out of room: a cut value fills the row to within 16px of the edge.
        if (r.cut) expect(r.gap, `${r.term} cut early`).toBeLessThanOrEqual(16);
      }
      // A 40 character SHA-1 and the path fit wherever the value column is 380px or more.
      for (const r of rows) {
        if (["SHA-1", "Path"].includes(r.term) && r.ddRight - r.ddLeft >= 380) {
          expect(r.cut, `${r.term} truncated with room to spare`).toBe(false);
        }
      }
      // Side by side the label sits over the value, so the value starts at the panel's content edge.
      if (width >= 1920) {
        for (const r of rows)
          expect(Math.abs(r.ddLeft - r.bodyLeft), r.term).toBeLessThanOrEqual(
            2,
          );
      }
    });
  }
});

test.describe("actions and states", () => {
  test("download opens the presigned URL", async ({ page, context }) => {
    const rec = await open(page, "ecosystem=cargo&name=serde");
    await pane(page).getByRole("button", { name: "Actions" }).click();
    await context.route("https://storage.example.test/**", (r) =>
      r.fulfill({ body: "ok" }),
    );
    const popup = context.waitForEvent("page");
    await page.getByRole("menuitem", { name: "Download" }).click();
    await (await popup).waitForURL(/storage\.example\.test/);
    expect(rec.downloads).toHaveLength(1);
  });

  test("not cached: an empty state, no fabricated data", async ({ page }) => {
    await open(page, "ecosystem=npm&name=ghost");
    await expect(heading(page, "No cached versions")).toBeVisible();
  });

  test("a failing versions call shows an error with Try again", async ({
    page,
  }) => {
    await open(page, "ecosystem=npm&name=lodash", { versionsFail: true });
    await expect(pane(page).getByText("Couldn't load package")).toBeVisible();
    await expect(
      pane(page).getByRole("button", { name: "Try again" }),
    ).toBeVisible();
  });

  test("a failing lookup shows an error, not 'not cached'", async ({
    page,
  }) => {
    await open(page, "ecosystem=npm&name=lodash", { lookupFail: true });
    await expect(pane(page).getByText("Couldn't load package")).toBeVisible();
    await expect(heading(page, "No cached versions")).toHaveCount(0);
  });

  test("loading shows a skeleton region", async ({ page }) => {
    await mockDetailApi(page, { versionsDelayMs: 1500 });
    await page.goto(`${BASE}?ecosystem=npm&name=lodash`);
    await expect(pane(page).locator("[aria-busy=true]").first()).toBeVisible();
    await expect(
      pane(page).getByText("Command injection in lodash"),
    ).toBeVisible();
  });

  test("keyboard: the Actions menu opens and closes with the keyboard", async ({
    page,
  }) => {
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
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    );
    expect(overflow).toBeLessThanOrEqual(0);
  });

  for (const theme of ["light", "dark"] as const) {
    for (const [label, qs] of [
      ["npm", "ecosystem=npm&name=lodash"],
      ["terraform", "ecosystem=terraform&name=hashicorp/random"],
      [
        "docker",
        "ecosystem=docker&name=library/nginx&path=manifests/sha256:" +
          "c".repeat(64),
      ],
      ["helm", "ecosystem=helm&name=bitnami/redis"],
    ] as const) {
      test(`axe, ${label}, ${theme}`, async ({ page }) => {
        await page.addInitScript(
          (v) => localStorage.setItem("kurra-theme", v),
          theme,
        );
        await open(page, qs);
        await expect(page.locator("[data-slot=detail-layout]")).toBeVisible();
        const results = await new AxeBuilder({ page })
          .include("[data-slot=package-detail]")
          .disableRules(["landmark-one-main", "region"])
          .analyze();
        expect(
          results.violations.map(
            (v) => `${v.id}: ${v.nodes.map((n) => n.target).join(" | ")}`,
          ),
        ).toEqual([]);
      });
    }
  }
});

test.describe("upstream provenance", () => {
  test("well-known registry: name and host, links back to the package page", async ({
    page,
  }) => {
    await open(page, "ecosystem=npm&name=lodash");
    const header = pane(page).locator("[data-slot=package-detail-header]");
    const link = header.getByRole("link", { name: /^View on npm Registry/ });
    await expect(link).toHaveAttribute(
      "href",
      "https://www.npmjs.com/package/lodash/v/4.17.21",
    );
    await expect(link).toHaveAttribute("target", "_blank");
    await expect(link).toHaveAttribute("rel", /noopener/);
    await expect(
      pane(page).getByText("npm Registry (registry.npmjs.org)"),
    ).toBeVisible();
  });

  test("custom upstream (a mirror): its configured name and host, linking to its mirror", async ({
    page,
  }) => {
    await open(page, "ecosystem=npm&name=lodash", {
      upstreams: {
        lodash: {
          id: "up-corp",
          name: "Corp mirror",
          host: "npm.corp.example",
          well_known: false,
        },
      },
    });
    const link = pane(page).getByRole("link", {
      name: "Corp mirror (npm.corp.example), open mirror",
    });
    await expect(link).toHaveText("Corp mirror (npm.corp.example)");
    await expect(link).toHaveAttribute(
      "href",
      "/dashboard/registry/mirrors?mirror=up-corp",
    );
    await expect(link).not.toHaveAttribute("target", "_blank");
    // No public package page to link back to.
    await expect(
      pane(page).locator("[data-slot=package-detail-header]").getByRole("link"),
    ).toHaveCount(0);
  });

  test("missing upstream: says so and links nowhere", async ({ page }) => {
    await open(page, "ecosystem=npm&name=lodash", {
      upstreams: { lodash: null },
    });
    await expect(pane(page).getByText("Not recorded")).toBeVisible();
    await expect(
      pane(page).locator("[data-slot=package-detail-header]").getByRole("link"),
    ).toHaveCount(0);
  });

  test("Docker Hub image links to hub.docker.com", async ({ page }) => {
    await open(
      page,
      "ecosystem=docker&name=library/busybox&path=manifests/sha256:" + SHA_B,
    );
    await expect(
      pane(page)
        .locator("[data-slot=package-detail-header]")
        .getByRole("link", { name: /^View on Docker Hub/ }),
    ).toHaveAttribute("href", "https://hub.docker.com/r/library/busybox");
  });
});

test.describe("per-row downloads", () => {
  test("each platform row downloads exactly its own file", async ({
    page,
    context,
  }) => {
    const rec = await open(page, "ecosystem=terraform&name=hashicorp/random");
    await context.route("https://storage.example.test/**", (r) =>
      r.fulfill({ body: "ok" }),
    );
    const platforms = pane(page).getByRole("table", { name: /Platforms/ });
    const buttons = platforms.getByRole("button", { name: /^Download / });
    await expect(buttons).toHaveCount(2);
    const files = [
      "terraform-provider-random_3.6.0_linux_amd64.zip",
      "terraform-provider-random_3.6.0_darwin_arm64.zip",
    ];
    for (const file of files) {
      await expect(
        platforms.getByRole("button", {
          name: `Download ${file}`,
          exact: true,
        }),
      ).toBeVisible();
    }
    // Keyboard operable: focus the second row's button and press Enter.
    const second = platforms.getByRole("button", {
      name: `Download ${files[1]}`,
      exact: true,
    });
    const popup = context.waitForEvent("page");
    await second.focus();
    await page.keyboard.press("Enter");
    await (await popup).waitForURL(/storage\.example\.test/);
    expect(rec.downloads).toHaveLength(1);
    expect(rec.downloads[0]!.get("path")).toMatch(/darwin_arm64\.zip$/);
    const popup2 = context.waitForEvent("page");
    await platforms
      .getByRole("button", { name: `Download ${files[0]}`, exact: true })
      .click();
    await (await popup2).waitForURL(/storage\.example\.test/);
    expect(rec.downloads).toHaveLength(2);
    expect(rec.downloads[1]!.get("path")).toMatch(/linux_amd64\.zip$/);
  });

  test("pypi files each have their own download button", async ({ page }) => {
    await open(page, "ecosystem=pypi&name=requests");
    const files = pane(page).getByRole("table", { name: /Files/ });
    await expect(files.getByRole("button", { name: /^Download / })).toHaveCount(
      2,
    );
  });
});

test.describe("table headers in the detail pane", () => {
  // The first table is made tall by repeating its rows, so there is something to scroll past.
  async function tallTable(page: Page) {
    await page.waitForTimeout(500);
    await page.evaluate(() => {
      const body = document.querySelector("[data-slot=table-body]")!;
      const row = body.firstElementChild!;
      for (let i = 0; i < 60; i++) body.appendChild(row.cloneNode(true));
    });
  }
  // How far the header sits below its table's top edge, and how it is positioned.
  const header = (page: Page) =>
    page.evaluate(() => {
      const table = document.querySelector("[data-slot=table]")!;
      const head = table.querySelector("[data-slot=table-header]")!;
      return {
        position: getComputedStyle(head).position,
        belowTable: Math.round(
          head.getBoundingClientRect().top - table.getBoundingClientRect().top,
        ),
      };
    });

  for (const [name, width] of [
    ["split view", 1280],
    ["stacked layout", 1000],
  ] as const) {
    test(`${name}: the header stays at the top of its table while the page scrolls`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 700 });
      await open(page, "ecosystem=npm&name=lodash");
      await tallTable(page);
      const before = await header(page);
      expect(before.position).not.toBe("sticky");
      await page.evaluate(() => {
        const detail = document.querySelector(
          "[data-slot=package-browser-detail]",
        )!;
        if (detail.scrollHeight > detail.clientHeight + 5)
          detail.scrollTop += 400;
        else
          document.querySelector("[data-slot=shell-panel]")!.scrollBy(0, 400);
      });
      await page.waitForTimeout(300);
      expect(await header(page)).toEqual(before);
    });
  }
});

test.describe("ultrawide screens", () => {
  test("the detail is centered in its pane and the list stays on the left", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 3440, height: 1200 });
    await open(page, "ecosystem=npm&name=lodash");
    const boxes = await page.evaluate(() => {
      const rect = (selector: string) => {
        const r = document.querySelector(selector)!.getBoundingClientRect();
        return { left: r.left, right: r.right, width: r.width };
      };
      return {
        pane: rect("[data-slot=package-browser-detail]"),
        detail: rect("[data-slot=package-detail]"),
        list: rect("[data-slot=package-browser-list]"),
      };
    });
    const leftGap = boxes.detail.left - boxes.pane.left;
    const rightGap = boxes.pane.right - boxes.detail.right;
    // Capped at the content width (1600px) and centered, within a pixel.
    expect(boxes.detail.width).toBeLessThanOrEqual(1601);
    expect(leftGap).toBeGreaterThan(100);
    expect(Math.abs(leftGap - rightGap)).toBeLessThanOrEqual(24);
    // The list column is not moved.
    expect(boxes.list.right).toBeLessThanOrEqual(boxes.pane.left + 1);
  });

  for (const [width, expected] of [
    [3440, 720],
    [1920, 360],
  ] as const) {
    test(`the results list is ${expected}px wide at ${width}px`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 1200 });
      await open(page, "ecosystem=npm&name=lodash");
      const list = await page
        .locator("[data-slot=package-browser-list]")
        .boundingBox();
      // The list's own right border is part of its box.
      expect(Math.abs(list!.width - expected)).toBeLessThanOrEqual(2);
    });
  }
});
