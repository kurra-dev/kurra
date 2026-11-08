import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRowActionsTrigger,
} from "@/components/dropdown-menu";
import { ExploitLikelihood } from "@/components/exploit-likelihood";
import { Icon } from "@/components/icon";
import { KevBadge } from "@/components/kev-badge";
import {
  SEVERITY_RANK,
  SeverityPill,
  severityLevel,
} from "@/components/severity-pill";
import { Link } from "@/components/link";
import type { TableColumn } from "@/components/table";
import { formatNumber } from "@/lib/i18n";
import { kevScore } from "@/lib/kev";

import { Timestamp } from "../../lib/timestamp";
import type { SecurityAdvisoryRow } from "../../lib/types-advisories";
import { ecosystemLabel } from "../package-browser/ecosystem-map";
import { EcosystemGlyphTile } from "../package-browser/ecosystems";
import type { AdvisoriesMessages } from "./advisories.messages";
import { DecisionCell } from "./decision-pill";
import { coordinate, isImage, packageHref, type AdvisoryRow } from "./rows";

/**
 * Columns in the order a reviewer reads a row. A column sorts the rows loaded so far (the API has one order). `onOpen`
 * makes a plain click a router navigation; the href stays a real link (new tab, copy address).
 */
export function advisoryColumns(
  t: AdvisoriesMessages,
  onOpen: (href: string) => void,
  onBlock: (row: SecurityAdvisoryRow) => void,
  /** Why blocking isn't open to this person, or undefined when it is. */
  blockUnavailable: string | undefined,
): readonly TableColumn<AdvisoryRow>[] {
  return [
    {
      id: "package",
      header: t.colPackage,
      priority: 1,
      identity: true,
      minWidth: 220,
      mono: true,
      sortable: true,
      sortValue: (r) => coordinate(r.row),
      cell: (r) => {
        const href = packageHref(r.row);
        return (
          <Link
            href={href}
            variant="identity"
            mono
            className="min-w-0 font-normal! wrap-anywhere"
            aria-label={t.openPackageLabel(coordinate(r.row))}
            onClick={(e) => {
              if (
                e.button === 0 &&
                !e.metaKey &&
                !e.ctrlKey &&
                !e.shiftKey &&
                !e.altKey
              ) {
                e.preventDefault();
                onOpen(href);
              }
            }}
          >
            {coordinate(r.row)}
          </Link>
        );
      },
    },
    {
      id: "ecosystem",
      header: t.colEcosystem,
      priority: 2,
      minWidth: 120,
      sortable: true,
      sortValue: (r) => ecosystemLabel(r.row.ecosystem),
      cell: (r) => (
        <span className="inline-flex items-center gap-2">
          <EcosystemGlyphTile ecosystem={r.row.ecosystem} />
          {ecosystemLabel(r.row.ecosystem)}
        </span>
      ),
    },
    {
      id: "severity",
      header: t.colSeverity,
      priority: 1,
      minWidth: 130,
      sortable: true,
      // Lowest severity first; an unrecognised severity ranks below info.
      sortValue: (r) => SEVERITY_RANK[severityLevel(r.row.worst_severity)],
      cell: (r) => <SeverityPill severity={r.row.worst_severity} />,
    },
    {
      id: "exploit",
      header: t.colExploitLikelihood,
      priority: 2,
      // The badge (about 167px) and a likelihood pill (about 115px) side by side, plus the cell's padding.
      minWidth: 320,
      sortable: true,
      // A known-exploited row ranks above every likelihood tier (ransomware-linked first), then by the highest
      // probability of the row's advisories; a row with neither signal has nothing to rank and sorts last.
      sortValue: (r) =>
        kevScore(
          r.row.worst_kev
            ? { ransomware: r.row.worst_kev.known_ransomware_use }
            : undefined,
          r.row.worst_epss,
        ),
      cell: (r) => (
        <div className="flex flex-wrap items-center gap-1">
          <KevBadge entries={r.row.worst_kev ? [r.row.worst_kev] : undefined} />
          <ExploitLikelihood reading={r.row.worst_epss} />
        </div>
      ),
    },
    {
      id: "count",
      header: t.colAdvisories,
      priority: 1,
      kind: "numeric",
      width: 120,
      sortable: true,
      sortValue: (r) => r.row.advisory_count,
      cell: (r) => formatNumber(r.row.advisory_count),
    },
    {
      id: "decision",
      header: t.colDecision,
      priority: 1,
      minWidth: 150,
      sortable: true,
      // Allow, then block; a row that was not evaluated has none and sorts last.
      sortValue: (r) => {
        const decision = r.row.decision;
        return !decision ? null : decision === "allow" ? 0 : 1;
      },
      cell: (r) => <DecisionCell decision={r.row.decision} />,
    },
    {
      id: "checked",
      header: t.colChecked,
      priority: 3,
      minWidth: 220,
      sortable: true,
      sortValue: (r) => new Date(r.row.checked_at),
      cell: (r) => <Timestamp iso={r.row.checked_at} />,
    },
    {
      id: "actions",
      header: t.colActions,
      kind: "actions",
      priority: 1,
      width: 56,
      // Blocking a version is a package override; an image is blocked by the image advisory setting.
      cell: (r) =>
        r.row.decision === "block" || isImage(r.row) ? null : (
          <DropdownMenu>
            <DropdownMenuRowActionsTrigger rowName={coordinate(r.row)} />
            <DropdownMenuContent align="end">
              <DropdownMenuItem
                variant="danger"
                icon={<Icon name="octagon-stop" size={16} />}
                disabled={blockUnavailable !== undefined}
                unavailable={
                  blockUnavailable ? { reason: blockUnavailable } : undefined
                }
                onSelect={() => onBlock(r.row)}
              >
                {t.blockVersionAction}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        ),
    },
  ];
}
