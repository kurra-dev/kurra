import { Avatar } from "@/components/avatar";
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
import { EMPTY_VALUE } from "@/hooks";

import { Timestamp } from "../../lib/timestamp";
import type { TenantUser } from "../../lib/types-members";
import type { MembersMessages } from "./members.messages";
import { SsoGrantedTag } from "./sso-granted-tag";

export interface ColumnOptions {
  /** The screen's copy: this builder isn't a component, so it can't call the hook. */
  messages: MembersMessages;
  zone: string;
  selfId: string;
  canWrite: boolean;
  canRevoke: boolean;
  /** Whether the whole list was read: only then is "the only admin" known. */
  soleAdminId: string | undefined;
  onOpen: (row: TenantUser) => void;
  onChangeRole: (row: TenantUser) => void;
  onSignOut: (row: TenantUser) => void;
  onRemove: (row: TenantUser) => void;
  onCopyEmail: (row: TenantUser) => void;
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

/** Who (identity), what they can do, when they were last here and when they joined. */
export function memberColumns({
  messages: t,
  zone,
  selfId,
  canWrite,
  canRevoke,
  soleAdminId,
  onOpen,
  onChangeRole,
  onSignOut,
  onRemove,
  onCopyEmail,
}: ColumnOptions): readonly TableColumn<TenantUser>[] {
  const writeGate = canWrite ? {} : { unavailable: { reason: t.needsWrite } };
  const revokeGate = canRevoke
    ? {}
    : { unavailable: { reason: t.needsRevoke } };
  const statusColumns: readonly TableColumn<TenantUser>[] = [
    {
      id: "status",
      header: t.colStatus,
      priority: 2,
      sortable: true,
      // Active before pending; no status last.
      sortValue: (u) =>
        u.status === "active" ? 0 : u.status === "pending" ? 1 : null,
      width: 150,
      cell: (u) =>
        u.status ? (
          <Badge>
            {u.status === "active" ? t.statusActive : t.statusPending}
          </Badge>
        ) : (
          <span className="text-fg-muted">{EMPTY_VALUE}</span>
        ),
    },
    {
      id: "signin",
      header: t.colSignIn,
      priority: 2,
      sortable: true,
      sortValue: (u) =>
        u.auth_providers?.length
          ? u.auth_providers.map((p) => t.providerLabel(p)).join(", ")
          : null,
      minWidth: 120,
      cell: (u) =>
        u.auth_providers?.length ? (
          <span className="flex flex-wrap items-center gap-1">
            {u.auth_providers.map((p) => (
              <Badge key={p} variant="outline">
                {t.providerLabel(p)}
              </Badge>
            ))}
          </span>
        ) : (
          <span className="text-fg-muted">{t.noProviders}</span>
        ),
    },
  ];
  const countColumns: readonly TableColumn<TenantUser>[] = [
    {
      id: "sessions",
      header: t.colSessions,
      kind: "numeric",
      priority: 3,
      hiddenByDefault: true,
      sortable: true,
      sortValue: (u) => u.session_count,
      width: 110,
      cell: (u) =>
        typeof u.session_count === "number" ? (
          u.session_count
        ) : (
          <span className="text-fg-muted">{EMPTY_VALUE}</span>
        ),
    },
    {
      id: "tokens",
      header: t.colTokens,
      kind: "numeric",
      priority: 3,
      hiddenByDefault: true,
      sortable: true,
      sortValue: (u) => u.token_count,
      width: 110,
      cell: (u) =>
        typeof u.token_count === "number" ? (
          u.token_count
        ) : (
          <span className="text-fg-muted">{EMPTY_VALUE}</span>
        ),
    },
  ];
  return [
    {
      id: "member",
      header: t.colMember,
      priority: 1,
      identity: true,
      sortable: true,
      sortValue: (u) => u.email,
      minWidth: 240,
      cell: (u) => (
        <span className="flex min-w-0 items-center gap-2">
          <Avatar name={u.email} size="sm" paired />
          <Link
            href={`?member=${encodeURIComponent(u.id)}`}
            truncate
            onClick={(event) => {
              // A plain click opens the drawer in place; a modified one (new tab) follows the href.
              if (!PLAIN_CLICK(event)) return;
              event.preventDefault();
              onOpen(u);
            }}
          >
            {u.email}
          </Link>
          {u.display_name ? (
            <span className="min-w-0 truncate text-small text-fg-muted">
              {u.display_name}
            </span>
          ) : null}
          {u.id === selfId ? <Badge>{t.you}</Badge> : null}
        </span>
      ),
    },
    {
      id: "role",
      header: t.colRole,
      priority: 1,
      sortable: true,
      sortValue: (u) => u.role || null,
      minWidth: 150,
      cell: (u) =>
        u.role ? (
          <span className="flex flex-wrap items-center gap-1">
            <Badge>{t.roleName(u.role)}</Badge>
            {u.sso_connection ? (
              <SsoGrantedTag connection={u.sso_connection} messages={t} />
            ) : null}
          </span>
        ) : (
          <span className="text-fg-muted">{t.noRole}</span>
        ),
    },
    ...statusColumns,
    {
      id: "active",
      header: t.colActive,
      priority: 2,
      sortable: true,
      sortValue: (u) => (u.last_active_at ? new Date(u.last_active_at) : null),
      width: 150,
      cell: (u) =>
        u.last_active_at ? (
          <Timestamp
            iso={u.last_active_at}
            timeZone={zone}
            format="date-long"
          />
        ) : (
          <span className="text-fg-muted">{t.neverActive}</span>
        ),
    },
    {
      id: "added",
      header: t.colAdded,
      priority: 3,
      sortable: true,
      sortValue: (u) => new Date(u.created_at),
      width: 130,
      cell: (u) => (
        <Timestamp iso={u.created_at} timeZone={zone} format="date-long" />
      ),
    },
    ...countColumns,
    {
      id: "actions",
      header: t.colActions,
      kind: "actions",
      priority: 1,
      width: 56,
      cell: (u) => (
        <DropdownMenu>
          <DropdownMenuRowActionsTrigger rowName={u.email} />
          <DropdownMenuContent align="end">
            <DropdownMenuItem
              icon={<Icon name="list" size={16} />}
              onSelect={() => onOpen(u)}
            >
              {t.openDetails}
            </DropdownMenuItem>
            <DropdownMenuItem
              icon={<Icon name="copy" size={16} />}
              onSelect={() => onCopyEmail(u)}
            >
              {t.copyEmail}
            </DropdownMenuItem>
            <DropdownMenuItem
              icon={<Icon name="edit" size={16} />}
              {...(u.id === soleAdminId
                ? { unavailable: { reason: t.soleAdmin } }
                : writeGate)}
              onSelect={() => onChangeRole(u)}
            >
              {t.changeRole}
            </DropdownMenuItem>
            <DropdownMenuItem
              icon={<Icon name="retry" size={16} />}
              {...revokeGate}
              onSelect={() => onSignOut(u)}
            >
              {t.revokeSessions}
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem
              variant="danger"
              icon={<Icon name="delete" size={16} />}
              {...(u.id === selfId
                ? { unavailable: { reason: t.selfRemove } }
                : u.id === soleAdminId
                  ? { unavailable: { reason: t.soleAdmin } }
                  : writeGate)}
              onSelect={() => onRemove(u)}
            >
              {t.removeAction}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      ),
    },
  ];
}
