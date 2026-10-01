import { Button } from "@/components/button";
import { EcosystemTile } from "@/components/ecosystem-tile";
import { Link } from "@/components/link";
import type { TableColumn } from "@/components/table";
import { VerdictPill } from "@/components/verdict-pill";

import { APP_BASE } from "../../lib/paths";
import { Timestamp } from "../../lib/timestamp";
import { ecosystemName, tileProps } from "../package-detail/ecosystem";
import { governanceMessages as t } from "./governance.messages";
import {
  isAutomated,
  setByLabel,
  type GovernanceRow,
} from "./governance-state";

/** Where the package is read: the Search page's detail for this ecosystem, name and (when set) version. */
export function packageHref(r: GovernanceRow): string {
  const q = new URLSearchParams({ ecosystem: r.ecosystem, name: r.name });
  if (r.version) q.set("version", r.version);
  return `${APP_BASE}/packages?${q.toString()}`;
}

export interface ColumnOptions {
  zone: string;
  canWrite: boolean;
  onRelease: (row: GovernanceRow) => void;
  onEscalate: (row: GovernanceRow) => void;
}

/** Verdict-led: what the artifact is, then the decision with its reason, who and when, and the row's actions. */
export function governanceColumns({
  zone,
  canWrite,
  onRelease,
  onEscalate,
}: ColumnOptions): readonly TableColumn<GovernanceRow>[] {
  const columns: TableColumn<GovernanceRow>[] = [
    {
      id: "name",
      header: t.colPackage,
      priority: 1,
      identity: true,
      sortable: true,
      mono: true,
      minWidth: 180,
      cell: (r) => (
        <Link href={packageHref(r)} mono truncate>
          {r.name}
        </Link>
      ),
    },
    {
      id: "ecosystem",
      header: t.colEcosystem,
      priority: 2,
      width: 120,
      cell: (r) => (
        <EcosystemTile {...tileProps(r.ecosystem)} variant="named" size="sm" />
      ),
    },
    {
      id: "version",
      header: t.colVersion,
      priority: 1,
      mono: true,
      width: 130,
      cell: (r) =>
        r.version || <span className="text-fg-muted">{t.allVersions}</span>,
    },
    {
      id: "decision",
      header: t.colDecision,
      priority: 1,
      minWidth: 80,
      cell: (r) => (
        <VerdictPill
          verdict={r.decision === "quarantine" ? "quarantined" : "blocked"}
          reason=""
          // reason={
          //   <span className="line-clamp-2">
          //     {r.reason || (isAutomated(r) ? t.automatedReason : t.noReason)}
          //   </span>
          // }
        />
      ),
    },
    {
      id: "set-by",
      header: t.colSetBy,
      priority: 2,
      minWidth: 140,
      cell: (r) => setByLabel(r) || t.automated,
    },
    {
      id: "set-at",
      header: t.colSetAt,
      priority: 2,
      sortable: true,
      width: 220,
      cell: (r) => (
        <Timestamp iso={r.set_at} timeZone={zone} format="datetime-short" />
      ),
    },
  ];
  if (canWrite) {
    columns.push({
      id: "actions",
      header: t.colActions,
      kind: "actions",
      priority: 1,
      width: 150,
      cell: (r) =>
        isAutomated(r) ? null : (
          <span className="inline-flex items-center gap-1">
            {r.decision === "quarantine" ? (
              <Button
                variant="ghost"
                aria-label={t.escalateName(r.name)}
                onClick={() => onEscalate(r)}
              >
                {t.escalate}
              </Button>
            ) : null}
            <Button
              variant="ghost"
              aria-label={t.releaseName(r.name)}
              onClick={() => onRelease(r)}
            >
              {t.release}
            </Button>
          </span>
        ),
    });
  }
  return columns;
}

export { ecosystemName };
