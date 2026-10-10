import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRowActionsTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { SeverityPill } from "@/components/severity-pill";
import { Link } from "@/components/link";
import type { TableColumn } from "@/components/table";
import { formatNumber } from "@/lib/i18n";

import { Timestamp } from "../../lib/timestamp";
import type { SecurityAdvisoryRow } from "../../lib/types-advisories";
import { ecosystemLabel } from "../package-browser/ecosystem-map";
import { EcosystemGlyphTile } from "../package-browser/ecosystems";
import type { AdvisoriesMessages } from "./advisories.messages";
import { DecisionCell } from "./decision-pill";
import { coordinate, packageHref, type AdvisoryRow } from "./rows";

/**
 * Columns in the order a reviewer reads a row. Nothing sorts: the API has one order. `onOpen` makes a plain click a
 * router navigation; the href stays a real link (new tab, copy address).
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
      cell: (r) => {
        const href = packageHref(r.row);
        return (
          <Link
            href={href}
            variant="identity"
            mono
            className="font-normal!"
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
      cell: (r) => <SeverityPill severity={r.row.worst_severity} />,
    },
    {
      id: "count",
      header: t.colAdvisories,
      priority: 1,
      kind: "numeric",
      width: 120,
      cell: (r) => formatNumber(r.row.advisory_count),
    },
    {
      id: "decision",
      header: t.colDecision,
      priority: 1,
      minWidth: 150,
      cell: (r) => <DecisionCell decision={r.row.decision} />,
    },
    {
      id: "checked",
      header: t.colChecked,
      priority: 3,
      minWidth: 220,
      cell: (r) => <Timestamp iso={r.row.checked_at} />,
    },
    {
      id: "actions",
      header: t.colActions,
      kind: "actions",
      priority: 1,
      width: 56,
      cell: (r) =>
        r.row.decision === "block" ? null : (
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
