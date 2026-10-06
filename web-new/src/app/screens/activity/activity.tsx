import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useLayoutEffect, useRef, useState } from "react";

import {
  resolveZone,
  useDatetimePickerMessages,
} from "@/components/datetime-picker";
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
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useAuth } from "../../lib/auth";
import {
  useOrgActivity,
  useOrgMembers,
  useOrgTenantList,
} from "../../lib/queries/activity";
import { isMultiValue, multiOf } from "../../lib/queries/activity";
import { useServicePrincipalNames } from "../../lib/queries/service-principals";
import { useEntitlements } from "../../lib/queries/shell";
import { formatLocalTimestamp } from "../../lib/time";
import { useTimeZonePreference } from "../../lib/use-time-zone";
import { useActivityMessages } from "./activity.messages";
import {
  appliedFilterCount,
  isDefaultPeriod,
  joinList,
  periodBounds,
  periodOf,
  resolveFilters,
  setSignature,
  usePageTrail,
  type ActivitySearch,
  type PeriodState,
} from "./activity-state";
import { useActivityColumns } from "./columns";
import { toRows, rowLabel } from "./rows";
import { ExportDialog } from "./export-dialog";
import {
  actionOptions,
  actorNames,
  chosenLabel,
  userOptions,
} from "./filter-options";
import { FilterMulti, PeriodFilter } from "./filters";
import { RowDetail } from "./row-detail";

export interface ActivityProps {
  /** The URL's params: filters, `after` and `limit`. */
  search: ActivitySearch;
  /** Merge these into the URL (a key set to undefined is removed). The route pushes, so Back undoes a change. */
  onSearchChange: (patch: Partial<ActivitySearch>) => void;
  /** Test seam: where an export's blob goes instead of a real download. */
  saveExport?: (blob: Blob, filename: string) => void;
}

const asList = (v: unknown): string[] =>
  Array.isArray(v) ? [...v] : typeof v === "string" && v ? [v] : [];

/**
 * Organization > Activity: the audit trail as one ledger. The filter bar comes first (tenant, user, action,
 * period), Export sits at its right end, and the table below is the newest-first feed with a row detail.
 * Plain props, not the router, so it tests without one; routes/_authenticated.organization.activity.tsx
 * supplies them. See ./README.md.
 */
export function Activity({
  search,
  onSearchChange,
  saveExport,
}: ActivityProps) {
  const t = useActivityMessages();
  const apiError = useApiErrorCopy();
  const columns = useActivityColumns();
  const { me } = useAuth();
  const orgID = me.organization.id;
  const announce = useAnnounce();
  const [exporting, setExporting] = useState(false);

  // Before the header's own effect checks the title (PGH-05).
  useLayoutEffect(() => {
    const previous = document.title;
    document.title = t.documentTitle;
    return () => {
      document.title = previous;
    };
  }, [t.documentTitle]);

  // The org-wide feed; a tenant's own audit trail is audit:read.
  const canRead = me.permissions.includes("org_audit:read");
  const applied = appliedFilterCount(search);
  const [zone, setZone] = useTimeZonePreference();
  const queryClient = useQueryClient();
  const { pageSize, onPageSizeChange } = usePageSize({
    tableId: "org-activity",
    personId: me.user_id,
    urlValue: search.limit === undefined ? undefined : String(search.limit),
  });
  const sig = setSignature(search, pageSize);
  const trail = usePageTrail(search.after, sig, pageSize);

  // A relative period ("last 24 hours") is anchored to the moment its result set began: pages of one set share
  // one window, and nothing shifts until a filter changes or Refresh is pressed.
  const [anchor, setAnchor] = useState(() => Date.now());
  const [anchoredSig, setAnchoredSig] = useState(sig);
  if (anchoredSig !== sig) {
    setAnchoredSig(sig);
    setAnchor(Date.now());
  }
  const period = periodOf(search);
  const bounds = periodBounds(period, anchor);
  const filters = resolveFilters(search, anchor);

  const activity = useOrgActivity(
    orgID,
    filters,
    search.after,
    pageSize,
    canRead,
  );
  const tenants = useOrgTenantList(orgID, canRead);
  const members = useOrgMembers(orgID, canRead);
  // Service principals are named only for the current tenant, and only with the key to read them.
  const principals = useServicePrincipalNames(
    me.tenant.id,
    canRead && me.permissions.includes("service_principals:read"),
  );
  const entitlements = useEntitlements(orgID);

  const forbidden =
    !canRead ||
    (activity.error instanceof APIError && activity.error.status === 403);

  const memberList = members.data ?? [];
  const tenantList = tenants.data ?? [];
  const tenantNames = new Map(tenantList.map((x) => [x.id, x.name]));
  const rows = toRows(
    activity.data?.data ?? [],
    actorNames(memberList),
    tenantNames,
    principals.data,
  );
  const meta = activity.data?.meta;
  const tenantOptions = tenantList.map((x) => ({ value: x.id, label: x.name }));
  const userOpts = userOptions(memberList, filters.tenant);
  const actionOpts = actionOptions(
    meta?.available_actions ?? [],
    filters.action,
  );
  const merged = activity.data?.merged;

  const status = activity.isError
    ? "error"
    : activity.isPending
      ? "loading"
      : "ready";
  const refreshing = activity.isPlaceholderData;

  // Announce the count once per distinct page; zero is announced by the empty state itself.
  const lastAnnounced = useRef<unknown>(null);
  useEffect(() => {
    if (!activity.data || activity.isPlaceholderData) return;
    if (lastAnnounced.current === activity.data) return;
    lastAnnounced.current = activity.data;
    if (activity.data.data.length === 0) return;
    announce(
      t.resultAnnouncement(
        activity.data.data.length,
        activity.data.meta.has_more,
      ),
      { politeness: "polite", key: "activity:count" },
    );
  });

  // Every change of a filter or the page size starts again from the first page.
  const change = (patch: Partial<ActivitySearch>) =>
    onSearchChange({ ...patch, after: undefined });
  const listChange = (key: "tenant" | "actor" | "action") => (v: unknown) =>
    change({ [key]: joinList(asList(v)) });
  const chooseTenant = (tenants: string[]) => {
    // A person is one account per tenant: carry each chosen user to an account in the chosen tenants, or drop it.
    let actors = filters.actor;
    if (tenants.length > 0) {
      actors = [
        ...new Set(
          filters.actor.flatMap((id) => {
            const person = memberList.find((m) =>
              m.tenants.some((x) => x.user_id === id),
            );
            const account = person?.tenants.find((x) =>
              tenants.includes(x.tenant_id),
            );
            return account ? [account.user_id] : [];
          }),
        ),
      ];
    }
    change({ tenant: joinList(tenants), actor: joinList(actors) });
  };
  const setPeriod = (next: PeriodState) =>
    change(
      next.kind === "preset"
        ? {
            // The default is the absence of a param: no noise in the URL.
            period: next.id === "24h" ? undefined : next.id,
            from: undefined,
            to: undefined,
          }
        : { period: undefined, from: next.from, to: next.to },
    );
  const clearAll = () =>
    change({
      tenant: undefined,
      actor: undefined,
      action: undefined,
      period: undefined,
      from: undefined,
      to: undefined,
    });
  const refresh = () => {
    setAnchor(Date.now());
    void queryClient.invalidateQueries({ queryKey: ["org-activity"] });
    if (search.after) onSearchChange({ after: undefined });
  };
  const iana = resolveZone(zone);
  const pickerMessages = useDatetimePickerMessages();
  // The period in words: a preset's name, or a custom range's bounds in the chosen time zone.
  const periodText =
    period.kind === "preset"
      ? pickerMessages.presetLabel(`last-${period.id}`)
      : t.periodRange(
          period.from ? formatLocalTimestamp(period.from, iana) : null,
          period.to ? formatLocalTimestamp(period.to, iana) : null,
        );

  const chips: AppliedFilter[] = [];
  // One chip per selected value: each removes just that value.
  for (const v of filters.tenant)
    chips.push({
      id: `tenant:${v}`,
      label: t.chip(t.filterTenant, chosenLabel(tenantOptions, v, "")),
      onRemove: () => chooseTenant(filters.tenant.filter((x) => x !== v)),
    });
  for (const v of filters.actor)
    chips.push({
      id: `actor:${v}`,
      label: t.chip(t.filterUser, chosenLabel(userOpts, v, "")),
      onRemove: () =>
        change({ actor: joinList(filters.actor.filter((x) => x !== v)) }),
    });
  for (const v of filters.action)
    chips.push({
      id: `action:${v}`,
      label: t.chip(t.filterAction, chosenLabel(actionOpts, v, "")),
      onRemove: () =>
        change({ action: joinList(filters.action.filter((x) => x !== v)) }),
    });
  if (!isDefaultPeriod(period))
    chips.push({
      id: "period",
      label: t.periodChip(periodText),
      // Removing it returns to the default (the last 24 hours).
      onRemove: () => setPeriod({ kind: "preset", id: "24h" }),
    });

  const resultsRef = useRef<HTMLDivElement>(null);
  const next =
    meta?.has_more && meta.next_cursor ? { cursor: meta.next_cursor } : null;
  const showPagination =
    rows.length > 0 && (trail.previous !== null || next !== null);

  const exportLocked = entitlements.data?.audit_export !== true;

  return (
    <div data-slot="activity" className="flex min-w-0 flex-col gap-4">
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
          >
            <ToolbarFilter
              id="tenant"
              priority={1}
              label={t.filterTenant}
              value={filters.tenant}
              onValueChange={(v) => chooseTenant(asList(v))}
            >
              {({ value, onValueChange }) => (
                <FilterMulti
                  label={t.filterTenant}
                  options={tenantOptions}
                  value={asList(value)}
                  onValueChange={onValueChange}
                />
              )}
            </ToolbarFilter>
            <ToolbarFilter
              id="user"
              priority={2}
              label={t.filterUser}
              value={filters.actor}
              onValueChange={listChange("actor")}
            >
              {({ value, onValueChange }) => (
                <FilterMulti
                  label={t.filterUser}
                  options={userOpts}
                  value={asList(value)}
                  onValueChange={onValueChange}
                />
              )}
            </ToolbarFilter>
            <ToolbarFilter
              id="action"
              priority={3}
              label={t.filterAction}
              value={filters.action}
              onValueChange={listChange("action")}
            >
              {({ value, onValueChange }) => (
                <FilterMulti
                  label={t.filterAction}
                  options={actionOpts}
                  value={asList(value)}
                  onValueChange={onValueChange}
                />
              )}
            </ToolbarFilter>
            <ToolbarFilter
              id="period"
              priority={4}
              label={t.filterPeriod}
              value={isDefaultPeriod(period) ? null : "set"}
              onValueChange={() => setPeriod({ kind: "preset", id: "24h" })}
            >
              {() => (
                <PeriodFilter
                  state={period}
                  shown={{ from: bounds.from, to: bounds.shownTo }}
                  onChange={setPeriod}
                  zone={zone}
                  onZoneChange={setZone}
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
            <ToolbarAction
              priority={2}
              action={{
                id: "export",
                label: t.exportAction,
                leading: (
                  <Icon name="upload" size={16} className="rotate-180" />
                ),
                loading: entitlements.isPending,
                unavailable: exportLocked
                  ? { reason: t.exportLockedReason }
                  : undefined,
                onSelect: () => setExporting(true),
              }}
            />
          </Toolbar>

          {merged?.truncated ? (
            <InlineAlert tone="info">{t.mergedNotice(rows.length)}</InlineAlert>
          ) : null}
          <h2 className="sr-only">{t.resultsHeading}</h2>
          <div ref={resultsRef} tabIndex={-1} className="min-w-0 outline-none">
            <Table
              variant="ledger"
              aria-label={t.tableLabel}
              columns={columns}
              rows={rows}
              getRowLabel={(row) => rowLabel(row, t.rowLabel)}
              renderDetail={(row) => <RowDetail row={row} />}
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
                            {apiError(activity.error).reason}
                          </span>
                        </>
                      ),
                      onRetry: () => void activity.refetch(),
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
                      action: {
                        label: t.emptyAction,
                        onSelect: () =>
                          setPeriod({ kind: "preset", id: "30d" }),
                      },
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

          <ExportDialog
            open={exporting}
            onOpenChange={setExporting}
            orgID={orgID}
            getFilters={() => multiOf(resolveFilters(search, Date.now()))}
            // Only an older server (the page had to be merged client side) cannot export several values.
            filteredUnavailable={isMultiValue(filters) && merged !== undefined}
            periodLabel={periodText}
            otherFilters={applied - (isDefaultPeriod(period) ? 0 : 1)}
            save={saveExport}
          />
        </>
      )}
    </div>
  );
}
