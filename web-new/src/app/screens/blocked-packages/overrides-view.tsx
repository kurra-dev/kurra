import { useEffect, useMemo, useRef, useState } from "react";

import {
  FilterBulk,
  FilterBulkBar,
  FilterBulkTable,
  FilterBulkToolbar,
} from "@/components/filter-bulk";
import { EmptyState } from "@/components/empty-state";
import { Table, TableSelectToggle } from "@/components/table";
import { ToolbarFilter, ToolbarSearch } from "@/components/toolbar";
import { useToast } from "@/components/toast";
import { useAnnounce, useContainerWidth } from "@/hooks";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { APP_BASE } from "../../lib/paths";
import {
  useGovernanceBatchSupport,
  useGovernanceOverrides,
  useGovernanceWrites,
} from "../../lib/queries/governance";
import type { GovernanceException } from "../../lib/types-shell";
import { FilterMulti } from "../activity/filters";
import { chosenLabel, type FilterOption } from "../activity/filter-options";
import { ecosystemLabel } from "../package-browser/ecosystem-map";
import { useQueryText } from "../registry-common/use-query-text";
import { joinList, splitList, type BlockedSearch } from "./blocked-state";
import { RemoveExceptionDialog } from "./exception-dialogs";
import { CLEAR_ID, bulkActions, makePerform } from "./override-bulk";
import { useOverrideColumns } from "./override-columns";
import { ClearBlockDialog, ReasonField } from "./override-dialogs";
import {
  AUTOMATED,
  applyOverrideFilters,
  appliedOverrideFilterCount,
  setByKey,
  setByLabel,
  type OverrideRow,
} from "./override-state";
import { useBlockedMessages } from "./blocked-packages.messages";
import { useOverrideMessages, type OverrideView } from "./overrides.messages";

export interface OverridesViewProps {
  view: OverrideView;
  search: BlockedSearch;
  onSearchChange: (
    patch: Partial<BlockedSearch>,
    options?: { replace?: boolean },
  ) => void;
  canWrite: boolean;
  tenantID: string;
  tenantName: string;
  /** An IANA zone name. */
  zone: string;
  onOpenHref: (href: string) => void;
}

/** The Clear confirmation's reason: its text is handed to `onChange` (a fresh, empty field per confirmation). */
function BulkReason({ onChange }: { onChange: (v: string) => void }) {
  const [value, setValue] = useState("");
  useEffect(() => {
    onChange("");
    // Reset once per confirmation; `onChange` writes a ref.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return (
    <ReasonField
      value={value}
      onValueChange={(v) => {
        setValue(v);
        onChange(v);
      }}
    />
  );
}

/**
 * Exceptions (allow overrides) or Manual blocks (block overrides): the whole list is read, then searched and filtered
 * here. Manual blocks clear one by one or in bulk, with Undo; an exception is removed one at a time.
 */
export function OverridesView({
  view,
  search,
  onSearchChange,
  canWrite,
  tenantID,
  tenantName,
  zone,
  onOpenHref,
}: OverridesViewProps) {
  const t = useOverrideMessages();
  const b = useBlockedMessages();
  const errorCopy = useApiErrorCopy();
  const toast = useToast();
  const announce = useAnnounce();
  const writes = useGovernanceWrites(tenantID);
  const list = useGovernanceOverrides(
    tenantID,
    view === "exceptions" ? "allow" : "block",
    true,
  );
  const [clearing, setClearing] = useState<OverrideRow | null>(null);
  const [removing, setRemoving] = useState<OverrideRow | null>(null);
  const filters = { q: search.q, ecosystem: search.ecosystem, by: search.by };
  const applied = appliedOverrideFilterCount(filters);
  const all = list.data;
  const rows = useMemo(
    () => applyOverrideFilters(all ?? [], filters),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [all, search.q, search.ecosystem, search.by],
  );
  const [text, setText] = useQueryText(search.q, (q) =>
    onSearchChange({ q, after: undefined }, { replace: true }),
  );
  const status = list.isError ? "error" : list.isPending ? "loading" : "ready";

  // Announce the count once per distinct result (never on the first load: the table says it itself).
  const lastCount = useRef<string | null>(null);
  useEffect(() => {
    if (status !== "ready") return;
    const key = `${view}:${rows.length}:${applied}`;
    if (lastCount.current !== null && lastCount.current !== key)
      announce(t.overridesAnnouncement(rows.length, view), {
        politeness: "polite",
        key: "blocked-packages:overrides-count",
      });
    lastCount.current = key;
  }, [status, view, rows.length, applied, announce, t]);

  const ecosystemOptions: FilterOption[] = useMemo(() => {
    const present = new Set((all ?? []).map((o) => o.ecosystem));
    for (const v of splitList(search.ecosystem)) present.add(v);
    return [...present]
      .map((value) => ({ value, label: ecosystemLabel(value) }))
      .sort((a, b) => a.label.localeCompare(b.label));
  }, [all, search.ecosystem]);
  const setByOptions: FilterOption[] = useMemo(() => {
    // Keyed by who set it (the id), labelled with their name where the server sends one.
    const people = new Map<string, string>();
    let automated = false;
    for (const o of all ?? []) {
      const key = setByKey(o);
      if (key) people.set(key, setByLabel(o) ?? key);
      else automated = true;
    }
    for (const v of splitList(search.by)) {
      if (v === AUTOMATED) automated = true;
      else if (!people.has(v)) people.set(v, v);
    }
    return [
      ...[...people]
        .map(([value, label]) => ({ value, label }))
        .sort((a, b) => a.label.localeCompare(b.label)),
      ...(automated ? [{ value: AUTOMATED, label: t.notRecordedOption }] : []),
    ];
  }, [all, search.by, t]);

  const change = (patch: Partial<BlockedSearch>) => onSearchChange(patch);
  const eco = splitList(search.ecosystem);
  const by = splitList(search.by);
  const chips = [
    ...eco.map((v) => ({
      id: `eco:${v}`,
      label: b.chip(b.filterEcosystem, chosenLabel(ecosystemOptions, v, "")),
      onRemove: () =>
        change({ ecosystem: joinList(eco.filter((x) => x !== v)) }),
    })),
    ...by.map((v) => ({
      id: `by:${v}`,
      label: b.chip(t.filterSetBy, chosenLabel(setByOptions, v, "")),
      onRemove: () => change({ by: joinList(by.filter((x) => x !== v)) }),
    })),
    ...(search.q?.trim()
      ? [
          {
            id: "q",
            label: b.searchChip(search.q.trim()),
            onRemove: () => {
              setText("");
              change({ q: undefined });
            },
          },
        ]
      : []),
  ];
  const clearAll = () => {
    setText("");
    change({ q: undefined, ecosystem: undefined, by: undefined });
  };

  const columns = useOverrideColumns({
    view,
    zone,
    onOpenHref,
    canWrite,
    onRemoveException: setRemoving,
    onClear: setClearing,
  });

  // The server advertises the batch route (and the Clear reason that came with it) in the list's meta.
  const batch = useGovernanceBatchSupport(tenantID, view === "manual");
  const bulkReason = useRef("");
  const perform = useMemo(
    () =>
      makePerform(rows, writes, {
        batch,
        reason: () => bulkReason.current,
        messages: t,
        describeError: (e) => errorCopy(e).reason,
      }),
    [rows, writes, batch, t, errorCopy],
  );
  const selectable = canWrite && view === "manual";

  const { ref: widthRef, width } = useContainerWidth("x-table");
  const narrow = width !== null && width < 720;
  const resetKey = JSON.stringify([
    view,
    search.q,
    search.ecosystem,
    search.by,
  ]);
  const isExceptions = view === "exceptions";

  // The routes exist only on a licensed enterprise build: a 404 reads the same as an unlicensed organization.
  const listStatus = list.error instanceof APIError ? list.error.status : 0;
  if (listStatus === 403)
    return (
      <EmptyState
        variant="no-permission"
        level={2}
        title={b.noPermissionTitle}
        description={b.noPermissionDescription}
      />
    );
  if (listStatus === 404)
    return (
      <EmptyState
        variant="locked"
        level={2}
        feature={t.lockedFeature}
        licenseNeed={t.lockedLicense}
        title={t.lockedTitle}
        description={t.lockedDescription}
        action={{ label: t.lockedAction, href: t.lockedHref }}
      />
    );

  return (
    <div data-slot="overrides-view" className="flex min-w-0 flex-col gap-4">
      <FilterBulk
        pageIds={rows.map((r) => r.id)}
        total={rows.length}
        resetKey={resetKey}
        actions={selectable ? bulkActions(t, batch) : []}
        perform={perform}
        status={status}
        itemNoun={t.bulkNoun}
        filtersSummary={t.filtersSummary(applied)}
        confirmFields={(action) =>
          action.id === CLEAR_ID && batch ? (
            <BulkReason onChange={(v) => (bulkReason.current = v)} />
          ) : null
        }
        messages={{ skippedToast: t.bulkSkipped }}
        onUndone={() => undefined}
        onError={(e) => toast.error(t.undoFailed(errorCopy(e).reason))}
      >
        <FilterBulkToolbar
          showResultCount={false}
          aria-label={t.tableLabel(view)}
          search={
            <ToolbarSearch
              aria-label={t.searchLabel}
              placeholder={t.searchPlaceholder}
              query={text}
              onQueryChange={setText}
            />
          }
          filters={[
            <ToolbarFilter
              key="eco"
              id="ecosystem"
              priority={1}
              label={b.filterEcosystem}
              value={eco}
              onValueChange={(v) =>
                change({ ecosystem: joinList(Array.isArray(v) ? v : []) })
              }
            >
              {({ value, onValueChange }) => (
                <FilterMulti
                  badge={false}
                  label={b.filterEcosystem}
                  options={ecosystemOptions}
                  value={Array.isArray(value) ? value : []}
                  onValueChange={onValueChange}
                />
              )}
            </ToolbarFilter>,
            <ToolbarFilter
              key="by"
              id="set-by"
              priority={2}
              label={t.filterSetBy}
              value={by}
              onValueChange={(v) =>
                change({ by: joinList(Array.isArray(v) ? v : []) })
              }
            >
              {({ value, onValueChange }) => (
                <FilterMulti
                  badge={false}
                  label={t.filterSetBy}
                  options={setByOptions}
                  value={Array.isArray(value) ? value : []}
                  onValueChange={onValueChange}
                />
              )}
            </ToolbarFilter>,
          ]}
          activeFilters={chips}
          onClearFilters={clearAll}
        />
        <FilterBulkBar />
        <h2 className="sr-only">{t.resultsHeadingOverrides}</h2>
        <FilterBulkTable>
          {(tp) => (
            <div ref={widthRef} className="min-w-0">
              <Table
                {...(selectable
                  ? tp
                  : { status: tp.status, "data-loading": tp["data-loading"] })}
                {...(status === "error"
                  ? {
                      status: "error" as const,
                      error: {
                        message: t.loadError(errorCopy(list.error).reason),
                        onRetry: () => void list.refetch(),
                      },
                    }
                  : { status })}
                variant="ledger"
                aria-label={t.tableLabel(view)}
                columns={columns}
                rows={rows}
                getRowLabel={(r) => t.overrideRowLabel(r.name, r.version)}
                refreshing={list.isFetching && !list.isPending}
                scroll="self"
                className="max-h-[36rem] isolate"
                toolbar={
                  narrow && selectable ? (
                    <>
                      <span className="flex-1" />
                      <TableSelectToggle />
                    </>
                  ) : undefined
                }
                empty={
                  applied > 0
                    ? {
                        variant: "no-match",
                        title: t.noMatchTitle,
                        activeFilterCount: applied,
                        onClearFilters: clearAll,
                      }
                    : {
                        variant: "no-data",
                        title: isExceptions
                          ? t.emptyExceptionsTitle
                          : t.emptyManualTitle,
                        description: isExceptions
                          ? t.emptyExceptionsDescription
                          : t.emptyManualDescription,
                        action: {
                          label: t.emptyAction,
                          href: `${APP_BASE}/packages`,
                        },
                      }
                }
              />
            </div>
          )}
        </FilterBulkTable>
      </FilterBulk>
      <ClearBlockDialog
        row={clearing}
        onClose={() => setClearing(null)}
        writes={writes}
        tenantName={tenantName}
        reasonSupported={batch}
      />
      {removing ? (
        <RemoveExceptionDialog
          tenantID={tenantID}
          tenantName={tenantName}
          exception={removing as GovernanceException}
          onClose={() => setRemoving(null)}
        />
      ) : null}
    </div>
  );
}
