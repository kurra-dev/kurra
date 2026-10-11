import { useMemo } from "react";

import type { TableColumn } from "@/components/table";

import { useActivityMessages } from "./activity.messages";
import { formatAuditAction } from "./format";
import { actorText, tenantLabel, type ActivityRow } from "./rows";
import { Timestamp } from "../../lib/timestamp";

/** Columns in the order an auditor reads a row. The API is newest-first; a column sorts the events loaded so far. */
export function useActivityColumns(): readonly TableColumn<ActivityRow>[] {
  const t = useActivityMessages();
  return useMemo<readonly TableColumn<ActivityRow>[]>(
    () => [
      {
        id: "time",
        header: t.colTime,
        priority: 1,
        width: 220,
        sortable: true,
        sortValue: (r) => new Date(r.event.created_at),
        cell: (r) => <Timestamp iso={r.event.created_at} />,
      },
      {
        id: "action",
        header: t.colAction,
        priority: 1,
        identity: true,
        minWidth: 180,
        sortable: true,
        sortValue: (r) => formatAuditAction(r.event.action),
        cell: (r) => formatAuditAction(r.event.action),
      },
      {
        id: "actor",
        header: t.colActor,
        priority: 1,
        minWidth: 160,
        sortable: true,
        sortValue: (r) => actorText(r, t),
        cell: (r) => actorText(r, t),
      },
      {
        id: "resource",
        header: t.colResource,
        priority: 2,
        mono: true,
        minWidth: 160,
        sortable: true,
        sortValue: (r) => r.event.artifact,
        cell: (r) => r.event.artifact,
      },
      {
        id: "tenant",
        header: t.colTenant,
        priority: 2,
        minWidth: 120,
        sortable: true,
        sortValue: (r) => tenantLabel(r, t.organizationLevel),
        cell: (r) => tenantLabel(r, t.organizationLevel),
      },
      {
        id: "details",
        header: t.colDetails,
        priority: 3,
        mono: true,
        minWidth: 200,
        sortable: true,
        sortValue: (r) => r.event.detail,
        cell: (r) => r.event.detail,
      },
    ],
    [t],
  );
}
