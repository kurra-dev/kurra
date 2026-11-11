import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";

import { EmptyState } from "@/components/empty-state";
import { Icon } from "@/components/icon";
import { Pagination, usePageSize } from "@/components/pagination";
import { Table } from "@/components/table";
import {
  Toolbar,
  ToolbarAction,
  ToolbarFilter,
  ToolbarSearch,
  type AppliedFilter,
} from "@/components/toolbar";
import { useAnnounce } from "@/hooks";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useTenantMe } from "../../lib/auth";
import {
  blockedKeys,
  useBlockedArtifacts,
} from "../../lib/queries/blocked-artifacts";
import type { BlockedEntry } from "../../lib/types-blocked";
import { BLOCK_GATES } from "../../lib/types-blocked";
import { PACKAGE_SEARCH_ECOSYSTEMS } from "../../lib/types-packages";
import { usePageTrail } from "../activity/activity-state";
import { FilterMulti } from "../activity/filters";
import { ecosystemLabel } from "../package-browser/ecosystem-map";
import { asList, useQueryText } from "../registry-common/use-query-text";
import {
  LEDGER_TABLE_ID,
  appliedFilterCount,
  joinList,
  resolveBlockedFilters,
  setSignature,
  type BlockedSearch,
} from "./blocked-state";
import { gateLabel, useBlockedMessages } from "./blocked-packages.messages";
import { packageIdentity } from "./blocked-logic";
import { useBlockedColumns } from "./columns";
import { EntryDrawer } from "./entry-drawer";
import { AddExceptionDialog } from "./exception-dialogs";
import { useOverrideMessages } from "./overrides.messages";
import { useRecheckAction } from "./use-recheck";

export interface LedgerViewProps {
  /** Blocked: what is refused now. History: blocks that were resolved or are let through by an exception. */
  view: "blocked" | "history";
  search: BlockedSearch;
  onSearchChange: (
    patch: Partial<BlockedSearch>,
    options?: { replace?: boolean },
  ) => void;
  canRead: boolean;
  canWrite: boolean;
  /** An IANA zone name. */
  zone: string;
  onOpenHref: (href: string) => void;
}

const labelled = (values: readonly string[], label: (v: string) => string) =>
  values.map((value) => ({ value, label: label(value) }));

/** The blocked-artifacts ledger for one view: filters, the table with cursor paging, and the entry drawer. */
export function LedgerView({
  view,
  search,
  onSearchChange,
  canRead,
  canWrite,
  zone,
  onOpenHref,
}: LedgerViewProps) {
  const t = useBlockedMessages();
  const o = useOverrideMessages();
  const apiError = useApiErrorCopy();
  const me = useTenantMe();
  const tenantID = me.tenant.id;
  const announce = useAnnounce();
  const queryClient = useQueryClient();
  const recheck = useRecheckAction(tenantID);
  const [addFor, setAddFor] = useState<BlockedEntry | null>(null);
  const { run: runRecheck } = recheck;
  const columns = useBlockedColumns(zone, {
    onOpenEntry: (e) => onSearchChange({ entry: e.id }),
    onOpenHref,
    canWrite,
    onRecheck: (e) => runRecheck(e.id),
    onAddException: (e) => setAddFor(e),
  });

  const filters = resolveBlockedFilters(search);
  const applied = appliedFilterCount(search);
  const { pageSize, onPageSizeChange } = usePageSize({
    tableId: LEDGER_TABLE_ID,
    personId: me.user_id,
    urlValue: search.limit === undefined ? undefined : String(search.limit),
  });
  const trail = usePageTrail(
    search.after,
    setSignature(search, pageSize),
    pageSize,
  );

  const list = useBlockedArtifacts(
    tenantID,
    filters,
    search.after,
    pageSize,
    canRead,
  );
  const forbidden =
    !canRead || (list.error instanceof APIError && list.error.status === 403);

  const status = list.isError ? "error" : list.isPending ? "loading" : "ready";
  const refreshing = list.isPlaceholderData;
  const rows = list.data?.data ?? [];
  const meta = list.data?.meta;
  const next =
    meta?.has_more && meta.next_cursor ? { cursor: meta.next_cursor } : null;
  const showPagination =
    rows.length > 0 && (trail.previous !== null || next !== null);

  // Announce the count once per distinct page; zero is announced by the empty state itself.
  const lastAnnounced = useRef<unknown>(null);
  useEffect(() => {
    if (!list.data || list.isPlaceholderData) return;
    if (lastAnnounced.current === list.data) return;
    lastAnnounced.current = list.data;
    if (list.data.data.length === 0) return;
    announce(
      t.resultAnnouncement(list.data.data.length, list.data.meta.has_more),
      { politeness: "polite", key: "blocked-packages:count" },
    );
  });

  // Every change of a filter or the page size starts again from the first page.
  const change = (patch: Partial<BlockedSearch>) =>
    onSearchChange({ ...patch, after: undefined });
  const [text, setText] = useQueryText(search.q, (q) =>
    onSearchChange({ q, after: undefined }, { replace: true }),
  );
  const clearAll = () => {
    setText("");
    change({ gate: undefined, ecosystem: undefined, q: undefined });
  };
  const refresh = () => {
    void queryClient.invalidateQueries({
      queryKey: blockedKeys.prefix(tenantID),
    });
    if (search.after) onSearchChange({ after: undefined });
  };
  const setList = (key: "gate" | "ecosystem") => (v: readonly string[]) =>
    change({ [key]: joinList(v) });

  const ecosystemOptions = labelled(
    [...new Set([...PACKAGE_SEARCH_ECOSYSTEMS, ...filters.ecosystem])],
    ecosystemLabel,
  );

  const chips: AppliedFilter[] = [];
  for (const v of filters.gate)
    chips.push({
      id: `gate:${v}`,
      label: t.chip(t.filterGate, gateLabel(v)),
      onRemove: () => setList("gate")(filters.gate.filter((x) => x !== v)),
    });
  for (const v of filters.ecosystem)
    chips.push({
      id: `ecosystem:${v}`,
      label: t.chip(t.filterEcosystem, ecosystemLabel(v)),
      onRemove: () =>
        setList("ecosystem")(filters.ecosystem.filter((x) => x !== v)),
    });
  if (search.q)
    chips.push({
      id: "q",
      label: t.searchChip(search.q),
      onRemove: () => {
        setText("");
        change({ q: undefined });
      },
    });

  const resultsRef = useRef<HTMLDivElement>(null);

  if (forbidden)
    return (
      <EmptyState
        variant="no-permission"
        level={2}
        title={t.noPermissionTitle}
        description={t.noPermissionDescription}
      />
    );

  return (
    <>
      <Toolbar
        aria-label={t.filtersLabel}
        density="compact"
        sticky
        status={status === "loading" ? "loading" : "ready"}
        applied={chips}
        onClearAll={clearAll}
      >
        <ToolbarSearch
          aria-label={t.searchLabel}
          placeholder={t.searchPlaceholder}
          query={text}
          onQueryChange={setText}
        />
        <ToolbarFilter
          id="gate"
          priority={1}
          label={t.filterGate}
          value={filters.gate}
          onValueChange={(v) => setList("gate")(asList(v))}
        >
          {({ value, onValueChange }) => (
            <FilterMulti
              label={t.filterGate}
              badge={false}
              options={labelled(BLOCK_GATES, gateLabel)}
              value={asList(value)}
              onValueChange={onValueChange}
            />
          )}
        </ToolbarFilter>
        <ToolbarFilter
          id="ecosystem"
          priority={2}
          label={t.filterEcosystem}
          value={filters.ecosystem}
          onValueChange={(v) => setList("ecosystem")(asList(v))}
        >
          {({ value, onValueChange }) => (
            <FilterMulti
              label={t.filterEcosystem}
              badge={false}
              options={ecosystemOptions}
              value={asList(value)}
              onValueChange={onValueChange}
            />
          )}
        </ToolbarFilter>
        <ToolbarAction
          priority={1}
          action={{
            id: "refresh",
            label: t.refreshAction,
            variant: "ghost",
            leading: <Icon name="retry" size={16} />,
            onSelect: refresh,
          }}
        />
      </Toolbar>

      <h2 className="sr-only">{t.resultsHeading}</h2>
      <div ref={resultsRef} tabIndex={-1} className="min-w-0 outline-none">
        <Table
          variant="ledger"
          aria-label={t.tableLabel}
          columns={columns}
          rows={rows}
          clientSort
          getRowLabel={(e) => t.rowLabel(packageIdentity(e), gateLabel(e.gate))}
          onRowActivate={(e) => onSearchChange({ entry: e.id })}
          {...(status === "error"
            ? {
                status,
                error: {
                  message: (
                    <>
                      <span className="block text-body-strong">
                        {t.errorTitle}
                      </span>
                      <span className="block">
                        {apiError(list.error).reason}
                      </span>
                    </>
                  ),
                  onRetry: () => void list.refetch(),
                },
              }
            : { status })}
          refreshing={refreshing}
          pageSize={pageSize}
          virtualize={false}
          empty={
            applied > 0
              ? {
                  variant: "no-match",
                  title: t.noMatchTitle,
                  activeFilterCount: applied,
                  onClearFilters: clearAll,
                }
              : view === "history"
                ? {
                    variant: "no-data",
                    title: o.emptyHistoryTitle,
                    description: o.emptyHistoryDescription,
                  }
                : {
                    variant: "no-data",
                    title: t.emptyTitle,
                    description: t.emptyDescription,
                  }
          }
          footer={
            showPagination ? (
              <Pagination
                aria-label={t.rangeLabel}
                cursor={search.after ?? null}
                onCursorChange={(cursor) => {
                  if (cursor !== null && cursor === next?.cursor)
                    trail.advance(cursor);
                  onSearchChange({ after: cursor ?? undefined });
                }}
                previous={trail.previous}
                next={next}
                pageSize={pageSize}
                onPageSizeChange={(size) => {
                  onPageSizeChange(size);
                  change({ limit: size });
                }}
                range={
                  trail.firstRow === undefined
                    ? undefined
                    : {
                        from: trail.firstRow,
                        to: trail.firstRow + rows.length - 1,
                      }
                }
                status={refreshing ? "loading" : "ready"}
                resultsTarget={resultsRef}
              />
            ) : undefined
          }
        />
      </div>

      {search.entry ? (
        <EntryDrawer
          tenantID={tenantID}
          tenantName={me.tenant.name}
          entryID={search.entry}
          zone={zone}
          canWrite={canWrite}
          onClose={() => onSearchChange({ entry: undefined })}
        />
      ) : null}
      {addFor ? (
        <AddExceptionDialog
          tenantID={tenantID}
          tenantName={me.tenant.name}
          entry={addFor}
          onClose={() => setAddFor(null)}
        />
      ) : null}
    </>
  );
}
