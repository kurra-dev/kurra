import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";
import { untranslatedText } from "@/test/pseudo";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type { SecurityAdvisoryRow } from "../../lib/types-advisories";
import type { AdvisoriesSearch } from "./advisories-state";
import { SecurityAdvisories } from "./security-advisories";

const me: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["governance:read"],
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

const rows: SecurityAdvisoryRow[] = [
  {
    kind: "package",
    ecosystem: "npm",
    name: "express",
    version: "4.17.1",
    worst_severity: "moderate",
    advisory_count: 12,
    checked_at: "2026-09-29T10:00:00Z",
    decision: "block",
    advisories: [
      {
        id: "1096482",
        title: "Cross-site Scripting in Express",
        url: "https://github.com/advisories/GHSA-wc9g-mqfw-jrwm",
        severity: "moderate",
        aliases: ["GHSA-wc9g-mqfw-jrwm", "CVE-2024-29041"],
        vulnerable_versions: ">=1.0.0 <1.11.1 || >=2.0.0 <2.1.0",
        cwes: ["CWE-79"],
        cvss: {
          version: "3.1",
          vector: "CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N",
        },
        published: "2024-03-25T21:12:00Z",
      },
      { id: "5", title: "Old row", severity: "low" },
    ],
  },
];

function stubApi(world: {
  rows?: SecurityAdvisoryRow[];
  fail?: boolean;
  entitled?: boolean;
}) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const url = new URL(input, "http://x");
      const p = url.pathname;
      if (p.endsWith("/security/advisories/row")) {
        const match = (world.rows ?? rows).find(
          (r) =>
            r.name === url.searchParams.get("name") &&
            r.version === url.searchParams.get("version"),
        );
        return match
          ? json({ data: match, meta: {} })
          : json({ error: { code: "not_found", message: "x" } }, 404);
      }
      if (p.endsWith("/security/advisories")) {
        if (world.fail)
          return json({ error: { code: "internal_error", message: "x" } }, 500);
        return json({
          data: world.rows ?? rows,
          meta: {
            total: (world.rows ?? rows).length,
            multi_filter: true,
            has_more: false,
          },
        });
      }
      if (p.endsWith("/security/advisory-verdicts"))
        return json({
          data: [
            {
              ecosystem: "npm",
              name: "express",
              version: "4.17.1",
              decision: "block",
              reasons: ["GHSA-wc9g-mqfw-jrwm"],
              matched_advisory_ids: ["GHSA-wc9g-mqfw-jrwm"],
              evaluated_at: "2026-09-29T10:00:00Z",
            },
          ],
        });
      if (p.endsWith("/entitlements"))
        return json({ advisory_block: world.entitled ?? false });
      return json({}, 404);
    }),
  );
}

function renderPage(m: Me = me, search: AdvisoriesSearch = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={m}>
        <SecurityAdvisories
          search={search}
          onSearchChange={() => undefined}
          onOpenHref={() => undefined}
        />
      </AuthProvider>
    </QueryClientProvider>,
    { locale: "en-XA" },
  );
}

// Fixture data and identifiers the screen shows verbatim.
const allow = [
  /^express/,
  /^4\.17\.1$/,
  /^npm$/,
  /^GHSA-/,
  /^CVE-/,
  /^CWE-/,
  /^CVSS/,
  /^Cross-site Scripting in Express$/,
  /^Old row$/,
  /^platform-team$/,
  // The multi-select summary comes from the activity screen's shared filter, which is not part of this screen.
  /^Any$/,
  /^[<>=. 0-9,|a-z-]+$/,
];

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("security advisories under the pseudo-locale", () => {
  it("draws the table, the row detail and the filters from the catalog", async () => {
    stubApi({ entitled: true });
    const { container, user } = renderPage();
    await screen.findByText("express@4.17.1");
    await waitFor(() =>
      expect(
        container.querySelector('[data-slot="verdict-pill-label"]'),
      ).not.toBe(null),
    );
    expect(untranslatedText(container, { allow })).toEqual([]);

    await user.click(container.querySelector('button[aria-expanded="false"]')!);
    expect(untranslatedText(container, { allow })).toEqual([]);

    await user.click(container.querySelectorAll('[role="combobox"]')[1]!);
    expect(untranslatedText(document.body, { allow })).toEqual([]);
  });

  it("draws the advisories drawer and an advisory's CVSS breakdown from the catalog", async () => {
    stubApi({ entitled: true });
    const { user } = renderPage(me, { advisories: "npm|express|4.17.1" });
    const drawer = await screen.findByRole("dialog");
    await waitFor(() =>
      expect(
        drawer.querySelector('[data-slot="advisory-item"]'),
      ).not.toBeNull(),
    );
    await user.click(
      drawer.querySelector(
        '[data-slot="advisory-list"] button[aria-expanded="false"]',
      )!,
    );
    expect(untranslatedText(drawer, { allow })).toEqual([]);
  });

  it("draws the locked-decisions notice, the empty state and the error from the catalog", async () => {
    stubApi({ rows: [], entitled: false });
    const empty = renderPage();
    await waitFor(() =>
      expect(
        empty.container.querySelector('[data-slot="empty-state"]'),
      ).not.toBe(null),
    );
    expect(untranslatedText(empty.container, { allow })).toEqual([]);
    empty.unmount();

    stubApi({ fail: true });
    const failed = renderPage();
    await waitFor(() =>
      expect(failed.container.querySelector('[role="alert"]')).not.toBe(null),
    );
    expect(untranslatedText(failed.container, { allow })).toEqual([]);
    failed.unmount();

    const denied = renderPage({ ...me, permissions: [] });
    await waitFor(() =>
      expect(
        denied.container.querySelector('[data-slot="empty-state"]'),
      ).not.toBe(null),
    );
    expect(untranslatedText(denied.container, { allow })).toEqual([]);
  });
});
