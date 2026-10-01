import { Badge } from "@/components/badge";
import { EcosystemTile } from "@/components/ecosystem-tile";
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
import { EMPTY_VALUE } from "@/hooks";

import { Timestamp } from "../../lib/timestamp";
import type {
  UpstreamCredential,
  UpstreamRow,
} from "../../lib/types-upstreams";
import { HealthIcon } from "./health-pill";
import { tileProps } from "../package-detail/ecosystem";
import {
  credentialLabel,
  healthLabel,
  healthText,
  shortTarget,
  upstreamHref,
  usesHostname,
} from "./upstreams-model";
import { upstreamsMessages as t } from "./upstreams.messages";

export interface ColumnOptions {
  zone: string;
  canWrite: boolean;
  /** Undefined when the person cannot read credentials. */
  credentials: ReadonlyMap<string, UpstreamCredential> | undefined;
  onOpen: (row: UpstreamRow) => void;
  onDelete: (row: UpstreamRow) => void;
  onCopyAddress: (row: UpstreamRow) => void;
  onManageCredential: () => void;
}

/** Health first (leading edge), then what the upstream is, how clients reach it, where it pulls from, and who it signs in as. */
export function upstreamColumns({
  zone,
  canWrite,
  credentials,
  onOpen,
  onDelete,
  onCopyAddress,
  onManageCredential,
}: ColumnOptions): readonly TableColumn<UpstreamRow>[] {
  return [
    {
      id: "health",
      header: t.colHealth,
      kind: "status",
      priority: 1,
      width: 56,
      statusLabel: (r) =>
        r.health ? healthText(r.health) : healthLabel(r.health),
      cell: (r) =>
        r.health ? (
          <HealthIcon health={r.health} />
        ) : (
          <span className="text-fg-subtle">
            {EMPTY_VALUE}
            <span className="sr-only">{t.healthNotTracked}</span>
          </span>
        ),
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
            href={upstreamHref(r.id)}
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
            {r.name}
          </Link>
          {r.kind === "published" ? <Badge>{t.publishedTag}</Badge> : null}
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
      minWidth: 170,
      mono: true,
      truncate: "end",
      cell: (r) =>
        usesHostname(r.ecosystem) ? r.address : `/${r.ecosystem}/${r.address}/`,
    },
    {
      id: "upstream",
      header: t.colUpstream,
      priority: 2,
      minWidth: 190,
      mono: true,
      truncate: "end",
      cell: (r) =>
        r.target ? (
          shortTarget(r.target)
        ) : (
          <span className="text-fg-muted">{t.selfHosted}</span>
        ),
    },
    {
      id: "credential",
      header: t.colCredential,
      priority: 2,
      minWidth: 150,
      cell: (r) => {
        if (!credentials)
          return (
            <span className="text-fg-subtle">
              {EMPTY_VALUE}
              <span className="sr-only">{t.credentialHidden}</span>
            </span>
          );
        const c = credentials.get(r.id);
        return c ? (
          <span className="min-w-0 truncate">{credentialLabel(c)}</span>
        ) : (
          <span className="text-fg-muted">{t.credentialNone}</span>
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
      cell: (r) => (
        <DropdownMenu>
          <DropdownMenuRowActionsTrigger rowName={r.name} />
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
            <DropdownMenuItem
              icon={<Icon name="key" size={16} />}
              onSelect={onManageCredential}
            >
              {t.manageCredential}
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem
              variant="danger"
              icon={<Icon name="delete" size={16} />}
              {...(canWrite ? {} : { unavailable: { reason: t.needsWrite } })}
              onSelect={() => onDelete(r)}
            >
              {t.deleteAction}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      ),
    },
  ];
}
