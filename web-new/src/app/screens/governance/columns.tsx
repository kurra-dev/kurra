import { Button } from "@/components/button";
import { EcosystemTile } from "@/components/ecosystem-tile";
import { Link } from "@/components/link";
import type { TableColumn } from "@/components/table";
import { VerdictPill } from "@/components/verdict-pill";

import { APP_BASE } from "../../lib/paths";
import { Timestamp } from "../../lib/timestamp";
import { ecosystemName, tileProps } from "../package-detail/ecosystem";
import type { GovernanceMessages } from "./governance.messages";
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

/** The package, with its version when the decision covers one: the accessible target of a row action. */
export const targetOf = (r: GovernanceRow): string =>
  r.version ? `${r.name} ${r.version}` : r.name;

export interface ColumnOptions {
  t: GovernanceMessages;
  zone: string;
  canWrite: boolean;
  onRelease: (row: GovernanceRow) => void;
  onEscalate: (row: GovernanceRow) => void;
}

/** Decision-led: what the package is, then the decision, who and when, and the row's actions. */
export function governanceColumns({
  t,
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
        />
      ),
    },
    {
      id: "set-by",
      header: t.colSetBy,
      priority: 2,
      minWidth: 140,
      cell: (r) => setByLabel(r) || t.notRecorded,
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
                aria-label={t.blockName(targetOf(r))}
                onClick={() => onEscalate(r)}
              >
                {t.block}
              </Button>
            ) : null}
            <Button
              variant="ghost"
              aria-label={t.clearName(targetOf(r))}
              onClick={() => onRelease(r)}
            >
              {t.clear}
            </Button>
          </span>
        ),
    });
  }
  return columns;
}

export { ecosystemName };
