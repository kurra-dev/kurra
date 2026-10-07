import { useMemo } from "react";

import { Badge } from "@/components/badge";
import type { TableColumn } from "@/components/table";
import { formatNumber } from "@/lib/i18n";

import { Timestamp } from "../../lib/timestamp";
import type { BlockedEntry } from "../../lib/types-blocked";
import { ecosystemLabel } from "../package-browser/ecosystem-map";
import { EcosystemGlyphTile } from "../package-browser/ecosystems";
import { packageIdentity } from "./blocked-logic";
import {
  gateLabel,
  statusLabel,
  useBlockedMessages,
} from "./blocked-packages.messages";
import { BlockDecisionPill } from "./decision-pill";

/** Columns in the order a reviewer reads a row: what, which check, what happened, whether it still holds, when. */
export function useBlockedColumns(
  zone: string,
  /** Adds a Tenant column after Package (the organization-wide list); a tenant's id stands in for an unknown name. */
  tenantNames?: ReadonlyMap<string, string>,
): readonly TableColumn<BlockedEntry>[] {
  const t = useBlockedMessages();
  return useMemo<readonly TableColumn<BlockedEntry>[]>(() => {
    const columns: TableColumn<BlockedEntry>[] = [
      {
        id: "package",
        header: t.colPackage,
        priority: 1,
        identity: true,
        mono: true,
        minWidth: 240,
        cell: (e) => (
          <span className="inline-flex min-w-0 items-center gap-2">
            <EcosystemGlyphTile ecosystem={e.ecosystem} />
            <span
              className="min-w-0 wrap-anywhere"
              title={ecosystemLabel(e.ecosystem)}
            >
              {packageIdentity(e)}
            </span>
          </span>
        ),
      },
      {
        id: "gate",
        header: t.colGate,
        priority: 2,
        minWidth: 170,
        cell: (e) => gateLabel(e.gate),
      },
      {
        id: "decision",
        header: t.colDecision,
        priority: 1,
        minWidth: 190,
        cell: (e) => <BlockDecisionPill decision={e.decision} gate={e.gate} />,
      },
      {
        id: "status",
        header: t.colStatus,
        priority: 1,
        width: 110,
        cell: (e) => (
          <Badge
            variant={e.status === "excepted" ? "outline" : "neutral"}
            className={e.status === "active" ? undefined : "opacity-70"}
          >
            {statusLabel(e.status)}
          </Badge>
        ),
      },
      {
        id: "last",
        header: t.colLastBlocked,
        priority: 2,
        width: 220,
        cell: (e) => <Timestamp iso={e.last_blocked_at} timeZone={zone} />,
      },
      {
        id: "pulls",
        header: t.colBlockedPulls,
        priority: 3,
        kind: "numeric",
        width: 140,
        cell: (e) => t.approx(formatNumber(e.block_count)),
      },
    ];
    if (tenantNames)
      columns.splice(1, 0, {
        id: "tenant",
        header: t.colTenant,
        priority: 2,
        minWidth: 140,
        cell: (e) => tenantNames.get(e.tenant_id) ?? e.tenant_id,
      });
    return columns;
  }, [t, zone, tenantNames]);
}
