import { useMemo, useState } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { resolveZone } from "@/components/datetime-picker";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRowActionsTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import { Table, type TableColumn } from "@/components/table";
import { EMPTY_VALUE } from "@/hooks";

import { useApiErrorCopy } from "../../../lib/api-error-copy";
import { useAuth } from "../../../lib/auth";
import { useNetworkAllowlist } from "../../../lib/queries/network-allowlist";
import { Timestamp } from "../../../lib/timestamp";
import type { AllowlistEntry } from "../../../lib/types-network-allowlist";
import { useTimeZonePreference } from "../../../lib/use-time-zone";
import { useOrgSettingsMessages } from "../org-settings.messages";
import type { OrgSettingsSectionProps } from "../section-access";
import { AddAllowlistDialog } from "./add-dialog";
import { DEFAULT_LIMIT, atLimit } from "./network-allowlist-model";
import {
  useAllowlistMessages,
  type AllowlistMessages,
} from "./network-allowlist.messages";
import { RemoveAllowlistDialog } from "./remove-dialog";

export const NETWORK_ALLOWLIST_READ = "network_allowlist:read";
export const NETWORK_ALLOWLIST_WRITE = "network_allowlist:write";

interface ColumnOptions {
  messages: AllowlistMessages;
  zone: string;
  /** Why removing is not possible, or nothing. */
  removeUnavailable: string | undefined;
  onRemove: (entry: AllowlistEntry) => void;
}

function allowlistColumns({
  messages: t,
  zone,
  removeUnavailable,
  onRemove,
}: ColumnOptions): readonly TableColumn<AllowlistEntry>[] {
  return [
    {
      id: "prefix",
      header: t.colPrefix,
      priority: 1,
      identity: true,
      minWidth: 200,
      mono: true,
      truncate: "end",
      sortable: true,
      sortValue: (row) => row.prefix,
      cell: (row) => row.prefix,
    },
    {
      id: "description",
      header: t.colDescription,
      priority: 2,
      minWidth: 200,
      truncate: "end",
      sortable: true,
      sortValue: (row) => row.description,
      cell: (row) =>
        row.description ? (
          row.description
        ) : (
          <span className="text-fg-subtle">
            {EMPTY_VALUE}
            <span className="sr-only">{t.noDescription}</span>
          </span>
        ),
    },
    {
      id: "added-by",
      header: t.colAddedBy,
      priority: 3,
      width: 180,
      truncate: "end",
      sortable: true,
      sortValue: (row) => row.created_by_name,
      cell: (row) =>
        row.created_by_name ? (
          row.created_by_name
        ) : (
          <span className="text-fg-subtle">
            {EMPTY_VALUE}
            <span className="sr-only">{t.notRecorded}</span>
          </span>
        ),
    },
    {
      id: "added",
      header: t.colAdded,
      priority: 3,
      width: 140,
      sortable: true,
      sortValue: (row) => new Date(row.created_at),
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
          <DropdownMenuRowActionsTrigger rowName={row.prefix} />
          <DropdownMenuContent align="end">
            <DropdownMenuItem
              variant="danger"
              icon={<Icon name="delete" size={16} />}
              {...(removeUnavailable
                ? { unavailable: { reason: removeUnavailable } }
                : {})}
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

/**
 * The private-network allowlist: the address ranges and hostnames this organization excepts from kurra's block on private
 * addresses. Listed with network_allowlist:read (the page leaves the section out without it); adding and removing need
 * network_allowlist:write. Dialogs are local state: the settings route has no search params of its own yet.
 */
export function NetworkAllowlist(_props: OrgSettingsSectionProps) {
  void _props;
  const t = useAllowlistMessages();
  const shell = useOrgSettingsMessages();
  const apiCopy = useApiErrorCopy();
  const { me } = useAuth();
  const orgId = me.organization.id;
  const orgName = me.organization.name;
  const canWrite = me.permissions.includes(NETWORK_ALLOWLIST_WRITE);
  const [zone] = useTimeZonePreference();
  const iana = resolveZone(zone);

  const list = useNetworkAllowlist(orgId);
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<AllowlistEntry | null>(null);

  const entries = useMemo(() => list.data?.data ?? [], [list.data]);
  const limit = list.data?.meta.limit ?? DEFAULT_LIMIT;
  const full = atLimit(entries.length, limit);
  const addUnavailable = !canWrite
    ? t.needsWrite
    : full
      ? t.full(limit)
      : undefined;
  const removeUnavailable = canWrite ? undefined : t.needsWrite;

  const columns = useMemo(
    () =>
      allowlistColumns({
        messages: t,
        zone: iana,
        removeUnavailable,
        onRemove: setRemoving,
      }),
    [t, iana, removeUnavailable],
  );

  const status = list.isError ? "error" : list.isPending ? "loading" : "ready";

  return (
    <div className="grid min-w-0 gap-3" data-slot="org-settings-allowlist">
      {list.isError ? (
        <InlineAlert tone="error" insertion="dynamic">
          <strong>{t.loadFailed}</strong>{" "}
          <span>{apiCopy(list.error).reason}</span>{" "}
          <Button onClick={() => void list.refetch()}>{shell.retry}</Button>
        </InlineAlert>
      ) : (
        <>
          {entries.length > 0 ? (
            <InlineAlert tone="warning">{t.listNote}</InlineAlert>
          ) : null}
          <div className="flex flex-wrap items-center justify-between gap-2">
            {/* The same chip as the registry pages' "N of M mirrors", so every limit reads alike. */}
            <span data-slot="org-settings-allowlist-count">
              {list.isSuccess ? (
                <Chip title={t.countNote}>
                  {t.count(entries.length, limit)}
                </Chip>
              ) : null}
            </span>
            <Button
              variant="secondary"
              leading={<Icon name="plus" size={16} />}
              onClick={() => setAdding(true)}
              {...(addUnavailable
                ? { unavailable: { reason: addUnavailable } }
                : {})}
            >
              {t.addAction}
            </Button>
          </div>
          <Table
            variant="ledger"
            aria-label={t.tableLabel}
            columns={columns}
            rows={entries}
            clientSort
            getRowLabel={(row) => t.rowLabel(row.prefix)}
            status={status === "error" ? "ready" : status}
            refreshing={list.isFetching && !list.isPending}
            scroll="self"
            className="isolate max-h-[28rem]"
            empty={{
              variant: "no-data",
              title: t.emptyTitle,
              description: canWrite ? t.emptyDescription : t.emptyReadOnly,
              // The empty list carries the primary Add, like the other sections; the one above stays secondary.
              ...(canWrite
                ? {
                    action: {
                      label: t.addAction,
                      onSelect: () => setAdding(true),
                    },
                  }
                : {}),
            }}
          />
        </>
      )}

      {canWrite ? (
        <AddAllowlistDialog
          open={adding}
          onOpenChange={setAdding}
          orgId={orgId}
          orgName={orgName}
          entries={entries}
          messages={t}
        />
      ) : null}
      {canWrite && removing ? (
        <RemoveAllowlistDialog
          key={removing.id}
          entry={removing}
          orgId={orgId}
          orgName={orgName}
          messages={t}
          onClose={() => setRemoving(null)}
        />
      ) : null}
    </div>
  );
}
