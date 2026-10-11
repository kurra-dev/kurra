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
import type { TableColumn } from "@/components/table";

import { Timestamp } from "../../lib/timestamp";
import { ORG_ROLES } from "../../lib/types-org-members";
import type { OrgMemberRow } from "./org-members-model";
import type { OrgMembersMessages } from "./org-members.messages";

export interface ColumnOptions {
  /** The screen's copy: this builder isn't a component, so it can't call the hook. */
  messages: OrgMembersMessages;
  zone: string;
  selfId: string;
  canWrite: boolean;
  /** The only owner's id, when there is exactly one. */
  lastOwnerId: string | undefined;
  onChangeRole: (row: OrgMemberRow) => void;
  onRemove: (row: OrgMemberRow) => void;
}

/** Who, which organization role, where they have accounts, and when the role was granted. */
export function orgMemberColumns({
  messages: t,
  zone,
  selfId,
  canWrite,
  lastOwnerId,
  onChangeRole,
  onRemove,
}: ColumnOptions): readonly TableColumn<OrgMemberRow>[] {
  const gate = (row: OrgMemberRow) =>
    !canWrite
      ? { unavailable: { reason: t.needsWrite } }
      : row.id === lastOwnerId
        ? { unavailable: { reason: t.lastOwnerShort } }
        : {};
  return [
    {
      id: "member",
      header: t.colMember,
      priority: 1,
      identity: true,
      sortable: true,
      sortValue: (row) => row.email ?? row.id,
      minWidth: 240,
      cell: (row) => (
        <span className="flex min-w-0 items-center gap-2">
          <Avatar name={row.email ?? row.id} size="sm" paired />
          <span
            className={
              row.email ? "min-w-0 truncate" : "min-w-0 truncate text-mono"
            }
          >
            {row.email ?? row.id}
          </span>
          {row.id === selfId ? <Badge>{t.you}</Badge> : null}
        </span>
      ),
    },
    {
      id: "role",
      header: t.colRole,
      priority: 1,
      sortable: true,
      // Owner, then auditor, then viewer.
      sortValue: (row) => ORG_ROLES.indexOf(row.role),
      minWidth: 150,
      cell: (row) => <Badge>{t.roleName(row.role)}</Badge>,
    },
    {
      id: "tenants",
      header: t.colTenants,
      priority: 3,
      sortable: true,
      sortValue: (row) =>
        row.tenants.length > 0 ? row.tenants.join(", ") : null,
      minWidth: 160,
      cell: (row) =>
        row.tenants.length > 0 ? (
          <span className="min-w-0 truncate">{t.tenantList(row.tenants)}</span>
        ) : (
          <span className="text-fg-muted">{t.noTenants}</span>
        ),
    },
    {
      id: "granted",
      header: t.colGranted,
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
          <DropdownMenuRowActionsTrigger rowName={row.email ?? row.id} />
          <DropdownMenuContent align="end">
            <DropdownMenuItem
              icon={<Icon name="edit" size={16} />}
              {...gate(row)}
              onSelect={() => onChangeRole(row)}
            >
              {t.changeRole}
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem
              variant="danger"
              icon={<Icon name="delete" size={16} />}
              {...gate(row)}
              onSelect={() => onRemove(row)}
            >
              {t.removeAction}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      ),
    },
  ];
}
