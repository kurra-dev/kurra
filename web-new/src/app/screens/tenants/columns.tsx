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
import type { TenantRow } from "./tenants-model";
import type { TenantsMessages } from "./tenants.messages";

/** Why an action is unavailable for one tenant, or nothing when it is. */
export interface RowGates {
  rename: string | undefined;
  switch: string | undefined;
  grant: string | undefined;
  delete: string | undefined;
  restore: string | undefined;
}

export interface ColumnOptions {
  /** The screen's copy: this builder isn't a component, so it can't call the hook. */
  messages: TenantsMessages;
  zone: string;
  currentId: string;
  /** The member counts could not be read: the column says so instead of showing zeros. */
  membersKnown: boolean;
  /** The server counts registries (a newer server): the column is shown. */
  showRegistries: boolean;
  gates: (row: TenantRow) => RowGates;
  onOpen: (row: TenantRow) => void;
  onRename: (row: TenantRow) => void;
  onSwitch: (row: TenantRow) => void;
  onGrant: (row: TenantRow) => void;
  onDelete: (row: TenantRow) => void;
  onRestore: (row: TenantRow) => void;
  onCopySlug: (row: TenantRow) => void;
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

const reason = (why: string | undefined) =>
  why ? { unavailable: { reason: why } } : {};

/** Name (identity, with the current tag), slug, how many people have an account, and when it was added. */
export function tenantColumns({
  messages: t,
  zone,
  currentId,
  membersKnown,
  showRegistries,
  gates,
  onOpen,
  onRename,
  onSwitch,
  onGrant,
  onDelete,
  onRestore,
  onCopySlug,
}: ColumnOptions): readonly TableColumn<TenantRow>[] {
  // A removed tenant is ghosted: the facts stay readable, the colour steps back.
  const ghost = (row: TenantRow) => (row.removed ? "text-fg-muted" : undefined);
  const registries: TableColumn<TenantRow>[] = showRegistries
    ? [
        {
          id: "registries",
          header: t.colRegistries,
          priority: 3,
          width: 120,
          cell: (row) =>
            row.registries !== undefined ? (
              <span className={ghost(row)}>{row.registries}</span>
            ) : (
              <span className="text-fg-subtle">{EMPTY_VALUE}</span>
            ),
        },
      ]
    : [];
  return [
    {
      id: "name",
      header: t.colName,
      priority: 1,
      identity: true,
      sortable: true,
      minWidth: 220,
      cell: (row) => (
        <span className="flex min-w-0 items-center gap-2">
          <Link
            href={`?tenant=${encodeURIComponent(row.id)}`}
            truncate
            onClick={(event) => {
              // A plain click opens the drawer in place; a modified one (new tab) follows the href.
              if (!PLAIN_CLICK(event)) return;
              event.preventDefault();
              onOpen(row);
            }}
          >
            {row.name}
          </Link>
          {row.id === currentId ? <Badge>{t.currentTag}</Badge> : null}
          {row.removed ? <Badge>{t.removedTag}</Badge> : null}
        </span>
      ),
    },
    {
      id: "slug",
      header: t.colSlug,
      priority: 2,
      sortable: true,
      minWidth: 160,
      mono: true,
      truncate: "end",
      cell: (row) => <span className={ghost(row)}>{row.slug}</span>,
    },
    {
      id: "members",
      header: t.colMembers,
      priority: 2,
      sortable: true,
      width: 120,
      cell: (row) =>
        membersKnown && row.members !== undefined ? (
          <span className={ghost(row)}>{row.members}</span>
        ) : (
          <span className="text-fg-subtle">
            {EMPTY_VALUE}
            <span className="sr-only">{t.membersUnknown}</span>
          </span>
        ),
    },
    ...registries,
    {
      id: "created",
      header: t.colCreated,
      priority: 3,
      sortable: true,
      width: 140,
      cell: (row) => (
        <span className={ghost(row)}>
          <Timestamp iso={row.created_at} timeZone={zone} format="date-long" />
        </span>
      ),
    },
    {
      id: "actions",
      header: t.colActions,
      kind: "actions",
      priority: 1,
      width: 56,
      cell: (row) => {
        const gate = gates(row);
        return (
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
                icon={<Icon name="copy" size={16} />}
                onSelect={() => onCopySlug(row)}
              >
                {t.copySlug}
              </DropdownMenuItem>
              {row.removed ? (
                <DropdownMenuItem
                  icon={<Icon name="undo" size={16} />}
                  {...reason(gate.restore)}
                  onSelect={() => onRestore(row)}
                >
                  {t.restoreAction}
                </DropdownMenuItem>
              ) : (
                <>
                  <DropdownMenuItem
                    icon={<Icon name="edit" size={16} />}
                    {...reason(gate.rename)}
                    onSelect={() => onRename(row)}
                  >
                    {t.renameAction}
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    icon={<Icon name="tree" size={16} />}
                    {...reason(gate.switch)}
                    onSelect={() => onSwitch(row)}
                  >
                    {t.switchAction}
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    icon={<Icon name="key" size={16} />}
                    {...reason(gate.grant)}
                    onSelect={() => onGrant(row)}
                  >
                    {t.grantAction}
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    variant="danger"
                    icon={<Icon name="delete" size={16} />}
                    {...reason(gate.delete)}
                    onSelect={() => onDelete(row)}
                  >
                    {t.deleteAction}
                  </DropdownMenuItem>
                </>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        );
      },
    },
  ];
}
