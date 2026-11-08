// Fixtures for Compliance > Security advisories, shaped like the real API (internal/api security_advisories.go,
// enterprise/advisoryblock). Layered on the shell fixture: any path this one does not own falls back to it.
import type { Page } from "@playwright/test";

import { adminPermissions, me, mockApi as mockShell } from "./shell";

export interface AdvisoryRow {
  ecosystem: string;
  name: string;
  version: string;
  worst_severity: string;
  advisory_count: number;
  checked_at: string;
  advisories?: {
    id: string;
    title: string;
    url: string;
    severity: string;
    aliases?: string[];
    vulnerable_versions?: string;
    patched_versions?: string;
    cvss?: { version?: string; vector?: string; score?: number };
    cwes?: string[];
    published?: string;
    modified?: string;
  }[];
  decision?: "allow" | "block";
}

const SEVERITIES = ["critical", "high", "moderate", "low", "info"];
const checkedAt = "2026-09-29T10:00:00Z";

/** Shaped like GHSA-wc9g-mqfw-jrwm as this API returns it (npm's cached advisory plus the derived fields). */
export const ghsaWc9g = {
  id: "1096482",
  title: "Cross-site Scripting in Express",
  url: "https://github.com/advisories/GHSA-wc9g-mqfw-jrwm",
  severity: "critical",
  aliases: ["GHSA-wc9g-mqfw-jrwm", "CVE-2024-29041"],
  vulnerable_versions: ">=1.0.0 <1.11.1",
  cwes: ["CWE-79"],
  cvss: {
    version: "3.1",
    vector: "CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N",
    score: 6.1,
  },
  published: "2024-03-25T21:12:00Z",
  modified: "2024-04-10T08:00:00Z",
};

/** 60 cached versions, worst first: the severity cycles, every third one has a decision. */
export const rows: AdvisoryRow[] = Array.from({ length: 60 }, (_, i) => ({
  ecosystem: "npm",
  name: i === 0 ? "@scope/left-pad" : `package-${i}`,
  version: `1.${i}.0`,
  worst_severity: SEVERITIES[i % SEVERITIES.length] as string,
  advisory_count: (i % 4) + 1,
  checked_at: checkedAt,
  advisories:
    i === 0
      ? [ghsaWc9g]
      : Array.from({ length: (i % 4) + 1 }, (_, k) => ({
          id: String(1000 + i * 10 + k),
          title: `Advisory ${i}-${k} in package-${i}`,
          url: `https://github.com/advisories/GHSA-${i}-${k}`,
          severity: SEVERITIES[i % SEVERITIES.length] as string,
        })),
  ...(i % 3 === 0
    ? { decision: i % 6 === 0 ? ("block" as const) : ("allow" as const) }
    : {}),
}));

const verdicts = rows
  .filter((r) => r.decision)
  .map((r) => ({
    ecosystem: r.ecosystem,
    name: r.name,
    version: r.version,
    decision: r.decision,
    reasons:
      r.decision === "allow" ? [] : [`GHSA-${r.version.replace(/\./g, "-")}`],
    matched_advisory_ids:
      r.decision === "allow" ? [] : [`GHSA-${r.version.replace(/\./g, "-")}`],
    evaluated_at: checkedAt,
  }));

const rank: Record<string, number> = {
  info: 0,
  low: 1,
  moderate: 2,
  high: 3,
  critical: 4,
};

export interface AdvisoryOptions {
  rows?: AdvisoryRow[];
  me?: unknown;
  entitlements?: unknown;
  /** Answer the list with this status (403: unavailable). */
  status?: number;
  /** Fail this many list requests with a 500 first. */
  failures?: number;
}

export interface Recorded {
  list: URLSearchParams[];
  /** Queries of the one-row endpoint the advisories drawer reads. */
  row: URLSearchParams[];
}

/** Advisories a list row carries, like the server's most severe few; the one-row endpoint returns them all. */
export const LIST_ADVISORIES = 3;

export async function mockAdvisories(
  page: Page,
  options: AdvisoryOptions = {},
): Promise<Recorded> {
  const all = options.rows ?? rows;
  let failures = options.failures ?? 0;
  const recorded: Recorded = { list: [], row: [] };
  await mockShell(page, {
    me: options.me ?? { ...me, permissions: adminPermissions },
    entitlements: options.entitlements,
  });
  await page.route(
    (url) => url.pathname.startsWith("/api/"),
    (route) => {
      const url = new URL(route.request().url());
      const p = url.pathname;
      const q = url.searchParams;
      if (p.endsWith("/security/advisory-verdicts")) {
        return route.fulfill({ json: { data: verdicts } });
      }
      if (p.endsWith("/security/advisories/row")) {
        recorded.row.push(q);
        const match = all.find(
          (r) =>
            r.ecosystem === q.get("ecosystem") &&
            r.name === q.get("name") &&
            r.version === q.get("version"),
        );
        return match
          ? route.fulfill({ json: { data: match, meta: {} } })
          : route.fulfill({
              status: 404,
              json: { error: { code: "not_found", message: "no advisories" } },
            });
      }
      if (!p.endsWith("/security/advisories")) return route.fallback();
      recorded.list.push(q);
      if (options.status) {
        return route.fulfill({
          status: options.status,
          json: { error: { code: "forbidden", message: "no" } },
        });
      }
      if (failures > 0) {
        failures -= 1;
        return route.fulfill({
          status: 500,
          json: {
            error: { code: "internal", message: "database unavailable" },
          },
        });
      }
      const floor = rank[q.get("min_severity") ?? ""] ?? -1;
      // Repeated or comma-separated, like the real server.
      const values = (key: string) =>
        q
          .getAll(key)
          .flatMap((v) => v.split(","))
          .map((v) => v.trim())
          .filter(Boolean);
      const ecosystems = values("ecosystem");
      const decisions = values("decision");
      const matches = all.filter(
        (r) =>
          (ecosystems.length === 0 || ecosystems.includes(r.ecosystem)) &&
          (rank[r.worst_severity] ?? 0) >= floor &&
          (decisions.length === 0 ||
            decisions.includes(r.decision ?? "not_evaluated")),
      );
      const limit = Number(q.get("limit")) || 50;
      const start = Number((q.get("cursor") ?? "c0").slice(1));
      const more = start + limit < matches.length;
      return route.fulfill({
        json: {
          data: matches.slice(start, start + limit).map((r) => ({
            ...r,
            advisories: r.advisories?.slice(0, LIST_ADVISORIES),
          })),
          meta: {
            total: matches.length,
            multi_filter: true,
            has_more: more,
            ...(more ? { next_cursor: `c${start + limit}` } : {}),
          },
        },
      });
    },
  );
  return recorded;
}
