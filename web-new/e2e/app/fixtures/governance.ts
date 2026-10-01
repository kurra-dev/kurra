// Fixtures for Compliance > Governance, shaped like the enterprise routes (web/src/lib/api.ts: list, set, clear). Layered
// on the shell fixture: its mock is registered first and any path this one does not own falls back to it.
import type { Page } from "@playwright/test";

import { mockApi as mockShell, type ApiFixture } from "./shell";

export interface Override {
  ecosystem: string;
  name: string;
  version?: string;
  decision: "quarantine" | "block";
  reason?: string;
  set_by?: string;
  set_by_id?: string;
  set_by_name?: string;
  set_at: string;
}

const at = (hoursAgo: number) =>
  new Date(Date.UTC(2026, 8, 29, 12) - hoursAgo * 3_600_000).toISOString();

/** Three isolated (the oldest first is event-stream), one manual and one automated denylist entry. */
export const overrides: Override[] = [
  {
    ecosystem: "npm",
    name: "left-pad",
    decision: "quarantine",
    reason: "maintainer changed, under review",
    set_by: "ada",
    set_at: at(2),
  },
  {
    ecosystem: "npm",
    name: "event-stream",
    version: "3.3.6",
    decision: "quarantine",
    reason: "reported malicious dependency",
    set_by: "grace",
    set_at: at(30),
  },
  {
    ecosystem: "pypi",
    name: "requests-oauth",
    decision: "quarantine",
    reason: "typosquat of requests-oauthlib",
    set_by: "ada",
    set_at: at(10),
  },
  {
    ecosystem: "npm",
    name: "colors",
    version: "1.4.1",
    decision: "block",
    reason: "sabotaged release",
    set_by: "grace",
    set_at: at(50),
  },
  {
    ecosystem: "npm",
    name: "flatmap-stream",
    decision: "block",
    set_at: at(70),
  },
];

export interface GovernanceOptions extends ApiFixture {
  overrides?: Override[];
  /** Answer the list with this status. */
  listStatus?: number;
  /** Every write answers 500. */
  failWrites?: boolean;
  /**
   * A newer server: the list sends `meta` (total, batch) and honours `decision` and `limit`, the batch route exists, and
   * a release takes a reason. Without it the mock is an older server: a bare `{data}` list, no batch route (404).
   */
  batch?: boolean;
  /** The batch route answers with this status and applies nothing. */
  failBatch?: number;
}

export interface Recorded {
  lists: number;
  /** The GETs that carried a `limit` (the menu's count request). */
  counts: URLSearchParams[];
  sets: Override[];
  clears: URLSearchParams[];
  /** Bodies posted to the batch route. */
  batches: {
    entries: (Override & { action: "set" | "clear"; reason?: string })[];
  }[];
  /** Hits on the batch route, including ones that 404 on an older server. */
  batchHits: number;
}

export async function mockGovernance(
  page: Page,
  options: GovernanceOptions = {},
): Promise<Recorded> {
  let list = [...(options.overrides ?? overrides)];
  const recorded: Recorded = {
    lists: 0,
    counts: [],
    sets: [],
    clears: [],
    batches: [],
    batchHits: 0,
  };
  await mockShell(page, options);
  const key = (o: Override) => `${o.ecosystem}/${o.name}@${o.version ?? ""}`;
  await page.route(
    (url) => url.pathname.endsWith("/artifacts/governance/batch"),
    async (route) => {
      recorded.batchHits += 1;
      if (!options.batch) {
        return route.fulfill({
          status: 404,
          json: { error: { code: "not_found", message: "not found" } },
        });
      }
      const body = route.request().postDataJSON() as Recorded["batches"][0];
      recorded.batches.push(body);
      if (options.failBatch) {
        return route.fulfill({
          status: options.failBatch,
          json: {
            error: {
              code: "validation_error",
              message: "one or more entries are invalid; nothing was applied",
            },
          },
        });
      }
      for (const e of body.entries) {
        list = list.filter((o) => key(o) !== key(e));
        if (e.action === "set")
          list.push({ ...e, set_by: "ada", set_at: at(0) });
      }
      return route.fulfill({
        json: {
          data: body.entries.map((_, index) => ({ index, status: "applied" })),
        },
      });
    },
  );
  await page.route(
    (url) => url.pathname.endsWith("/artifacts/governance"),
    async (route) => {
      const req = route.request();
      const method = req.method();
      if (method === "GET") {
        recorded.lists += 1;
        if (options.listStatus) {
          return route.fulfill({
            status: options.listStatus,
            json: { error: { code: "forbidden", message: "no" } },
          });
        }
        if (!options.batch) return route.fulfill({ json: { data: list } });
        const q = new URL(req.url()).searchParams;
        if (q.has("limit")) recorded.counts.push(q);
        const decisions = (q.get("decision") ?? "").split(",").filter(Boolean);
        const matching = list.filter(
          (o) => decisions.length === 0 || decisions.includes(o.decision),
        );
        const limit = Number(q.get("limit") ?? 0);
        const data = limit > 0 ? matching.slice(0, limit) : matching;
        return route.fulfill({
          json: {
            data,
            meta: {
              total: matching.length,
              has_more: data.length < matching.length,
              batch: true,
            },
          },
        });
      }
      if (options.failWrites) {
        return route.fulfill({
          status: 500,
          json: {
            error: { code: "internal", message: "database unavailable" },
          },
        });
      }
      if (method === "DELETE") {
        const q = new URL(req.url()).searchParams;
        recorded.clears.push(q);
        list = list.filter(
          (o) =>
            key(o) !==
            `${q.get("ecosystem")}/${q.get("name")}@${q.get("version") ?? ""}`,
        );
        return route.fulfill({ status: 204 });
      }
      const body = req.postDataJSON() as Override;
      recorded.sets.push(body);
      const saved = { ...body, set_by: "ada", set_at: at(0) };
      list = [...list.filter((o) => key(o) !== key(saved)), saved];
      return route.fulfill({ json: saved });
    },
  );
  return recorded;
}
