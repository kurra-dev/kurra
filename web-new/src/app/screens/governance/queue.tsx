import { useEffect, useMemo, useRef, useState } from "react";

import {
  FilterBulk,
  FilterBulkBar,
  FilterBulkTable,
  FilterBulkToolbar,
} from "@/components/filter-bulk";
import { SegmentedControl } from "@/components/segmented-control";
import {
  Table,
  TableSelectToggle,
  TableSortMenu,
  type TableSort,
} from "@/components/table";
import { ToolbarFilter, ToolbarSearch } from "@/components/toolbar";
import { useToast } from "@/components/toast";
import { useAnnounce, useContainerWidth } from "@/hooks";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import { APP_BASE } from "../../lib/paths";
import {
  useGovernanceBatchSupport,
  useGovernanceWrites,
} from "../../lib/queries/governance";
import type { GovernanceOverride } from "../../lib/types-shell";
import { FilterMulti } from "../activity/filters";
import { chosenLabel, type FilterOption } from "../activity/filter-options";
import { ecosystemName } from "../package-detail/ecosystem";
import { RELEASE_ID, bulkActions, makePerform } from "./bulk";
import { governanceColumns } from "./columns";
import { useGovernanceMessages } from "./governance.messages";
import {
  AUTOMATED,
  appliedFilterCount,
  applyFilters,
  effectiveSort,
  isAutomated,
  joinList,
  lensOf,
  setByKey,
  setByLabel,
  splitList,
  type GovernanceSearch,
  type SortKey,
} from "./governance-state";
import { RowDetail } from "./row-detail";
import { ReasonField, RowDialogs, type RowAction } from "./row-dialogs";
export interface QueueProps {
  search: GovernanceSearch;
  onSearchChange: (
    patch: Partial<GovernanceSearch>,
    options?: { replace?: boolean },
  ) => void;
  /** Every override of the tenant; undefined until it loads. */
  all: readonly GovernanceOverride[] | undefined;
  status: "ready" | "loading" | "error";
  /** Why the list failed to load; read only when `status` is "error". */
  error?: unknown;
  onRetry: () => void;
  refreshing: boolean;
  canWrite: boolean;
  tenantID: string;
  tenantName: string;
  /** An IANA zone name. */
  zone: string;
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

/** The search box commits to the URL after a pause (replacing the entry), so typing is not a step Back undoes. */
function useQueryText(
  value: string | undefined,
  commit: (q: string | undefined) => void,
) {
  const [text, setText] = useState(value ?? "");
  const last = useRef(value);
  if (last.current !== value) {
    // The URL changed from outside (Clear all, Back): follow it.
    last.current = value;
    if ((value ?? "") !== text.trim()) setText(value ?? "");
  }
  useEffect(() => {
    const next = text.trim() || undefined;
    if (next === last.current) return;
    const timer = setTimeout(() => {
      last.current = next;
      commit(next);
    }, 250);
    return () => clearTimeout(timer);
    // `commit` is a fresh closure each render; the text is the trigger.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text]);
  return [text, setText] as const;
}

/** Lens, filters, the table with row detail, and the Clear/Block actions (single and bulk). */
export function Queue({
  search,
  onSearchChange,
  all,
  status,
  error,
  onRetry,
  refreshing,
  canWrite,
  tenantID,
  tenantName,
  zone,
}: QueueProps) {
  const t = useGovernanceMessages();
  const errorCopy = useApiErrorCopy();
  const toast = useToast();
  const announce = useAnnounce();
  const writes = useGovernanceWrites(tenantID);
  const [acting, setActing] = useState<RowAction | null>(null);
  const lens = lensOf(search);
  const applied = appliedFilterCount(search);
  const rows = useMemo(() => applyFilters(all ?? [], search), [all, search]);
  const [text, setText] = useQueryText(search.q, (q) =>
    onSearchChange({ q }, { replace: true }),
  );

  const isolated = (all ?? []).filter(
    (o) => o.decision === "quarantine",
  ).length;
  const denylisted = (all ?? []).filter((o) => o.decision === "block").length;

  // Announce the count once per distinct result (never on the first load: the table says it itself).
  const lastCount = useRef<string | null>(null);
  useEffect(() => {
    if (status !== "ready") return;
    const key = `${lens}:${rows.length}:${applied}`;
    if (lastCount.current !== null && lastCount.current !== key)
      announce(t.resultAnnouncement(rows.length, lens), {
        politeness: "polite",
        key: "governance:count",
      });
    lastCount.current = key;
  }, [status, lens, rows.length, applied, announce, t]);

  const ecosystemOptions: FilterOption[] = useMemo(() => {
    const present = new Set((all ?? []).map((o) => o.ecosystem));
    for (const v of splitList(search.eco)) present.add(v);
    return [...present]
      .map((value) => ({ value, label: ecosystemName(value) }))
      .sort((a, b) => a.label.localeCompare(b.label));
  }, [all, search.eco]);
  const setByOptions: FilterOption[] = useMemo(() => {
    // Keyed by who set it (the id), labelled with their name where the server sends one.
    const people = new Map<string, string>();
    let automated = false;
    for (const o of all ?? []) {
      const key = setByKey(o);
      if (key) people.set(key, setByLabel(o) ?? key);
      else if (isAutomated(o)) automated = true;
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

  const change = (patch: Partial<GovernanceSearch>) => onSearchChange(patch);
  const eco = splitList(search.eco);
  const by = splitList(search.by);
  const chips = [
    ...eco.map((v) => ({
      id: `eco:${v}`,
      label: t.chip(t.filterEcosystem, chosenLabel(ecosystemOptions, v, "")),
      onRemove: () => change({ eco: joinList(eco.filter((x) => x !== v)) }),
    })),
    ...by.map((v) => ({
      id: `by:${v}`,
      label: t.chip(t.filterSetBy, chosenLabel(setByOptions, v, "")),
      onRemove: () => change({ by: joinList(by.filter((x) => x !== v)) }),
    })),
    ...(search.q?.trim()
      ? [
          {
            id: "q",
            label: t.searchChip(search.q.trim()),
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
    change({ q: undefined, eco: undefined, by: undefined });
  };

  const sort = effectiveSort(search);
  const columns = useMemo(
    () =>
      governanceColumns({
        t,
        zone,
        canWrite,
        onRelease: (row) => setActing({ kind: "release", row }),
        onEscalate: (row) => setActing({ kind: "escalate", row }),
      }),
    [t, zone, canWrite],
  );

  // The server advertises the batch route (and the Clear reason that came with it) in the list's meta.
  const batch = useGovernanceBatchSupport(tenantID, status === "ready");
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

  const { ref: widthRef, width } = useContainerWidth("x-table");
  const narrow = width !== null && width < 720;
  const resetKey = JSON.stringify([
    lens,
    search.q,
    search.eco,
    search.by,
    search.sort,
    search.dir,
  ]);
  const noun = t.bulkNoun;

  return (
    <div data-slot="governance-queue" className="flex min-w-0 flex-col gap-4">
      <SegmentedControl
        aria-label={t.lensLabel}
        value={lens}
        onValueChange={(v) =>
          // The two lenses sort differently by default, so a chosen sort does not carry over.
          change({
            decision: v === "block" ? "block" : undefined,
            sort: undefined,
            dir: undefined,
          })
        }
        options={[
          {
            value: "quarantine",
            label: t.lensQuarantine,
            ...(all ? { count: isolated } : {}),
          },
          {
            value: "block",
            label: t.lensBlock,
            ...(all ? { count: denylisted } : {}),
          },
        ]}
      />
      <FilterBulk
        pageIds={rows.map((r) => r.id)}
        total={rows.length}
        resetKey={resetKey}
        actions={bulkActions(t, lens, batch)}
        perform={perform}
        status={status}
        itemNoun={noun}
        filtersSummary={t.filtersSummary(lens, applied)}
        confirmFields={(action) =>
          action.id === RELEASE_ID && batch ? (
            <BulkReason onChange={(v) => (bulkReason.current = v)} />
          ) : null
        }
        messages={{ skippedToast: t.bulkSkipped }}
        onUndone={() => undefined}
        onError={(e) => toast.error(t.undoFailed(errorCopy(e).reason))}
      >
        <FilterBulkToolbar
          showResultCount={false}
          aria-label={t.filtersLabel}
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
              label={t.filterEcosystem}
              value={eco}
              onValueChange={(v) =>
                change({ eco: joinList(Array.isArray(v) ? v : []) })
              }
            >
              {({ value, onValueChange }) => (
                <FilterMulti
                  badge={false}
                  label={t.filterEcosystem}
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
        <h2 className="sr-only">{t.resultsHeading}</h2>
        <FilterBulkTable>
          {(tp) => (
            <div ref={widthRef} className="min-w-0">
              <Table
                {...(canWrite
                  ? tp
                  : { status: tp.status, "data-loading": tp["data-loading"] })}
                {...(status === "error"
                  ? {
                      status: "error" as const,
                      error: {
                        message: t.loadError(errorCopy(error).reason),
                        onRetry,
                      },
                    }
                  : { status })}
                variant="ledger"
                aria-label={t.tableLabel(lens)}
                columns={columns}
                rows={rows}
                getRowLabel={(r) => t.rowLabel(r.name, r.version)}
                renderDetail={(r) => <RowDetail row={r} zone={zone} />}
                sort={sort}
                onSortChange={(next: TableSort | null) =>
                  change(
                    next
                      ? { sort: next.key as SortKey, dir: next.direction }
                      : { sort: undefined, dir: undefined },
                  )
                }
                refreshing={refreshing}
                scroll="self"
                className="max-h-[36rem] isolate"
                toolbar={
                  narrow ? (
                    <>
                      <span className="flex-1" />
                      <TableSortMenu />
                      {canWrite ? <TableSelectToggle /> : null}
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
                        title:
                          lens === "quarantine"
                            ? t.emptyQuarantineTitle
                            : t.emptyBlockTitle,
                        description:
                          lens === "quarantine"
                            ? t.emptyQuarantineDescription
                            : t.emptyBlockDescription,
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
      <RowDialogs
        action={acting}
        onClose={() => setActing(null)}
        writes={writes}
        tenantName={tenantName}
        reasonSupported={batch}
      />
    </div>
  );
}
