import { Badge } from "@/components/badge";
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
import { EMPTY_VALUE } from "@/hooks";

import { Timestamp } from "../../lib/timestamp";
import type { Registry, UpstreamCredential } from "../../lib/types-registries";
import { tileProps } from "../package-detail/ecosystem";
import {
  credentialLabel,
  isDefaultMirror,
  isPurgeable,
  isRestorable,
} from "../registry-common/registry-model";
import { RegistryStatusIcon } from "../registry-common/registry-status";
import { statusText } from "../registry-common/status-text";
import { addressOf, mirrorHref, upstreamCell } from "./mirrors-model";
import type { MirrorsMessages } from "./mirrors.messages";

export interface ColumnOptions {
  /** The page's copy: columns are built outside a component, so the page passes it in. */
  messages: MirrorsMessages;
  zone: string;
  now: Date;
  canAdmin: boolean;
  canHardDelete: boolean;
  /** Why Restore is unavailable when the tenant is at its mirror limit; undefined when it is not. */
  atLimitReason?: string | undefined;
  /** Undefined when the person cannot read credentials. */
  credentials: ReadonlyMap<string, UpstreamCredential> | undefined;
  onOpen: (row: Registry) => void;
  onEdit: (row: Registry) => void;
  onRemove: (row: Registry) => void;
  onRestore: (row: Registry) => void;
  onPurge: (row: Registry) => void;
  onCopyAddress: (row: Registry) => void;
}

/** Status first (leading edge), then what the mirror is, how clients reach it, where it pulls from, and who it signs in as. */
export function mirrorColumns({
  messages: t,
  zone,
  now,
  canAdmin,
  canHardDelete,
  atLimitReason,
  credentials,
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
        <span className="flex min-w-0 items-center gap-2">
          <Link
            href={mirrorHref(r.id)}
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
          {isDefaultMirror(r) ? <Badge>{t.defaultTag}</Badge> : null}
        </span>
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
      minWidth: 170,
      mono: true,
      truncate: "end",
      cell: (r) => addressOf(r),
    },
    {
      id: "upstream",
      header: t.colUpstream,
      priority: 2,
      sortable: true,
      minWidth: 190,
      mono: true,
      truncate: "end",
      cell: (r) => upstreamCell(r) || EMPTY_VALUE,
    },
    {
      id: "credential",
      header: t.colCredential,
      priority: 2,
      sortable: true,
      minWidth: 150,
      cell: (r) => {
        if (!r.upstream_credential_id)
          return <span className="text-fg-muted">{t.credentialNone}</span>;
        if (!credentials)
          return (
            <span className="text-fg-subtle">
              {EMPTY_VALUE}
              <span className="sr-only">{t.credentialHidden}</span>
            </span>
          );
        const c = credentials.get(r.upstream_credential_id);
        return c ? (
          <span className="min-w-0 truncate">{credentialLabel(c)}</span>
        ) : (
          <span className="text-fg-muted">{t.credentialMissing}</span>
        );
      },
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
        const unavailableAdmin = canAdmin
          ? {}
          : { unavailable: { reason: t.needsAdmin } };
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
                    {...unavailableAdmin}
                    onSelect={() => onEdit(r)}
                  >
                    {t.editAction}
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    variant="danger"
                    icon={<Icon name="delete" size={16} />}
                    {...unavailableAdmin}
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
