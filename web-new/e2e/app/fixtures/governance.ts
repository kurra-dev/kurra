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
}

export interface Recorded {
  lists: number;
  sets: Override[];
  clears: URLSearchParams[];
}

export async function mockGovernance(
  page: Page,
  options: GovernanceOptions = {},
): Promise<Recorded> {
  let list = [...(options.overrides ?? overrides)];
  const recorded: Recorded = { lists: 0, sets: [], clears: [] };
  await mockShell(page, options);
  const key = (o: Override) => `${o.ecosystem}/${o.name}@${o.version ?? ""}`;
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
        return route.fulfill({ json: { data: list } });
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
