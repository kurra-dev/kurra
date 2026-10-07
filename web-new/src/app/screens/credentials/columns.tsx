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
import type { UpstreamCredential } from "../../lib/types-registries";
import {
  SCHEME_LABEL,
  mirrorLink,
  mirrorUseLabel,
  type UsageMap,
} from "./credentials-model";
import type { CredentialsMessages } from "./credentials.messages";

export type { UsageMap };
export type UsageReason = "permission" | "error" | "pending" | null;

export interface ColumnOptions {
  /** The screen's copy in the active locale. */
  messages: CredentialsMessages;
  zone: string;
  canWrite: boolean;
  /** The server sends `secret_rotated_at` and `last_used_at`: the two optional columns exist. */
  showRotation: boolean;
  /** This person can open a mirror (registries:read): its name is a link, else plain text. */
  canOpenMirrors: boolean;
  /** Undefined when which mirrors use each credential is not known. */
  usage: UsageMap | undefined;
  /** Why it is not known: no permission, the lists failed, or they are still loading. */
  usageReason: UsageReason;
  mirrorsPath: string;
  onOpen: (row: UpstreamCredential) => void;
  onEdit: (row: UpstreamCredential) => void;
  onRotate: (row: UpstreamCredential) => void;
  onDelete: (row: UpstreamCredential) => void;
  onCopyName: (row: UpstreamCredential) => void;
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

/** How many mirror links the cell shows before "+N more" opens the inspector. */
const SHOWN = 2;

/** Name (identity), then how it signs in, who uses it, and when it was made and last changed. */
export function credentialColumns({
  messages: t,
  zone,
  canWrite,
  showRotation,
  canOpenMirrors,
  usage,
  usageReason,
  mirrorsPath,
  onOpen,
  onEdit,
  onRotate,
  onDelete,
  onCopyName,
}: ColumnOptions): readonly TableColumn<UpstreamCredential>[] {
  const gate = canWrite ? {} : { unavailable: { reason: t.needsWrite } };
  return [
    {
      id: "name",
      header: t.colName,
      priority: 1,
      identity: true,
      sortable: true,
      minWidth: 180,
      cell: (c) => (
        <Link
          href={`?credential=${encodeURIComponent(c.id)}`}
          truncate
          onClick={(event) => {
            // A plain click opens the drawer in place; a modified one (new tab) follows the href.
            if (!PLAIN_CLICK(event)) return;
            event.preventDefault();
            onOpen(c);
          }}
        >
          {c.name}
        </Link>
      ),
    },
    {
      id: "scheme",
      header: t.colScheme,
      priority: 2,
      sortable: true,
      width: 120,
      cell: (c) => SCHEME_LABEL[c.scheme],
    },
    {
      id: "username",
      header: t.colUsername,
      priority: 3,
      minWidth: 120,
      mono: true,
      truncate: "end",
      cell: (c) => c.username || EMPTY_VALUE,
    },
    {
      id: "used",
      header: t.colUsedBy,
      priority: 2,
      sortable: true,
      minWidth: 220,
      cell: (c) => {
        if (!usage)
          return (
            <span className="text-fg-subtle">
              {EMPTY_VALUE}
              <span className="sr-only">
                {usageReason === "error"
                  ? t.usageFailed
                  : usageReason === "pending"
                    ? t.usageLoading
                    : t.usageUnknown}
              </span>
            </span>
          );
        const list = usage.get(c.id) ?? [];
        if (list.length === 0)
          return <span className="text-fg-muted">{t.notUsed}</span>;
        const more = list.length - SHOWN;
        return (
          <span className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
            {list.slice(0, SHOWN).map((m) => {
              const label = mirrorUseLabel(m, t.mirrorFallback);
              const text =
                m.state === "active"
                  ? label
                  : m.state === "removed"
                    ? t.mirrorNameRemoved(label)
                    : t.mirrorNamePurged(label);
              return canOpenMirrors ? (
                <Link key={m.id} href={mirrorLink(mirrorsPath, m)} truncate>
                  {text}
                </Link>
              ) : (
                <span key={m.id} className="min-w-0 truncate">
                  {text}
                </span>
              );
            })}
            {more > 0 ? (
              <Link
                href={`?credential=${encodeURIComponent(c.id)}`}
                aria-label={t.moreMirrorsLabel(more, c.name)}
                onClick={(event) => {
                  if (!PLAIN_CLICK(event)) return;
                  event.preventDefault();
                  onOpen(c);
                }}
              >
                {t.moreMirrors(more)}
              </Link>
            ) : null}
          </span>
        );
      },
    },
    {
      id: "created",
      header: t.colCreated,
      priority: 3,
      sortable: true,
      width: 130,
      cell: (c) => (
        <Timestamp iso={c.created_at} timeZone={zone} format="date-long" />
      ),
    },
    {
      id: "updated",
      header: t.colUpdated,
      priority: 3,
      sortable: true,
      width: 130,
      cell: (c) => (
        <Timestamp iso={c.updated_at} timeZone={zone} format="date-long" />
      ),
    },
    ...(showRotation
      ? ([
          {
            id: "rotated",
            header: t.colRotated,
            priority: 3,
            hiddenByDefault: true,
            width: 150,
            cell: (c) => (
              <Timestamp
                iso={c.secret_rotated_at}
                timeZone={zone}
                format="date-long"
              />
            ),
          },
          {
            id: "lastused",
            header: t.colLastUsed,
            priority: 3,
            hiddenByDefault: true,
            width: 150,
            cell: (c) =>
              c.last_used_at ? (
                <Timestamp
                  iso={c.last_used_at}
                  timeZone={zone}
                  format="date-long"
                />
              ) : (
                <span className="text-fg-muted">{t.neverUsed}</span>
              ),
          },
        ] satisfies TableColumn<UpstreamCredential>[])
      : []),
    {
      id: "actions",
      header: t.colActions,
      kind: "actions",
      priority: 1,
      width: 56,
      cell: (c) => (
        <DropdownMenu>
          <DropdownMenuRowActionsTrigger rowName={c.name} />
          <DropdownMenuContent align="end">
            <DropdownMenuItem
              icon={<Icon name="list" size={16} />}
              onSelect={() => onOpen(c)}
            >
              {t.openDetails}
            </DropdownMenuItem>
            <DropdownMenuItem
              icon={<Icon name="copy" size={16} />}
              onSelect={() => onCopyName(c)}
            >
              {t.copyName}
            </DropdownMenuItem>
            <DropdownMenuItem
              icon={<Icon name="edit" size={16} />}
              {...gate}
              onSelect={() => onEdit(c)}
            >
              {t.editAction}
            </DropdownMenuItem>
            <DropdownMenuItem
              icon={<Icon name="retry" size={16} />}
              {...gate}
              onSelect={() => onRotate(c)}
            >
              {t.rotateAction}
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem
              variant="danger"
              icon={<Icon name="delete" size={16} />}
              {...gate}
              onSelect={() => onDelete(c)}
            >
              {t.deleteAction}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      ),
    },
  ];
}
