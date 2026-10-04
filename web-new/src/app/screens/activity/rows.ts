import type { OrgActivityEvent } from "../../lib/types-activity";
import { formatUtcTimestamp } from "@/hooks";

import { formatAuditAction } from "./format";

/** A row of the table: the API gives events no id, so one is made from the event itself plus its place in the page. */
export interface ActivityRow {
  id: string;
  event: OrgActivityEvent;
  actorName: string | undefined;
  tenantName: string | undefined;
}

/** Ids for a page: identical events (same instant, actor, action and resource) are told apart by an occurrence count. */
export function toRows(
  events: readonly OrgActivityEvent[],
  actors: ReadonlyMap<string, string>,
  tenants: ReadonlyMap<string, string>,
): ActivityRow[] {
  const seen = new Map<string, number>();
  return events.map((event) => {
    const base = [
      event.created_at,
      event.action,
      event.actor,
      event.artifact ?? "",
    ].join("|");
    const n = (seen.get(base) ?? 0) + 1;
    seen.set(base, n);
    return {
      id: `${base}|${n}`,
      event,
      actorName: actors.get(event.actor),
      tenantName: event.tenant_id ? tenants.get(event.tenant_id) : undefined,
    };
  });
}

export const actorLabel = (row: ActivityRow) =>
  row.actorName ?? (row.event.actor || undefined);

/** The tenant's name, its id when the name is unknown, or the given label for an organization-level event. */
export const tenantLabel = (row: ActivityRow, organizationLevel: string) =>
  row.event.tenant_id
    ? (row.tenantName ?? row.event.tenant_id)
    : organizationLevel;

export const rowLabel = (
  row: ActivityRow,
  label: (action: string, when: string) => string,
) =>
  label(
    formatAuditAction(row.event.action),
    formatUtcTimestamp(row.event.created_at),
  );
