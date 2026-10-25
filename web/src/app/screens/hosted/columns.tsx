import { Badge } from "@/components/badge";
import { CopyControl } from "@/components/copy-control";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRowActionsTrigger,
  DropdownMenuSeparator,
} from "@/components/dropdown-menu";
import { EcosystemTile } from "@/components/ecosystem-tile";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import type { TableColumn } from "@/components/table";

import { Timestamp } from "../../lib/timestamp";
import type { Registry } from "../../lib/types-registries";
import { tileProps } from "../package-detail/ecosystem";
import {
  clientUrl,
  isPurgeable,
  isRestorable,
  shortUrl,
} from "../registry-common/registry-model";
import { RegistryStatusIcon } from "../registry-common/registry-status";
import { statusText } from "../registry-common/status-text";
import { hostedHref } from "./hosted-model";
import type { HostedMessages } from "./hosted.messages";

export interface ColumnOptions {
  messages: HostedMessages;
  zone: string;
  now: Date;
  origin: string;
  canAdmin: boolean;
  canHardDelete: boolean;
  /** Why Restore is unavailable when the tenant is at its hosted registry limit; undefined when it is not. */
  atLimitReason?: string | undefined;
  onOpen: (row: Registry) => void;
  onEdit: (row: Registry) => void;
  onRemove: (row: Registry) => void;
  onRestore: (row: Registry) => void;
  onPurge: (row: Registry) => void;
  onCopyAddress: (row: Registry) => void;
}

/** Status first, then what it is, where clients publish and install, and the rules that guard it. */
export function hostedColumns({
  messages: t,
  zone,
  now,
  origin,
  canAdmin,
  canHardDelete,
  atLimitReason,
  onOpen,
  onEdit,
  onRemove,
  onRestore,
  onPurge,
  onCopyAddress,
}: ColumnOptions): readonly TableColumn<Registry>[] {
  return [
    {
      id: "status",
      header: t.colStatus,
      kind: "status",
      priority: 1,
      sortable: true,
      width: 56,
      statusLabel: (r) => statusText(r, now),
      cell: (r) => <RegistryStatusIcon registry={r} now={now} />,
    },
    {
      id: "name",
      header: t.colName,
      priority: 1,
      identity: true,
      sortable: true,
      minWidth: 160,
      cell: (r) => (
        <Link
          href={hostedHref(r.id)}
          truncate
          onClick={(event) => {
            // A plain click opens the drawer in place; a modified one (new tab) follows the href.
            if (
              event.button !== 0 ||
              event.metaKey ||
              event.ctrlKey ||
              event.shiftKey ||
              event.altKey
            )
              return;
            event.preventDefault();
            onOpen(r);
          }}
        >
          {r.display_name}
        </Link>
      ),
    },
    {
      id: "ecosystem",
      header: t.colEcosystem,
      priority: 1,
      sortable: true,
      width: 150,
      cell: (r) => (
        <EcosystemTile {...tileProps(r.ecosystem)} variant="named" size="sm" />
      ),
    },
    {
      id: "address",
      header: t.colAddress,
      priority: 2,
      sortable: true,
      minWidth: 240,
      cell: (r) => {
        const url = clientUrl(r, origin);
        return (
          <span className="flex min-w-0 items-center gap-1">
            <span className="min-w-0 truncate text-mono">{shortUrl(url)}</span>
            <CopyControl
              variant="inline"
              value={url}
              noun={t.copyAddressNoun(r.display_name)}
            />
          </span>
        );
      },
    },
    {
      id: "strict",
      header: t.colStrict,
      priority: 2,
      sortable: true,
      width: 120,
      cell: (r) =>
        (r.strict_mode ?? true) ? (
          <Badge>{t.strictOn}</Badge>
        ) : (
          <span className="text-fg-muted">{t.strictOff}</span>
        ),
    },
    {
      id: "retention",
      header: t.colRetention,
      priority: 3,
      sortable: true,
      width: 110,
      cell: (r) => t.retentionCell(r.retention_days),
    },
    {
      id: "created",
      header: t.colCreated,
      priority: 3,
      sortable: true,
      width: 130,
      cell: (r) => (
        <Timestamp iso={r.created_at} timeZone={zone} format="date-long" />
      ),
    },
    {
      id: "actions",
      header: t.colActions,
      kind: "actions",
      priority: 1,
      width: 56,
      cell: (r) => {
        const gate = canAdmin ? {} : { unavailable: { reason: t.needsAdmin } };
        // Permission wins over the limit.
        const restoreReason = canAdmin ? atLimitReason : t.needsAdmin;
        const restoreGate = restoreReason
          ? { unavailable: { reason: restoreReason } }
          : {};
        return (
          <DropdownMenu>
            <DropdownMenuRowActionsTrigger rowName={r.display_name} />
            <DropdownMenuContent align="end">
              <DropdownMenuItem
                icon={<Icon name="list" size={16} />}
                onSelect={() => onOpen(r)}
              >
                {t.openDetails}
              </DropdownMenuItem>
              <DropdownMenuItem
                icon={<Icon name="copy" size={16} />}
                onSelect={() => onCopyAddress(r)}
              >
                {t.copyAddress}
              </DropdownMenuItem>
              {r.state === "active" ? (
                <>
                  <DropdownMenuItem
                    icon={<Icon name="edit" size={16} />}
                    {...gate}
                    onSelect={() => onEdit(r)}
                  >
                    {t.editAction}
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    variant="danger"
                    icon={<Icon name="delete" size={16} />}
                    {...gate}
                    onSelect={() => onRemove(r)}
                  >
                    {t.removeAction}
                  </DropdownMenuItem>
                </>
              ) : null}
              {r.state === "removed" ? (
                <>
                  <DropdownMenuSeparator />
                  {isRestorable(r, now) ? (
                    <DropdownMenuItem
                      icon={<Icon name="undo" size={16} />}
                      {...restoreGate}
                      onSelect={() => onRestore(r)}
                    >
                      {t.restoreAction}
                    </DropdownMenuItem>
                  ) : null}
                  {isPurgeable(r) ? (
                    <DropdownMenuItem
                      variant="danger"
                      icon={<Icon name="delete" size={16} />}
                      {...(canHardDelete
                        ? {}
                        : { unavailable: { reason: t.needsHardDelete } })}
                      onSelect={() => onPurge(r)}
                    >
                      {t.purgeAction}
                    </DropdownMenuItem>
                  ) : null}
                </>
              ) : null}
            </DropdownMenuContent>
          </DropdownMenu>
        );
      },
    },
  ];
}
