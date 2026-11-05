import { useMemo } from "react";

import { Badge } from "@/components/badge";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRowActionsTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import type { TableColumn } from "@/components/table";
import { formatNumber } from "@/lib/i18n";

import { Timestamp } from "../../lib/timestamp";
import { BLOCK_STATUSES, type BlockedEntry } from "../../lib/types-blocked";
import { ecosystemLabel } from "../package-browser/ecosystem-map";
import { EcosystemGlyphTile } from "../package-browser/ecosystems";
import { packageHref, packageIdentity, rowActions } from "./blocked-logic";
import {
  gateLabel,
  statusLabel,
  useBlockedMessages,
} from "./blocked-packages.messages";
import { HostedMark } from "./hosted-mark";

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
  /** Opens the entry's drawer (a plain click on the package when `onOpenHref` is absent, and the menu's View details). */
  onOpenEntry: (entry: BlockedEntry) => void;
  /** Makes the package a link to the package browser; a plain click calls this, a modified one follows the href. */
  onOpenHref?: (href: string) => void;
  /** The person may write; with the handlers below it decides which menu items show. */
  canWrite?: boolean;
  onRecheck?: (entry: BlockedEntry) => void;
  onAddException?: (entry: BlockedEntry) => void;
}

/** Columns in the order a reviewer reads a row: what, which check, what happened, whether it still holds, when. */
export function useBlockedColumns(
  zone: string,
  {
    onOpenEntry,
    onOpenHref,
    canWrite = false,
    onRecheck,
    onAddException,
  }: BlockedColumnOptions,
): readonly TableColumn<BlockedEntry>[] {
  const t = useBlockedMessages();
  return useMemo<readonly TableColumn<BlockedEntry>[]>(() => {
    return [
      {
        id: "package",
        header: t.colPackage,
        priority: 1,
        identity: true,
        mono: true,
        minWidth: 240,
        sortable: true,
        sortValue: (e) => packageIdentity(e),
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
            {e.hosted ? <HostedMark label={t.hostedMark} /> : null}
          </span>
        ),
      },
      {
        id: "gate",
        header: t.colGate,
        priority: 2,
        minWidth: 170,
        sortable: true,
        sortValue: (e) => gateLabel(e.gate),
        cell: (e) => gateLabel(e.gate),
      },
      {
        id: "status",
        header: t.colStatus,
        priority: 1,
        width: 110,
        sortable: true,
        // Active blocks first, then resolved, then excepted.
        sortValue: (e) => BLOCK_STATUSES.indexOf(e.status),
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
        sortable: true,
        sortValue: (e) => new Date(e.last_blocked_at),
        cell: (e) => <Timestamp iso={e.last_blocked_at} timeZone={zone} />,
      },
      {
        id: "pulls",
        header: t.colBlockedPulls,
        priority: 3,
        kind: "numeric",
        width: 140,
        sortable: true,
        sortValue: (e) => e.block_count,
        cell: (e) => formatNumber(e.block_count),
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
              </DropdownMenuContent>
            </DropdownMenu>
          );
        },
      },
    ];
  }, [t, zone, onOpenEntry, onOpenHref, canWrite, onRecheck, onAddException]);
}
