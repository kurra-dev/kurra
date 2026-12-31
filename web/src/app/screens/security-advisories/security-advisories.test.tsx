import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { axe, renderWithProviders } from "@/test/render";
import { expectEveryColumnSortable } from "@/test/sortable";

import { retryPolicy } from "../../lib/query-client";
import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { SecurityAdvisoryRow } from "../../lib/types-advisories";
import {
  validateAdvisoriesSearch,
  type AdvisoriesSearch,
} from "./advisories-state";
import { SecurityAdvisories } from "./security-advisories";

// The copy these tests look for, written out so an accidental change to a message fails here.
const t = {
  tableLabel: "Cached versions with advisories",
  openPackageLabel: (pkg: string) => `${pkg}, package page`,
  notEvaluated: "Not evaluated",
  detailMatched: "Matched advisories",
  decisionsLockedTitle: "Decisions aren't shown",
  emptyTitle: "No cached versions with advisories",
  errorMessage:
    "Couldn't load security advisories. Something went wrong on the server. Try again.",
  noPermissionTitle: "You don't have access to security advisories",
  advisoryTableLabel: (pkg: string) => `Advisories for ${pkg}`,
  advisoryTruncated: (shown: number) =>
    shown === 1
      ? "Showing the most severe advisory. The package page lists all of them."
      : `Showing the ${shown} most severe advisories. The package page lists all of them.`,
  showAdvisories: (n: number) =>
    n === 1 ? "Show the advisory" : `Show ${n} advisories`,
  drawerPackageLink: "Package page",
  drawerDescription: (n: number) => `${n} known advisories, most severe first.`,
  drawerMissing:
    "No advisories are on file for this version in this tenant. It may no longer be cached, or its advisories may have been withdrawn.",
  matchingCount: (n: number) => `${n} matching versions`,
  knownAdvisoriesCount: (n: number) =>
    `across ${n.toLocaleString("en")} known advisories`,
  filterDecision: "Decision",
  filterSeverity: "Severity from",
  detailDigest: "Digest",
  detailPackagesAffected: "Packages affected",
  detailStale:
    "The advisory data changed since this image was checked; it is being checked again. These are the last results.",
};

const me: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["governance:read", "entitlements:read"],
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const row = (
  i: number,
  extra: Partial<SecurityAdvisoryRow> = {},
): SecurityAdvisoryRow => ({
  kind: "package",
  ecosystem: "npm",
  name: i === 0 ? "@scope/left-pad" : `pkg-${i}`,
  version: `1.${i}.0`,
  worst_severity: i % 2 ? "high" : "critical",
  advisory_count: i + 1,
  advisories: [],
  checked_at: "2026-09-29T10:00:00Z",
  ...extra,
});

interface World {
  rows?: SecurityAdvisoryRow[];
  status?: number;
  fail?: number;
  entitled?: boolean;
  /** The plan has manual governance decisions (artifact_governance). */
  governance?: boolean;
  verdicts?: unknown[];
  /** Answer with `meta.total`; otherwise as the server does when it could not count (a decision scan past its bound). */
  total?: boolean;
  /** Extra list meta, for example the EPSS and OSV dates. */
  meta?: Record<string, unknown>;
  /** What the row endpoint adds to a row, by name: its whole advisory list. */
  fullRows?: Record<string, Partial<SecurityAdvisoryRow>>;
}

function stubApi(world: World = {}) {
  let failures = world.fail ?? 0;
  const rows = world.rows ?? Array.from({ length: 3 }, (_, i) => row(i));
  const fn = vi.fn(async (input: string) => {
    const url = new URL(input, "http://x");
    const p = url.pathname;
    if (p.endsWith("/security/advisories/row")) {
      const q = url.searchParams;
      const match = rows.find(
        (r) =>
          r.ecosystem === q.get("ecosystem") &&
          r.name === q.get("name") &&
          r.version === q.get("version"),
      );
      return match
        ? json({
            data: { ...match, ...world.fullRows?.[match.name] },
            meta: {},
          })
        : json({ error: { code: "not_found", message: "none" } }, 404);
    }
    if (p.endsWith("/security/advisories")) {
      if (world.status)
        return json(
          { error: { code: "forbidden", message: "no" } },
          world.status,
        );
      if (failures > 0) {
        failures -= 1;
        return json(
          { error: { code: "internal_error", message: "boom" } },
          500,
        );
      }
      const limit = Number(url.searchParams.get("limit")) || 50;
      const from = Number(url.searchParams.get("cursor")?.slice(1)) || 0;
      const to = from + limit;
      return json({
        data: rows.slice(from, to),
        meta: {
          ...(world.total ? { total: rows.length } : {}),
          ...world.meta,
          multi_filter: true,
          has_more: to < rows.length,
          ...(to < rows.length ? { next_cursor: `c${to}` } : {}),
        },
      });
    }
    if (p.endsWith("/security/advisory-verdicts"))
      return json({ data: world.verdicts ?? [] });
    if (p.endsWith("/entitlements"))
      return json({
        advisory_block: world.entitled ?? false,
        artifact_governance: world.governance ?? false,
      });
    if (p.endsWith("/artifacts/governance")) return json({});
    return json({}, 404);
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

function Harness({
  initial = {},
  onChange,
  onOpenHref,
}: {
  initial?: AdvisoriesSearch;
  onChange?: (p: Partial<AdvisoriesSearch>) => void;
  onOpenHref?: (href: string) => void;
}) {
  const [search, setSearch] = useState<AdvisoriesSearch>(initial);
  return (
    <SecurityAdvisories
      search={search}
      onOpenHref={onOpenHref ?? (() => undefined)}
      onSearchChange={(patch) => {
        onChange?.(patch);
        setSearch((prev) => ({ ...prev, ...patch }));
      }}
    />
  );
}

function renderPage(props: Parameters<typeof Harness>[0] = {}, m: Me = me) {
  // The app's retry rule (one retry of a server error), with the pause shortened.
  const client = new QueryClient({
    defaultOptions: { queries: { retry: retryPolicy, retryDelay: 1 } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={m}>
        <Harness {...props} />
      </AuthProvider>
    </QueryClientProvider>,
    { toast: true },
  );
}

const calls = (fn: ReturnType<typeof stubApi>, suffix: string) =>
  fn.mock.calls
    .map(([u]) => new URL(u as string, "http://x"))
    .filter((u) => u.pathname.endsWith(suffix));

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("validateAdvisoriesSearch", () => {
  it("reads comma lists, keeps known values and drops malformed ones", () => {
    expect(
      validateAdvisoriesSearch({
        ecosystem: "npm,PyPI!,pypi",
        decision: "block,maybe,allow,block",
      }),
    ).toMatchObject({ ecosystem: "npm,pypi", decision: "block,allow" });
    expect(
      validateAdvisoriesSearch({
        ecosystem: "npm",
        min_severity: "high",
        decision: "not_evaluated",
        after: "c1",
        limit: "25",
        advisories: "npm|express|4.17.1",
      }),
    ).toEqual({
      ecosystem: "npm",
      min_severity: "high",
      decision: "not_evaluated",
      after: "c1",
      limit: 25,
      advisories: "npm|express|4.17.1",
    });
    expect(
      validateAdvisoriesSearch({
        min_severity: "nope",
        decision: "maybe",
        limit: "-3",
      }),
    ).toEqual({
      ecosystem: undefined,
      min_severity: undefined,
      decision: undefined,
      after: undefined,
      limit: undefined,
      advisories: undefined,
    });
  });
});

describe("table", () => {
  it("lists versions with severity, count, link to the package and Not evaluated without a decision", async () => {
    const fn = stubApi();
    renderPage();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    const link = await within(table).findByRole("link", {
      name: t.openPackageLabel("@scope/left-pad@1.0.0"),
    });
    expect(link.getAttribute("href")).toBe(
      "/dashboard/packages?ecosystem=npm&name=%40scope%2Fleft-pad&version=1.0.0",
    );
    expect(within(table).getAllByText("Critical").length).toBeGreaterThan(0);
    expect(within(table).getAllByText(t.notEvaluated)).toHaveLength(3);
    expect(
      calls(fn, "/security/advisories")[0]!.searchParams.get("limit"),
    ).toBe("50");
  });

  it("has a sort button on every column", async () => {
    stubApi();
    renderPage();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    await within(table).findByRole("link", {
      name: t.openPackageLabel("@scope/left-pad@1.0.0"),
    });
    expectEveryColumnSortable(table);
  });

  it("sorts the loaded versions by a column and reverses on a second click", async () => {
    stubApi();
    const { user } = renderPage();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    await within(table).findByRole("link", {
      name: t.openPackageLabel("@scope/left-pad@1.0.0"),
    });
    const packages = () =>
      within(table)
        .getAllByRole("link")
        .map((el) => el.textContent);
    expect(packages()).toEqual([
      "@scope/left-pad@1.0.0",
      "pkg-1@1.1.0",
      "pkg-2@1.2.0",
    ]);
    await user.click(within(table).getByRole("button", { name: "Advisories" }));
    expect(packages()).toEqual([
      "@scope/left-pad@1.0.0",
      "pkg-1@1.1.0",
      "pkg-2@1.2.0",
    ]);
    await user.click(within(table).getByRole("button", { name: "Advisories" }));
    expect(packages()).toEqual([
      "pkg-2@1.2.0",
      "pkg-1@1.1.0",
      "@scope/left-pad@1.0.0",
    ]);
    await user.click(
      within(table).getByRole("button", { name: "Highest severity" }),
    );
    // Lowest severity first: the two critical rows keep their order after the high one.
    expect(packages()).toEqual([
      "pkg-1@1.1.0",
      "@scope/left-pad@1.0.0",
      "pkg-2@1.2.0",
    ]);
  });

  it("a plain click on the package goes through onOpenHref", async () => {
    stubApi();
    const open = vi.fn();
    const { user } = renderPage({ onOpenHref: open });
    await user.click(
      await screen.findByRole("link", {
        name: t.openPackageLabel("@scope/left-pad@1.0.0"),
      }),
    );
    expect(open).toHaveBeenCalledWith(
      "/dashboard/packages?ecosystem=npm&name=%40scope%2Fleft-pad&version=1.0.0",
    );
  });

  it("shows a verdict pill when entitled, with the verdict's reasons in the row details", async () => {
    stubApi({
      entitled: true,
      rows: [row(0, { decision: "block" }), row(1, { decision: "allow" })],
      verdicts: [
        {
          ecosystem: "npm",
          name: "@scope/left-pad",
          version: "1.0.0",
          decision: "block",
          reasons: ["GHSA-aaaa-bbbb"],
          matched_advisory_ids: ["GHSA-aaaa-bbbb"],
          evaluated_at: "2026-09-29T10:00:00Z",
        },
      ],
    });
    const { user } = renderPage();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    expect(await within(table).findByText("Blocked")).toBeInTheDocument();
    expect(within(table).getByText("Allowed")).toBeInTheDocument();
    // The pill carries no reason; the verdict's reasons are in the row's details.
    expect(within(table).queryByText(/GHSA-aaaa-bbbb/)).not.toBeInTheDocument();
    await user.click(
      (await screen.findAllByRole("button", { name: /^Show details for/ }))[0]!,
    );
    expect(await screen.findByText(t.detailMatched)).toBeInTheDocument();
    expect(
      (await screen.findAllByText(/GHSA-aaaa-bbbb/)).length,
    ).toBeGreaterThan(0);
    expect(screen.queryByText(t.decisionsLockedTitle)).not.toBeInTheDocument();
  });

  it("lists a container image by its short digest, without a block action, with its packages in the details", async () => {
    const digest =
      "sha256:4a9bf53aa85c0123456789abcdef0123456789abcdef0123456789abcdef0123";
    stubApi({
      governance: true,
      rows: [
        row(1, {
          kind: "image",
          ecosystem: "docker",
          name: "aquasecurity/trivy",
          version: digest,
          advisory_count: 289,
          package_count: 425,
          fixable_count: 280,
          stale: true,
          advisories: [
            {
              id: "CVE-2026-4738",
              title: "Heap overflow",
              severity: "critical",
              url: "https://osv.dev/vulnerability/CVE-2026-4738",
              packages: [
                {
                  purl: "pkg:apk/alpine/libcrypto3@3.3.2-r1?distro=alpine-3.20.3",
                  name: "libcrypto3",
                  version: "3.3.2-r1",
                  fixed_in: "3.3.3-r0",
                },
              ],
            },
          ],
        }),
      ],
    });
    const { user } = renderPage();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    const link = await within(table).findByRole("link", {
      name: t.openPackageLabel("aquasecurity/trivy@sha256:4a9bf53aa85c"),
    });
    expect(link.getAttribute("href")).toBe(
      `/dashboard/packages?ecosystem=docker&name=aquasecurity%2Ftrivy&path=${encodeURIComponent(`manifests/${digest}`)}`,
    );
    expect(
      within(table).queryByRole("button", { name: /actions/i }),
    ).not.toBeInTheDocument();
    await user.click(
      (await screen.findAllByRole("button", { name: /^Show details for/ }))[0]!,
    );
    expect(await screen.findByText(t.detailDigest)).toBeInTheDocument();
    expect(screen.getByText(digest)).toBeInTheDocument();
    expect(screen.getByText(t.detailPackagesAffected)).toBeInTheDocument();
    expect(screen.getByText("425")).toBeInTheDocument();
    expect(screen.getByText("280")).toBeInTheDocument();
    expect(screen.getByText(t.detailStale)).toBeInTheDocument();
    // The advisories are in the drawer, not the row.
    expect(
      document.querySelector('[data-slot="advisory-packages"]'),
    ).toBeNull();
    await user.click(
      screen.getByRole("button", { name: t.showAdvisories(289) }),
    );
    const drawer = await screen.findByRole("dialog", {
      name: "aquasecurity/trivy@sha256:4a9bf53aa85c",
    });
    expect(within(drawer).getByText(t.detailStale)).toBeInTheDocument();
    expect(
      within(drawer).getByRole("link", { name: t.drawerPackageLink }),
    ).toHaveAttribute(
      "href",
      `/dashboard/packages?ecosystem=docker&name=aquasecurity%2Ftrivy&path=${encodeURIComponent(`manifests/${digest}`)}`,
    );
    // Each advisory says which package inside the image it affects and what fixes it.
    const packages = drawer.querySelector('[data-slot="advisory-packages"]');
    expect(packages).toHaveTextContent("libcrypto3 3.3.2-r1");
    expect(packages).toHaveTextContent("Fixed in 3.3.3-r0");
    expect(within(drawer).getByText("Heap overflow")).toBeInTheDocument();
    expect(
      within(drawer).getByText(t.advisoryTruncated(1)),
    ).toBeInTheDocument();
  });

  it("blocks a version from the row menu with a reason", async () => {
    const fn = stubApi({ governance: true });
    const { user } = renderPage(
      {},
      { ...me, permissions: [...me.permissions, "governance:write"] },
    );
    await user.click(
      (
        await screen.findAllByRole("button", {
          name: /@scope\/left-pad@1\.0\.0/,
        })
      ).find((b) => b.getAttribute("aria-haspopup") === "menu")!,
    );
    await user.click(
      await screen.findByRole("menuitem", { name: "Block this version" }),
    );
    await user.type(
      await screen.findByRole("textbox"),
      "exploited in the wild",
    );
    await user.click(screen.getByRole("button", { name: "Block version" }));
    await waitFor(() => {
      const post = fn.mock.calls.find(([u]) =>
        String(u).endsWith("/artifacts/governance"),
      );
      expect(post).toBeDefined();
      const init = (post as unknown as [string, RequestInit])[1];
      expect(JSON.parse(init.body as string)).toEqual({
        ecosystem: "npm",
        name: "@scope/left-pad",
        version: "1.0.0",
        decision: "block",
        reason: "exploited in the wild",
      });
    });
  });

  it("marks the row's block action unavailable without governance:write", async () => {
    stubApi({ governance: true });
    const { user } = renderPage();
    await user.click(
      (
        await screen.findAllByRole("button", {
          name: /@scope\/left-pad@1\.0\.0/,
        })
      ).find((b) => b.getAttribute("aria-haspopup") === "menu")!,
    );
    expect(
      await screen.findByRole("menuitem", { name: /Block this version/ }),
    ).toHaveAttribute("aria-disabled", "true");
  });

  it("says decisions are not shown when the plan has no advisory blocking", async () => {
    stubApi({ entitled: false });
    renderPage();
    expect(await screen.findByText(t.decisionsLockedTitle)).toBeInTheDocument();
  });

  it("shows the empty state, an error with Try again, and a forbidden state", async () => {
    stubApi({ rows: [] });
    const first = renderPage();
    expect(await screen.findByText(t.emptyTitle)).toBeInTheDocument();
    first.unmount();

    const fn = stubApi({ fail: 2 });
    const { user } = renderPage();
    expect(
      await screen.findByText(t.errorMessage, {}, { timeout: 3000 }),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect((await screen.findAllByText("Critical")).length).toBeGreaterThan(0);
    expect(calls(fn, "/security/advisories")).toHaveLength(3);
  });

  it("is unavailable without governance:read and does not call the API", async () => {
    const fn = stubApi();
    renderPage({}, { ...me, permissions: [] });
    expect(await screen.findByText(t.noPermissionTitle)).toBeInTheDocument();
    expect(calls(fn, "/security/advisories")).toHaveLength(0);
  });

  it("shows the forbidden state when the API answers 403", async () => {
    stubApi({ status: 403 });
    renderPage();
    expect(await screen.findByText(t.noPermissionTitle)).toBeInTheDocument();
  });

  it("has no axe violations", async () => {
    stubApi();
    const { container } = renderPage();
    await screen.findAllByText("Critical");
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("exploit likelihood", () => {
  const epss = (
    probability: number,
    tier: "very_high" | "high" | "moderate" | "low" | "very_low",
  ) => ({
    cve: "CVE-2026-1234",
    probability,
    percentile: 0.98,
    tier,
    score_date: "2026-10-22",
  });
  const rows = () => [
    row(0),
    row(1, { worst_epss: epss(0.3, "moderate") }),
    row(2, { worst_epss: epss(0.95, "very_high") }),
  ];

  it("shows the worst score as a pill and No EPSS score where there is none", async () => {
    stubApi({ rows: rows() });
    renderPage();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    expect(await within(table).findByText("95%")).toBeInTheDocument();
    expect(within(table).getByText("30%")).toBeInTheDocument();
    expect(within(table).getAllByText("No EPSS score")).toHaveLength(1);
    expect(within(table).queryByText("0%")).toBeNull();
  });

  it("sorts by exploit likelihood with the unscored row last in both directions", async () => {
    stubApi({ rows: rows() });
    const { user } = renderPage();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    await within(table).findByText("95%");
    const packages = () =>
      within(table)
        .getAllByRole("link")
        .map((el) => el.textContent);
    const header = () =>
      within(table).getByRole("button", { name: "Exploit likelihood" });
    await user.click(header());
    expect(packages()).toEqual([
      "pkg-1@1.1.0",
      "pkg-2@1.2.0",
      "@scope/left-pad@1.0.0",
    ]);
    await user.click(header());
    expect(packages()).toEqual([
      "pkg-2@1.2.0",
      "pkg-1@1.1.0",
      "@scope/left-pad@1.0.0",
    ]);
  });

  it("explains the reading in the row detail: narrative, tier meaning and action, how bad and how likely", async () => {
    stubApi({ rows: rows() });
    const { user } = renderPage();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    await within(table).findByText("95%");
    await user.click(
      (await screen.findAllByRole("button", { name: /^Show details for/ }))[2]!,
    );
    const detail = await screen.findByRole("region", {
      name: "Exploit likelihood",
    });
    expect(detail).toHaveTextContent(
      "The estimated chance of CVE-2026-1234 being exploited in the next 30 days is 95%. That is more likely than 98% of tracked vulnerabilities.",
    );
    expect(detail).toHaveTextContent("Very high likelihood of exploitation");
    expect(detail).toHaveTextContent("Fix first.");
    expect(detail).toHaveTextContent("How bad");
    expect(detail).toHaveTextContent("How likely");
    expect(detail).toHaveTextContent("Patch first");
  });

  it("says no score in the row detail and offers no priority line", async () => {
    stubApi({ rows: rows() });
    const { user } = renderPage();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    await within(table).findByText("95%");
    await user.click(
      (await screen.findAllByRole("button", { name: /^Show details for/ }))[0]!,
    );
    const detail = await screen.findByRole("region", {
      name: "Exploit likelihood",
    });
    expect(detail).toHaveTextContent("No EPSS score");
    expect(
      detail.querySelector("[data-slot=likelihood-impact-priority]"),
    ).toBeNull();
  });

  it("credits FIRST with the score date and the advisory data's date, with no stale note when recent", async () => {
    const recent = new Date().toISOString();
    stubApi({
      rows: rows(),
      meta: {
        epss_as_of: recent.slice(0, 10),
        epss_synced_at: recent,
        osv_checked_at: recent,
      },
    });
    renderPage();
    const footer = await screen.findByText(/EPSS scores from/);
    const p = footer.closest("[data-slot=epss-footer]")!;
    expect(
      within(p as HTMLElement).getByRole("link", { name: /FIRST\.org/ }),
    ).toHaveAttribute("href", "https://www.first.org/epss");
    expect(p).toHaveTextContent("Advisory data as of");
    expect(p.querySelector("[data-slot=epss-footer-stale]")).toBeNull();
  });

  it("adds a note when the data is older than three days", async () => {
    stubApi({
      rows: rows(),
      meta: {
        epss_as_of: "2020-01-01",
        epss_synced_at: "2020-01-01T00:00:00Z",
        osv_checked_at: "2020-01-01T00:00:00Z",
      },
    });
    renderPage();
    expect(
      await screen.findByText("Data may be out of date."),
    ).toBeInTheDocument();
  });

  it("shows no source line when neither date is known", async () => {
    stubApi({ rows: rows() });
    renderPage();
    await screen.findByRole("table", { name: t.tableLabel });
    expect(document.querySelector("[data-slot=epss-footer]")).toBeNull();
  });
});

describe("advisories, total and decision filter", () => {
  const withAdvisories = row(0, {
    advisory_count: 12,
    advisories: [
      {
        id: "1099",
        title: "Prototype pollution",
        url: "https://github.com/advisories/GHSA-1",
        severity: "critical",
      },
      { id: "1100", title: "No link here", severity: "low" },
    ],
  });

  it("keeps the advisories out of the expanded row and offers a button that opens them in a drawer", async () => {
    stubApi({ rows: [withAdvisories] });
    const changes: Partial<AdvisoriesSearch>[] = [];
    const { user } = renderPage({ onChange: (p) => changes.push(p) });
    await user.click(
      (await screen.findAllByRole("button", { name: /^Show details for/ }))[0]!,
    );
    const detail = document.querySelector<HTMLElement>(
      '[data-slot="table-row-detail"]',
    )!;
    expect(within(detail).queryByRole("table")).toBeNull();
    expect(within(detail).queryByText("Prototype pollution")).toBeNull();
    expect(screen.queryByRole("dialog")).toBeNull();

    await user.click(
      within(detail).getByRole("button", { name: t.showAdvisories(12) }),
    );
    expect(changes).toContainEqual({ advisories: "npm|@scope/left-pad|1.0.0" });
    const drawer = await screen.findByRole("dialog", {
      name: "@scope/left-pad@1.0.0",
    });
    expect(within(drawer).getByText(t.drawerDescription(12))).toBeVisible();
    const list = within(drawer).getByRole("list", {
      name: t.advisoryTableLabel("@scope/left-pad@1.0.0"),
    });
    const link = within(list).getByRole("link", {
      name: /Prototype pollution/,
    });
    expect(link.getAttribute("href")).toBe(
      "https://github.com/advisories/GHSA-1",
    );
    expect(link.getAttribute("target")).toBe("_blank");
    expect(link.getAttribute("rel")).toContain("noopener");
    expect(within(list).getByText("No link here")).toBeInTheDocument();
    expect(
      within(drawer).getByText(t.advisoryTruncated(2)),
    ).toBeInTheDocument();
    // Each advisory opens its own CVSS detail inside the drawer.
    await user.click(
      within(drawer).getAllByRole("button", { name: /^Show details for/ })[0]!,
    );
    expect(
      drawer.querySelector('[data-slot="advisory-detail"]'),
    ).not.toBeNull();
  });

  it("goes to the package page from the drawer through onOpenHref", async () => {
    stubApi({ rows: [withAdvisories] });
    const open = vi.fn();
    const { user } = renderPage({
      initial: { advisories: "npm|@scope/left-pad|1.0.0" },
      onOpenHref: open,
    });
    const drawer = await screen.findByRole("dialog", {
      name: "@scope/left-pad@1.0.0",
    });
    await user.click(
      within(drawer).getByRole("link", { name: t.drawerPackageLink }),
    );
    expect(open).toHaveBeenCalledWith(
      "/dashboard/packages?ecosystem=npm&name=%40scope%2Fleft-pad&version=1.0.0",
    );
  });

  it("opens from the URL and closes with Close or Escape, clearing the URL", async () => {
    stubApi({ rows: [withAdvisories] });
    const changes: Partial<AdvisoriesSearch>[] = [];
    const { user } = renderPage({
      initial: { advisories: "npm|@scope/left-pad|1.0.0" },
      onChange: (p) => changes.push(p),
    });
    const drawer = await screen.findByRole("dialog", {
      name: "@scope/left-pad@1.0.0",
    });
    await user.click(within(drawer).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(changes).toContainEqual({ advisories: undefined });

    await user.click(
      (await screen.findAllByRole("button", { name: /^Show details for/ }))[0]!,
    );
    await user.click(
      screen.getByRole("button", { name: t.showAdvisories(12) }),
    );
    await screen.findByRole("dialog");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("says so when the URL's row has no advisories on file for this tenant", async () => {
    stubApi({ rows: [withAdvisories] });
    renderPage({ initial: { advisories: "npm|gone|9.9.9" } });
    const drawer = await screen.findByRole("dialog");
    expect(await within(drawer).findByText(t.drawerMissing)).toBeVisible();
  });

  it("reads every advisory of the row, not only the few the list carries", async () => {
    const many = Array.from({ length: 30 }, (_, i) => ({
      id: `GHSA-many-${i}`,
      title: `Advisory number ${i}`,
      severity: "high",
    }));
    const fn = stubApi({
      rows: [withAdvisories],
      fullRows: {
        [withAdvisories.name]: { advisories: many, advisory_count: 30 },
      },
    });
    renderPage({
      initial: { advisories: `npm|${withAdvisories.name}|1.0.0` },
    });
    const drawer = await screen.findByRole("dialog");
    expect(
      await within(drawer).findByText("Advisory number 0"),
    ).toBeInTheDocument();
    expect(within(drawer).getByText(/of 30/)).toBeInTheDocument();
    const row = calls(fn, "/security/advisories/row")[0]!.searchParams;
    expect([row.get("ecosystem"), row.get("name"), row.get("version")]).toEqual(
      ["npm", withAdvisories.name, "1.0.0"],
    );
  });

  it("closes the drawer when a filter changes", async () => {
    stubApi({ rows: [withAdvisories] });
    const changes: Partial<AdvisoriesSearch>[] = [];
    const { user } = renderPage({
      initial: { advisories: "npm|@scope/left-pad|1.0.0" },
      onChange: (p) => changes.push(p),
    });
    await screen.findByRole("dialog");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await user.click(
      await screen.findByRole("combobox", { name: t.filterSeverity }),
    );
    await user.click(await screen.findByRole("option", { name: "High" }));
    expect(changes.at(-1)).toMatchObject({
      min_severity: "high",
      advisories: undefined,
    });
  });

  it("does not render a non-http advisory url as a link", async () => {
    stubApi({
      rows: [
        row(0, {
          advisories: [{ id: "7", title: "Bad", url: "javascript:alert(1)" }],
        }),
      ],
    });
    renderPage({ initial: { advisories: "npm|@scope/left-pad|1.0.0" } });
    const drawer = await screen.findByRole("dialog");
    expect(await within(drawer).findByText("Bad")).toBeInTheDocument();
    expect(within(drawer).queryByRole("link", { name: /Bad/ })).toBeNull();
  });

  it("has no axe violations with the drawer open", async () => {
    stubApi({ rows: [withAdvisories] });
    renderPage({ initial: { advisories: "npm|@scope/left-pad|1.0.0" } });
    await screen.findByRole("dialog", { name: "@scope/left-pad@1.0.0" });
    expect(await axe(document.body)).toHaveNoViolations();
  });

  it("shows the total when the server returns it and nothing when it does not", async () => {
    stubApi({ total: true });
    const first = renderPage();
    expect(await screen.findByText(t.matchingCount(3))).toBeInTheDocument();
    first.unmount();
    stubApi({});
    renderPage();
    await screen.findAllByText("Critical");
    expect(screen.queryByText(/matching version/)).toBeNull();
  });

  it("compares the total with the known advisories when the server counts them", async () => {
    stubApi({ total: true, meta: { known_advisories: 521058 } });
    renderPage();
    expect(
      await screen.findByText(
        `${t.matchingCount(3)} ${t.knownAdvisoriesCount(521058)}`,
      ),
    ).toBeInTheDocument();
  });

  // The shared multi-select applies when its popup closes (MSL-06).
  async function pick(
    user: ReturnType<typeof renderPage>["user"],
    filter: string,
    ...labels: string[]
  ) {
    await user.click(await screen.findByRole("combobox", { name: filter }));
    for (const label of labels) {
      const options = await screen.findAllByRole("option");
      await user.click(options.find((o) => o.textContent?.includes(label))!);
    }
    await user.keyboard("{Escape}");
  }

  it("offers the Decision filter when entitled, sends it and writes it to the URL state", async () => {
    const fn = stubApi({ entitled: true });
    const changes: Partial<AdvisoriesSearch>[] = [];
    const { user } = renderPage({ onChange: (p) => changes.push(p) });
    await screen.findAllByText("Critical");
    await pick(user, t.filterDecision, "Blocked");
    expect(changes.at(-1)).toEqual({ decision: "block", after: undefined });
    await waitFor(() =>
      expect(
        calls(fn, "/security/advisories").some(
          (u) => u.searchParams.get("decision") === "block",
        ),
      ).toBe(true),
    );
    expect(
      screen.getByRole("button", { name: /Remove.*Decision: Blocked/ }),
    ).toBeInTheDocument();
  });

  it("combines several decisions and ecosystems: repeated params, one chip per value, a chip removes one value", async () => {
    const fn = stubApi({ entitled: true });
    const changes: Partial<AdvisoriesSearch>[] = [];
    const { user } = renderPage({
      initial: { ecosystem: "npm,pypi" },
      onChange: (p) => changes.push(p),
    });
    await screen.findAllByText("Critical");
    await pick(user, t.filterDecision, "Blocked", "Not evaluated");
    expect(changes.at(-1)).toEqual({
      decision: "block,not_evaluated",
      after: undefined,
    });
    await waitFor(() => {
      const u = calls(fn, "/security/advisories").at(-1)!;
      expect(u.searchParams.getAll("decision")).toEqual([
        "block",
        "not_evaluated",
      ]);
      expect(u.searchParams.getAll("ecosystem")).toEqual(["npm", "pypi"]);
    });
    for (const chip of [
      /Remove.*Ecosystem: npm/,
      /Remove.*Ecosystem: PyPI/,
      /Remove.*Decision: Blocked/,
      /Remove.*Decision: Not evaluated/,
    ])
      expect(screen.getByRole("button", { name: chip })).toBeInTheDocument();
    await user.click(
      screen.getByRole("button", { name: /Remove.*Decision: Blocked/ }),
    );
    expect(changes.at(-1)).toEqual({
      decision: "not_evaluated",
      after: undefined,
    });
  });

  it("sends every value of a multi-value filter in one request", async () => {
    const fn = stubApi({ entitled: true });
    renderPage({ initial: { ecosystem: "npm,pypi", decision: "block,allow" } });
    await screen.findAllByText("Critical");
    const urls = calls(fn, "/security/advisories");
    expect(urls).toHaveLength(1);
    expect(urls[0]!.searchParams.getAll("ecosystem")).toEqual(["npm", "pypi"]);
    expect(urls[0]!.searchParams.getAll("decision")).toEqual([
      "block",
      "allow",
    ]);
  });

  it("hides the Decision filter without advisory blocking", async () => {
    stubApi({ entitled: false });
    renderPage();
    await screen.findByText(t.decisionsLockedTitle);
    expect(
      screen.queryByRole("combobox", { name: t.filterDecision }),
    ).toBeNull();
  });
});

describe("filters and paging", () => {
  it("sends the URL's filters as server params and shows a chip that removes one", async () => {
    const fn = stubApi();
    const changes: Partial<AdvisoriesSearch>[] = [];
    const { user } = renderPage({
      initial: { ecosystem: "npm", min_severity: "high" },
      onChange: (p) => changes.push(p),
    });
    await screen.findAllByText("Critical");
    const q = calls(fn, "/security/advisories")[0]!.searchParams;
    expect(q.get("ecosystem")).toBe("npm");
    expect(q.get("min_severity")).toBe("high");
    await user.click(
      screen.getByRole("button", { name: /Remove.*Severity from: High/ }),
    );
    expect(changes.at(-1)).toEqual({
      min_severity: undefined,
      after: undefined,
    });
    await waitFor(() =>
      expect(
        calls(fn, "/security/advisories").some(
          (u) => !u.searchParams.has("min_severity"),
        ),
      ).toBe(true),
    );
  });

  it("writes the chosen minimum severity to the URL state and drops the cursor", async () => {
    stubApi();
    const changes: Partial<AdvisoriesSearch>[] = [];
    const { user } = renderPage({ onChange: (p) => changes.push(p) });
    await screen.findAllByText("Critical");
    await user.click(screen.getByRole("combobox", { name: t.filterSeverity }));
    await user.click(await screen.findByRole("option", { name: "Moderate" }));
    expect(changes.at(-1)).toEqual({
      min_severity: "moderate",
      after: undefined,
    });
  });

  it("pages with the cursor and writes it to the URL state", async () => {
    const fn = stubApi({
      rows: Array.from({ length: 30 }, (_, i) => row(i)),
    });
    const changes: Partial<AdvisoriesSearch>[] = [];
    const { user } = renderPage({
      initial: { limit: 25 },
      onChange: (p) => changes.push(p),
    });
    await screen.findAllByText("Critical");
    await user.click(screen.getByRole("button", { name: "Next page" }));
    expect(changes.at(-1)).toEqual({ after: "c25" });
    await waitFor(() =>
      expect(
        calls(fn, "/security/advisories").some(
          (u) => u.searchParams.get("cursor") === "c25",
        ),
      ).toBe(true),
    );
    // 25 rows, each with a tooltip, take close to the default 5s in jsdom.
  }, 20_000);
});

describe("known exploited", () => {
  const entry = (cve: string, ransomware = false) => ({
    cve,
    vulnerability_name: "JQuery Cross-Site Scripting (XSS) Vulnerability",
    vendor_project: "JQuery",
    product: "JQuery",
    date_added: "2025-01-23",
    due_date: "2025-02-13",
    required_action: "Apply mitigations per vendor instructions.",
    known_ransomware_use: ransomware,
    reference_urls: [
      "https://nvd.nist.gov/vuln/detail/CVE-2020-11023",
      "javascript:alert(1)",
    ],
  });
  const epss = {
    cve: "CVE-2026-1234",
    probability: 0.95,
    percentile: 0.98,
    tier: "very_high" as const,
    score_date: "2026-10-22",
  };
  // Row 0 has neither signal, row 1 a likelihood only, row 2 a plain entry, row 3 a ransomware-linked one with no score.
  const rows = () => [
    row(0),
    row(1, { worst_epss: epss }),
    row(2, {
      worst_kev: entry("CVE-2020-11023"),
      kev_count: 1,
      kev_ransomware: false,
    }),
    row(3, {
      worst_kev: entry("CVE-2021-44228", true),
      kev_count: 2,
      kev_ransomware: true,
    }),
  ];
  const meta = {
    kev_as_of: "2026-10-23",
    kev_synced_at: new Date().toISOString(),
  };

  it("shows the badge only on the rows that have an entry", async () => {
    stubApi({ rows: rows() });
    renderPage();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    await within(table).findAllByText("Known exploited (CISA)");
    expect(within(table).getAllByText("Known exploited (CISA)")).toHaveLength(
      2,
    );
    expect(table).not.toHaveTextContent("Not on KEV");
  });

  it("ranks ransomware-linked entries first, then plain ones, then likelihood-only, neither last, both ways", async () => {
    stubApi({ rows: rows() });
    const { user } = renderPage();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    await within(table).findAllByText("Known exploited (CISA)");
    const packages = () =>
      within(table)
        .getAllByRole("link")
        .map((el) => el.textContent);
    // The header keeps its name: the likelihood column is now the exploit-signals column.
    const header = () =>
      within(table).getByRole("button", { name: "Exploit likelihood" });
    await user.click(header());
    expect(packages()).toEqual([
      "pkg-1@1.1.0",
      "pkg-2@1.2.0",
      "pkg-3@1.3.0",
      "@scope/left-pad@1.0.0",
    ]);
    await user.click(header());
    expect(packages()).toEqual([
      "pkg-3@1.3.0",
      "pkg-2@1.2.0",
      "pkg-1@1.1.0",
      "@scope/left-pad@1.0.0",
    ]);
  });

  it("gives the row detail CISA's facts, a safe link only, and Patch first with its reason", async () => {
    stubApi({ rows: rows() });
    const { user } = renderPage();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    await within(table).findAllByText("Known exploited (CISA)");
    await user.click(
      (await screen.findAllByRole("button", { name: /^Show details for/ }))[2]!,
    );
    const detail = await screen.findByRole("region", {
      name: "Known exploited (CISA)",
    });
    expect(detail).toHaveTextContent("CVE-2020-11023");
    expect(detail).toHaveTextContent("On CISA's list since");
    expect(detail).toHaveTextContent("Jan 23, 2025");
    expect(detail).toHaveTextContent("Required action (CISA)");
    expect(detail).toHaveTextContent(
      "CISA's due date for US federal agencies: Feb 13, 2025",
    );
    expect(
      within(detail).getByRole("link", { name: /nvd\.nist\.gov/ }),
    ).toHaveAttribute(
      "href",
      "https://nvd.nist.gov/vuln/detail/CVE-2020-11023",
    );
    expect(detail.querySelector('a[href^="javascript"]')).toBeNull();
    expect(detail).toHaveTextContent(
      "The package page shows the catalogue entry of each advisory.",
    );
    const exploit = await screen.findByRole("region", {
      name: "Exploit likelihood",
    });
    expect(exploit).toHaveTextContent("Patch first");
    expect(exploit).toHaveTextContent(
      "Listed as exploited in the wild by CISA.",
    );
  });

  it("says the ransomware link in the row detail", async () => {
    stubApi({ rows: rows() });
    const { user } = renderPage();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    await within(table).findAllByText("Known exploited (CISA)");
    await user.click(
      (await screen.findAllByRole("button", { name: /^Show details for/ }))[3]!,
    );
    expect(
      await screen.findByText("Known to be used in ransomware campaigns."),
    ).toBeInTheDocument();
  });

  it("credits CISA and dates the catalogue under the table when the meta has it", async () => {
    stubApi({ rows: rows(), meta });
    renderPage();
    await screen.findByRole("table", { name: t.tableLabel });
    expect(await screen.findByText(/KEV catalog from/)).toHaveTextContent(
      /KEV catalog from CISA.*, as of Oct 23, 2026, matched by CVE id\./,
    );
  });

  it("shows no catalogue line and no badge when the API sent no KEV fields", async () => {
    stubApi({ rows: [row(0), row(1, { worst_epss: epss })] });
    renderPage();
    const table = await screen.findByRole("table", { name: t.tableLabel });
    await within(table).findByText("95%");
    expect(screen.queryByText(/KEV catalog from/)).toBeNull();
    expect(within(table).queryByText("Known exploited (CISA)")).toBeNull();
  });
});
