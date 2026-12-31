import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useState } from "react";

import { EmptyState } from "@/components/empty-state";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import {
  PageHeader,
  PageHeaderDescription,
  PageHeaderTitle,
} from "@/components/page-header";
import { Pagination, usePageSize } from "@/components/pagination";
import { Table } from "@/components/table";
import {
  Toolbar,
  ToolbarAction,
  ToolbarFilter,
  type AppliedFilter,
} from "@/components/toolbar";
import { useAnnounce } from "@/hooks";

import { APIError } from "../../lib/api";
import { useTenantMe } from "../../lib/auth";
import { useAdvisories } from "../../lib/queries/advisories";
import { useAdvisoryVerdicts } from "../../lib/queries/package-detail";
import { useEntitlements } from "../../lib/queries/shell";
import { useDocumentTitle } from "../../lib/use-document-title";
import { joinList, splitList, usePageTrail } from "../activity/activity-state";
import { FilterMulti } from "../activity/filters";
import { ecosystemLabel } from "../package-browser/ecosystem-map";
import { BlockVersionDialog } from "../package-detail/governance-actions";
import type { SecurityAdvisoryRow } from "../../lib/types-advisories";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useAdvisoriesMessages } from "./advisories.messages";
import {
  ADVISORIES_TABLE_ID,
  DECISION_FILTERS,
  SEVERITIES,
  advisoryFilters,
  appliedFilterCount,
  setSignature,
  type AdvisoriesSearch,
} from "./advisories-state";
import { EpssFooter } from "../../lib/epss-footer";
import { AdvisoriesDrawer } from "./advisories-drawer";
import { advisoryColumns } from "./columns";
import { FilterSelect, type FilterOption } from "./filters";
import { RowDetail } from "./row-detail";
import { rowId, rowLabel, toRows } from "./rows";

export interface SecurityAdvisoriesProps {
  /** The URL's params: filters, `after`, `limit` and the row whose advisories drawer is open. */
  search: AdvisoriesSearch;
  /** Merge these into the URL (a key set to undefined is removed). The route pushes, so Back undoes a change. */
  onSearchChange: (patch: Partial<AdvisoriesSearch>) => void;
  /** Go to a page of this app (a package's detail). The route supplies the router; tests pass a spy. */
  onOpenHref: (href: string) => void;
}

/**
 * Ecosystems offered by the filter: the ones kurra indexes advisories for, and docker for container images (whose
 * packages' advisories are counted per image digest); any other value in the URL or the rows stays choosable.
 */
const KNOWN_ECOSYSTEMS = [
  "docker",
  "npm",
  "cargo",
  "go",
  "maven",
  "nuget",
  "pypi",
  "rubygems",
];

const asList = (v: unknown): string[] =>
  Array.isArray(v) ? [...v] : typeof v === "string" && v ? [v] : [];

/**
 * Compliance > Security advisories: every cached package version with a known advisory, as one ledger. Filter bar
 * (ecosystem, minimum severity, Refresh) above a table with a row detail and cursor pagination. Plain props, not the
 * router, so it tests without one; routes/_authenticated.compliance.security.tsx supplies them. See ./README.md.
 */
export function SecurityAdvisories({
  search,
  onSearchChange,
  onOpenHref,
}: SecurityAdvisoriesProps) {
  const me = useTenantMe();
  const tenantID = me.tenant.id;
  const announce = useAnnounce();
  const queryClient = useQueryClient();
  const t = useAdvisoriesMessages();
  const apiErrorCopy = useApiErrorCopy();

  // Before the header's own effect checks the title (PGH-05).
  useDocumentTitle(t.documentTitle);

  const canRead = me.permissions.includes("governance:read");
  const applied = appliedFilterCount(search);
  const { pageSize, onPageSizeChange } = usePageSize({
    tableId: ADVISORIES_TABLE_ID,
    personId: me.user_id,
    urlValue: search.limit === undefined ? undefined : String(search.limit),
  });
  const sig = setSignature(search, pageSize);
  const trail = usePageTrail(search.after, sig, pageSize);

  const ecosystems = splitList(search.ecosystem);
  const decisions = splitList(search.decision);
  const filters = advisoryFilters(search);
  const advisories = useAdvisories(
    tenantID,
    filters,
    search.after,
    pageSize,
    canRead,
  );
  const entitlements = useEntitlements(me.organization.id);
  const entitled = entitlements.data?.advisory_block === true;
  const verdicts = useAdvisoryVerdicts(tenantID, canRead && entitled);

  const forbidden =
    !canRead ||
    (advisories.error instanceof APIError && advisories.error.status === 403);

  const rows = useMemo(
    () => toRows(advisories.data?.data ?? []),
    [advisories.data],
  );
  const byCoordinate = useMemo(
    () => new Map((verdicts.data ?? []).map((v) => [rowId(v), v])),
    [verdicts.data],
  );
  const [blockTarget, setBlockTarget] = useState<SecurityAdvisoryRow | null>(
    null,
  );
  const blockUnavailable = !me.permissions.includes("governance:write")
    ? t.blockNeedsWrite
    : entitlements.data?.artifact_governance !== true
      ? t.blockNeedsPlan
      : undefined;
  const columns = useMemo(
    () => advisoryColumns(t, onOpenHref, setBlockTarget, blockUnavailable),
    [t, onOpenHref, blockUnavailable],
  );
  const getRowLabel = useMemo(() => rowLabel(t), [t]);
  const meta = advisories.data?.meta;

  const ecosystemOptions: FilterOption[] = [
    ...new Set([
      ...KNOWN_ECOSYSTEMS,
      ...ecosystems,
      ...rows.map((r) => r.row.ecosystem),
    ]),
  ].map((value) => ({ value, label: ecosystemLabel(value) }));
  const severityOptions: FilterOption[] = SEVERITIES.map((value) => ({
    value,
    label: t.severityLabel(value),
  }));

  const decisionOptions: FilterOption[] = DECISION_FILTERS.map((value) => ({
    value,
    label: t.decisionOptions[value] ?? value,
  }));
  // Without advisory blocking no row has a decision, so the filter only appears once entitled (or already in the URL).
  const showDecisionFilter = entitled || decisions.length > 0;

  const status = advisories.isError
    ? "error"
    : advisories.isPending
      ? "loading"
      : "ready";
  const refreshing = advisories.isPlaceholderData;

  // Announce the count once per distinct page; zero is announced by the empty state itself.
  const lastAnnounced = useRef<unknown>(null);
  useEffect(() => {
    if (!advisories.data || advisories.isPlaceholderData) return;
    if (lastAnnounced.current === advisories.data) return;
    lastAnnounced.current = advisories.data;
    if (advisories.data.data.length === 0) return;
    announce(
      t.resultAnnouncement(
        advisories.data.data.length,
        advisories.data.meta.has_more,
      ),
      { politeness: "polite", key: "advisories:count" },
    );
  });

  // Every change of a filter or the page size starts again from the first page, without the drawer's row.
  const change = (patch: Partial<AdvisoriesSearch>) =>
    onSearchChange({ ...patch, after: undefined, advisories: undefined });
  const clearAll = () =>
    change({
      ecosystem: undefined,
      min_severity: undefined,
      decision: undefined,
    });
  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: ["security-advisories"] });
    void queryClient.invalidateQueries({
      queryKey: ["advisory-verdicts"],
    });
    if (search.after) onSearchChange({ after: undefined });
  };

  // One chip per selected value: each removes just that value.
  const chips: AppliedFilter[] = [];
  for (const v of ecosystems)
    chips.push({
      id: `ecosystem:${v}`,
      label: t.chip(t.filterEcosystem, ecosystemLabel(v)),
      onRemove: () =>
        change({ ecosystem: joinList(ecosystems.filter((x) => x !== v)) }),
    });
  if (search.min_severity)
    chips.push({
      id: "min_severity",
      label: t.chip(t.filterSeverity, t.severityLabel(search.min_severity)),
      onRemove: () => change({ min_severity: undefined }),
    });
  for (const v of decisions)
    chips.push({
      id: `decision:${v}`,
      label: t.chip(t.filterDecision, t.decisionOptions[v] ?? v),
      onRemove: () =>
        change({ decision: joinList(decisions.filter((x) => x !== v)) }),
    });

  const resultsRef = useRef<HTMLDivElement>(null);
  const next =
    meta?.has_more && meta.next_cursor ? { cursor: meta.next_cursor } : null;
  const showPagination =
    rows.length > 0 && (trail.previous !== null || next !== null);

  return (
    <div
      data-slot="security-advisories"
      className="flex min-w-0 flex-col gap-4"
    >
      <PageHeader variant="list" routeKey={t.routeKey}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        <PageHeaderDescription>{t.description}</PageHeaderDescription>
      </PageHeader>

      {forbidden ? (
        <EmptyState
          variant="no-permission"
          level={2}
          title={t.noPermissionTitle}
          description={t.noPermissionDescription}
        />
      ) : (
        <>
          <Toolbar
            aria-label={t.filtersLabel}
            density="compact"
            sticky
            status={status === "loading" ? "loading" : "ready"}
            applied={chips}
            onClearAll={clearAll}
            scope={
              meta?.total !== undefined ? (
                <span
                  data-slot="advisories-total"
                  className="text-small whitespace-nowrap text-fg-muted"
                >
                  {t.matchingCount(meta.total)}
                  {meta.known_advisories !== undefined
                    ? ` ${t.knownAdvisoriesCount(meta.known_advisories)}`
                    : null}
                </span>
              ) : undefined
            }
          >
            <ToolbarFilter
              id="ecosystem"
              priority={1}
              label={t.filterEcosystem}
              value={ecosystems}
              onValueChange={(v) => change({ ecosystem: joinList(asList(v)) })}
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
            <ToolbarFilter
              id="min_severity"
              priority={2}
              label={t.filterSeverity}
              value={search.min_severity ?? null}
              onValueChange={(v) =>
                change({
                  min_severity: SEVERITIES.find((s) => s === v),
                })
              }
            >
              {({ value, onValueChange }) => (
                <FilterSelect
                  label={t.filterSeverity}
                  allLabel={t.anySeverity}
                  options={severityOptions}
                  value={typeof value === "string" ? value : undefined}
                  onValueChange={(v) => onValueChange(v ?? null)}
                />
              )}
            </ToolbarFilter>
            {showDecisionFilter ? (
              <ToolbarFilter
                id="decision"
                priority={3}
                label={t.filterDecision}
                value={decisions}
                onValueChange={(v) =>
                  change({
                    decision: joinList(
                      asList(v).filter((d) =>
                        (DECISION_FILTERS as readonly string[]).includes(d),
                      ),
                    ),
                  })
                }
              >
                {({ value, onValueChange }) => (
                  <FilterMulti
                    label={t.filterDecision}
                    badge={false}
                    options={decisionOptions}
                    value={asList(value)}
                    onValueChange={onValueChange}
                  />
                )}
              </ToolbarFilter>
            ) : null}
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

          {entitlements.data && !entitled ? (
            <InlineAlert tone="info" title={t.decisionsLockedTitle}>
              {t.decisionsLockedBody}
            </InlineAlert>
          ) : null}

          <h2 className="sr-only">{t.resultsHeading}</h2>
          <div ref={resultsRef} tabIndex={-1} className="min-w-0 outline-none">
            <Table
              variant="ledger"
              aria-label={t.tableLabel}
              columns={columns}
              rows={rows}
              clientSort
              getRowLabel={getRowLabel}
              renderDetail={(row) => (
                <RowDetail
                  row={row}
                  onOpen={onOpenHref}
                  onShowAdvisories={() =>
                    onSearchChange({ advisories: row.id })
                  }
                  lookup={{
                    enabled: entitled,
                    loading: verdicts.isPending,
                    error: verdicts.isError,
                    verdict: byCoordinate.get(row.id),
                  }}
                />
              )}
              {...(status === "error"
                ? {
                    status,
                    error: {
                      message: (
                        <>
                          {t.loadErrorTitle}{" "}
                          {apiErrorCopy(advisories.error).reason}
                        </>
                      ),
                      onRetry: () => void advisories.refetch(),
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
                      onSearchChange({
                        after: cursor ?? undefined,
                        advisories: undefined,
                      });
                    }}
                    previous={trail.previous}
                    next={next}
                    pageSize={pageSize}
                    total={meta?.total}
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
          <EpssFooter
            epssAsOf={meta?.epss_as_of}
            epssSyncedAt={meta?.epss_synced_at}
            osvCheckedAt={meta?.osv_checked_at}
            kevAsOf={meta?.kev_as_of}
            kevSyncedAt={meta?.kev_synced_at}
          />
          <BlockVersionDialog
            tenantID={tenantID}
            target={blockTarget}
            onClose={() => setBlockTarget(null)}
          />
          {search.advisories ? (
            <AdvisoriesDrawer
              tenantID={tenantID}
              tenantName={me.tenant.name}
              id={search.advisories}
              row={rows.find((r) => r.id === search.advisories)}
              onClose={() => onSearchChange({ advisories: undefined })}
              onOpen={onOpenHref}
            />
          ) : null}
        </>
      )}
    </div>
  );
}
