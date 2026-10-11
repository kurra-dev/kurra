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

import { Timestamp } from "../../lib/timestamp";
import { RoleName } from "./role-name";
import type { ServicePrincipal } from "../../lib/types-service-principals";
import type { ServicePrincipalsMessages } from "./service-principals.messages";

export interface ColumnOptions {
  /** The screen's copy: this builder isn't a component, so it can't call the hook. */
  messages: ServicePrincipalsMessages;
  roleName: (name: string) => string;
  /** The Roles page's address for a role; undefined when it can't be opened. */
  roleHref: (name: string) => string | undefined;
  zone: string;
  canWrite: boolean;
  onOpen: (row: ServicePrincipal) => void;
  onEdit: (row: ServicePrincipal) => void;
  onToggle: (row: ServicePrincipal) => void;
  onDelete: (row: ServicePrincipal) => void;
}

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

/** Name (a link to its page), role, status, live tokens and when it was created. Writes are unavailable with the reason. */
export function servicePrincipalColumns({
  messages: t,
  roleName,
  roleHref,
  zone,
  canWrite,
  onOpen,
  onEdit,
  onToggle,
  onDelete,
}: ColumnOptions): readonly TableColumn<ServicePrincipal>[] {
  const gate = canWrite ? {} : { unavailable: { reason: t.needsWrite } };
  return [
    {
      id: "name",
      header: t.colName,
      priority: 1,
      identity: true,
      sortable: true,
      sortValue: (row) => row.name,
      minWidth: 220,
      cell: (row) => (
        <span className="flex min-w-0 flex-col">
          <Link
            href={`?principal=${encodeURIComponent(row.id)}`}
            truncate
            onClick={(event) => {
              // A plain click opens the page in place; a modified one (new tab) follows the href.
              if (!PLAIN_CLICK(event)) return;
              event.preventDefault();
              onOpen(row);
            }}
          >
            {row.name}
          </Link>
          {row.description ? (
            <span className="min-w-0 truncate text-small text-fg-muted">
              {row.description}
            </span>
          ) : null}
        </span>
      ),
    },
    {
      id: "role",
      header: t.colRole,
      priority: 1,
      sortable: true,
      sortValue: (row) => roleName(row.role),
      minWidth: 140,
      cell: (row) => (
        <RoleName label={roleName(row.role)} href={roleHref(row.role)} />
      ),
    },
    {
      id: "status",
      header: t.colStatus,
      priority: 1,
      sortable: true,
      // Active before off.
      sortValue: (row) => (row.disabled ? 1 : 0),
      width: 130,
      cell: (row) =>
        row.disabled ? (
          <Badge variant="outline">{t.statusOff}</Badge>
        ) : (
          <Badge>{t.statusActive}</Badge>
        ),
    },
    {
      id: "tokens",
      header: t.colTokens,
      kind: "numeric",
      priority: 2,
      sortable: true,
      sortValue: (row) => row.token_count,
      width: 100,
      cell: (row) => t.tokenTotal(row.token_count),
    },
    {
      id: "created",
      header: t.colCreated,
      priority: 2,
      sortable: true,
      sortValue: (row) => new Date(row.created_at),
      width: 150,
      cell: (row) => (
        <Timestamp iso={row.created_at} timeZone={zone} format="date-long" />
      ),
    },
    {
      id: "actions",
      header: t.colActions,
      kind: "actions",
      priority: 1,
      width: 56,
      cell: (row) => (
        <DropdownMenu>
          <DropdownMenuRowActionsTrigger rowName={row.name} />
          <DropdownMenuContent align="end">
            <DropdownMenuItem
              icon={<Icon name="list" size={16} />}
              onSelect={() => onOpen(row)}
            >
              {t.openDetails}
            </DropdownMenuItem>
            <DropdownMenuItem
              icon={<Icon name="edit" size={16} />}
              {...gate}
              onSelect={() => onEdit(row)}
            >
              {t.editAction}
            </DropdownMenuItem>
            <DropdownMenuItem
              icon={<Icon name={row.disabled ? "check" : "lock"} size={16} />}
              {...gate}
              onSelect={() => onToggle(row)}
            >
              {row.disabled ? t.turnOnAction : t.turnOffAction}
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem
              variant="danger"
              icon={<Icon name="delete" size={16} />}
              {...gate}
              onSelect={() => onDelete(row)}
            >
              {t.deleteAction}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      ),
    },
  ];
}
