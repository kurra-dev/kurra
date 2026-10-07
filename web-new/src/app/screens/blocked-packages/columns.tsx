import { useMemo } from "react";

import { Badge } from "@/components/badge";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRowActionsTrigger,
  DropdownMenuSeparator,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import type { TableColumn } from "@/components/table";
import { formatNumber } from "@/lib/i18n";

import { Timestamp } from "../../lib/timestamp";
import type { BlockedEntry } from "../../lib/types-blocked";
import { ecosystemLabel } from "../package-browser/ecosystem-map";
import { EcosystemGlyphTile } from "../package-browser/ecosystems";
import { packageHref, packageIdentity, rowActions } from "./blocked-logic";
import {
  gateLabel,
  statusLabel,
  useBlockedMessages,
} from "./blocked-packages.messages";
import { BlockDecisionPill } from "./decision-pill";

const PLAIN_CLICK = (event: {
  button: number;
  metaKey: boolean;
  ctrlKey: boolean;
  shiftKey: boolean;
  altKey: boolean;
}) =>
  event.button === 0 &&
  !event.metaKey &&
  !event.ctrlKey &&
  !event.shiftKey &&
  !event.altKey;

export interface BlockedColumnOptions {
  /** Adds a Tenant column after Package (the organization-wide list); a tenant's id stands in for an unknown name. */
  tenantNames?: ReadonlyMap<string, string>;
  /** Opens the entry's drawer (a plain click on the package when `onOpenHref` is absent, and the menu's View details). */
  onOpenEntry: (entry: BlockedEntry) => void;
  /** Makes the package a link to the package browser; a plain click calls this, a modified one follows the href. */
  onOpenHref?: (href: string) => void;
  /** The person may write; with the handlers below it decides which menu items show. */
  canWrite?: boolean;
  onRecheck?: (entry: BlockedEntry) => void;
  onAddException?: (entry: BlockedEntry) => void;
  onBlock?: (entry: BlockedEntry) => void;
}

/** Columns in the order a reviewer reads a row: what, which check, what happened, whether it still holds, when. */
export function useBlockedColumns(
  zone: string,
  {
    tenantNames,
    onOpenEntry,
    onOpenHref,
    canWrite = false,
    onRecheck,
    onAddException,
    onBlock,
  }: BlockedColumnOptions,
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
            <Link
              href={
                onOpenHref
                  ? packageHref(e)
                  : `?entry=${encodeURIComponent(e.id)}`
              }
              variant="identity"
              mono
              className="min-w-0 font-normal! wrap-anywhere"
              title={ecosystemLabel(e.ecosystem)}
              aria-label={
                onOpenHref ? t.openPackageLabel(packageIdentity(e)) : undefined
              }
              onClick={(event) => {
                if (!PLAIN_CLICK(event)) return;
                event.preventDefault();
                if (onOpenHref) onOpenHref(packageHref(e));
                else onOpenEntry(e);
              }}
            >
              {packageIdentity(e)}
            </Link>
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
        cell: (e) => <BlockDecisionPill decision={e.decision} />,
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
      {
        id: "actions",
        header: t.colActions,
        kind: "actions",
        priority: 1,
        width: 56,
        cell: (e) => {
          const can = rowActions(e, canWrite);
          return (
            <DropdownMenu>
              <DropdownMenuRowActionsTrigger rowName={packageIdentity(e)} />
              <DropdownMenuContent align="end">
                <DropdownMenuItem
                  icon={<Icon name="list" size={16} />}
                  onSelect={() => onOpenEntry(e)}
                >
                  {t.viewDetailsAction}
                </DropdownMenuItem>
                {can.recheck && onRecheck ? (
                  <DropdownMenuItem
                    icon={<Icon name="retry" size={16} />}
                    onSelect={() => onRecheck(e)}
                  >
                    {t.recheckAction}
                  </DropdownMenuItem>
                ) : null}
                {can.addException && onAddException ? (
                  <DropdownMenuItem
                    icon={<Icon name="plus" size={16} />}
                    onSelect={() => onAddException(e)}
                  >
                    {t.addExceptionAction}
                  </DropdownMenuItem>
                ) : null}
                {can.removeException ? (
                  <DropdownMenuItem
                    icon={<Icon name="undo" size={16} />}
                    onSelect={() => onOpenEntry(e)}
                  >
                    {t.removeExceptionAction}
                  </DropdownMenuItem>
                ) : null}
                {can.block && onBlock ? (
                  <>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem
                      variant="danger"
                      icon={<Icon name="octagon-stop" size={16} />}
                      onSelect={() => onBlock(e)}
                    >
                      {t.blockAction}
                    </DropdownMenuItem>
                  </>
                ) : null}
              </DropdownMenuContent>
            </DropdownMenu>
          );
        },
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
  }, [
    t,
    zone,
    tenantNames,
    onOpenEntry,
    onOpenHref,
    canWrite,
    onRecheck,
    onAddException,
    onBlock,
  ]);
}
