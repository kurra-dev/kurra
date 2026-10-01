// Fixtures for Compliance > Security advisories, shaped like the real API (internal/api security_advisories.go,
// enterprise/advisoryquarantine). Layered on the shell fixture: any path this one does not own falls back to it.
import type { Page } from "@playwright/test";

import { adminPermissions, me, mockApi as mockShell } from "./shell";

export interface AdvisoryRow {
  ecosystem: string;
  name: string;
  version: string;
  worst_severity: string;
  advisory_count: number;
  checked_at: string;
  advisories?: { id: string; title: string; url: string; severity: string }[];
  decision?: "allow" | "block" | "quarantine";
}

const SEVERITIES = ["critical", "high", "moderate", "low", "info"];
const checkedAt = "2026-09-29T10:00:00Z";

/** 60 cached versions, worst first: the severity cycles, every third one has a decision. */
export const rows: AdvisoryRow[] = Array.from({ length: 60 }, (_, i) => ({
  ecosystem: "npm",
  name: i === 0 ? "@scope/left-pad" : `package-${i}`,
  version: `1.${i}.0`,
  worst_severity: SEVERITIES[i % SEVERITIES.length] as string,
  advisory_count: (i % 4) + 1,
  checked_at: checkedAt,
  advisories: Array.from({ length: (i % 4) + 1 }, (_, k) => ({
    id: String(1000 + i * 10 + k),
    title: `Advisory ${i}-${k} in package-${i}`,
    url: `https://github.com/advisories/GHSA-${i}-${k}`,
    severity: SEVERITIES[i % SEVERITIES.length] as string,
  })),
  ...(i % 3 === 0
    ? { decision: i % 6 === 0 ? ("quarantine" as const) : ("allow" as const) }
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
  /** Answer like a server that predates `advisories`, `total` and the `decision` filter. */
  legacy?: boolean;
  /** Answer like a server that reads one value per filter (the first) and sends no `meta.multi_filter`. */
  singleValue?: boolean;
}

export interface Recorded {
  list: URLSearchParams[];
}

export async function mockAdvisories(
  page: Page,
  options: AdvisoryOptions = {},
): Promise<Recorded> {
  const all = options.rows ?? rows;
  let failures = options.failures ?? 0;
  const recorded: Recorded = { list: [] };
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
      if (p.endsWith("/security/advisory-quarantine")) {
        return route.fulfill({ json: { data: verdicts } });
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
      const multi = !options.legacy && !options.singleValue;
      // Repeated or comma-separated, like the real server; an older one reads the first value only.
      const values = (key: string) => {
        const all = q
          .getAll(key)
          .flatMap((v) => v.split(","))
          .map((v) => v.trim())
          .filter(Boolean);
        return multi ? all : all.slice(0, 1);
      };
      const ecosystems = values("ecosystem");
      const decisions = options.legacy ? [] : values("decision");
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
      const page = matches.slice(start, start + limit);
      return route.fulfill({
        json: {
          data: options.legacy
            ? page.map((r) => ({ ...r, advisories: undefined }))
            : page,
          meta: {
            ...(options.legacy ? {} : { total: matches.length }),
            ...(multi ? { multi_filter: true } : {}),
            has_more: more,
            ...(more ? { next_cursor: `c${start + limit}` } : {}),
          },
        },
      });
    },
  );
  return recorded;
}
