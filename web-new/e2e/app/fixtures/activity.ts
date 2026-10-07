// Fixtures for Organization > Activity, shaped like the real API (internal/api audit_events.go, enterprise/auditexport).
// Layered on the shell fixture (me, organizations, tenants, entitlements): the shell mock is registered first
// and any path this one does not own falls back to it.
import type { Page } from "@playwright/test";

import { adminPermissions, me, mockApi as mockShell } from "./shell";

export interface ActivityEvent {
  actor: string;
  action: string;
  artifact?: string;
  detail?: string;
  tenant_id?: string;
  organization_id?: string;
  created_at: string;
  /** Structured context; keys vary by action, absent when there are none, never `ip` or `user_agent`. */
  metadata?: Record<string, unknown>;
}

// Relative to now: the page's default period is the last 24 hours, and the feed answers `from` like the real one.
const START = Math.floor((Date.now() - 10 * 60_000) / 60_000) * 60_000;
const at = (i: number) => new Date(START - i * 90_000).toISOString();

const ACTIONS = [
  "upstream.create",
  "tenant.member.grant",
  "token.create",
  "governance.block",
];

/** 60 events, newest first (the first ten minutes ago, then one every 90 seconds), spread over the three tenants and two people, plus one organization-level event. */
export const events: ActivityEvent[] = [
  {
    actor: "ua1",
    action: "organization.update",
    artifact: "Acme Corp",
    detail: "name changed",
    organization_id: "o1",
    created_at: at(0),
  },
  ...Array.from({ length: 59 }, (_, i) => ({
    actor: i % 2 ? "ua1" : "ug2",
    action: ACTIONS[i % ACTIONS.length] as string,
    artifact: `npm/left-pad@1.${i}.0`,
    detail: `event ${i + 1}`,
    tenant_id: ["t1", "t2", "t3"][i % 3] as string,
    organization_id: "o1",
    created_at: at(i + 1),
    // A role change records what it replaced, as internal/api/members.go does.
    ...(ACTIONS[i % ACTIONS.length] === "tenant.member.grant"
      ? { metadata: { previous_role: "reader", tokens_revoked: 0 } }
      : {}),
  })),
];

export const members = [
  {
    email: "ada@acme.test",
    tenants: [
      {
        tenant_id: "t1",
        tenant_name: "platform-team",
        user_id: "ua1",
        role: "admin",
      },
      {
        tenant_id: "t2",
        tenant_name: "data-eng",
        user_id: "ua2",
        role: "admin",
      },
    ],
  },
  {
    email: "grace@acme.test",
    tenants: [
      {
        tenant_id: "t3",
        tenant_name: "security",
        user_id: "ug2",
        role: "viewer",
      },
    ],
  },
];

export interface ActivityOptions {
  events?: ActivityEvent[];
  entitlements?: unknown;
  /** Answer the feed with this status (a 403 for a non-owner). */
  status?: number;
  /** The first N feed requests fail with a 500. */
  failures?: number;
  /** The export answers with this status. */
  exportStatus?: number;
  me?: unknown;
  /** An older server: reads only the first value of a repeated filter and sends no meta.multi_filter. */
  legacy?: boolean;
}

export interface Recorded {
  activity: URLSearchParams[];
  exports: URLSearchParams[];
}

export async function mockActivity(
  page: Page,
  options: ActivityOptions = {},
): Promise<Recorded> {
  const all = options.events ?? events;
  let failures = options.failures ?? 0;
  const recorded: Recorded = { activity: [], exports: [] };
  await mockShell(page, {
    me: options.me ?? {
      ...me,
      role: "owner",
      permissions: [...adminPermissions, "org_audit:read"],
    },
    entitlements: options.entitlements,
  });
  await page.route(
    (url) => url.pathname.startsWith("/api/"),
    (route) => {
      const url = new URL(route.request().url());
      const p = url.pathname;
      const q = url.searchParams;
      if (p.endsWith("/organizations/o1/members")) {
        return route.fulfill({ json: { data: members } });
      }
      if (p.endsWith("/activity/export")) {
        recorded.exports.push(q);
        if (options.exportStatus) {
          return route.fulfill({
            status: options.exportStatus,
            json: { error: { code: "internal", message: "disk full" } },
          });
        }
        const format = q.get("format") ?? "ndjson";
        return route.fulfill({
          contentType: format === "csv" ? "text/csv" : "application/x-ndjson",
          headers: {
            "content-disposition": `attachment; filename="audit-events-org-activity-o1.${format}"`,
          },
          body: format === "csv" ? "created_at,action\n" : '{"action":"x"}\n',
        });
      }
      if (p.endsWith("/organizations/o1/activity")) {
        recorded.activity.push(q);
        if (options.status) {
          return route.fulfill({
            status: options.status,
            json: { error: { code: "forbidden", message: "owner only" } },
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
        // IN semantics over repeated params; an older server reads only the first value.
        const values = (k: string) =>
          options.legacy ? q.getAll(k).slice(0, 1) : q.getAll(k);
        const inSet = (k: string, v: string | undefined) =>
          values(k).length === 0 || values(k).includes(v ?? "");
        const matches = all.filter(
          (e) =>
            inSet("tenant_id", e.tenant_id) &&
            inSet("actor", e.actor) &&
            inSet("action", e.action) &&
            (!q.get("from") || e.created_at >= (q.get("from") as string)) &&
            (!q.get("to") || e.created_at <= (q.get("to") as string)),
        );
        const limit = Number(q.get("limit")) || 50;
        const start = Number((q.get("cursor") ?? "c0").slice(1));
        const more = start + limit < matches.length;
        return route.fulfill({
          json: {
            data: matches.slice(start, start + limit),
            meta: {
              has_more: more,
              ...(more ? { next_cursor: `c${start + limit}` } : {}),
              available_actions: [
                ...new Set(matches.map((e) => e.action)),
              ].sort(),
              ...(options.legacy ? {} : { multi_filter: true }),
            },
          },
        });
      }
      return route.fallback();
    },
  );
  return recorded;
}
